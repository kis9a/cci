package cci

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ExecCommandContext wraps exec.CommandContext for testability.
var ExecCommandContext = exec.CommandContext

var uuidFullPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var uuidPrefixPattern = regexp.MustCompile(`^[0-9a-f]{8,}$`)

// ErrSessionNotFound reports a target that resolved to no session. It is
// distinct from an I/O failure, which must not be mistaken for "cci does not
// manage this session".
var ErrSessionNotFound = errors.New("session not found")

// isUUID returns true if s looks like a full UUID or a hex prefix (8+ chars).
func isUUID(s string) bool {
	return uuidFullPattern.MatchString(s) || uuidPrefixPattern.MatchString(s)
}

// parseIssueFlag parses a "project/issue" or plain "issue" value from --issue flag.
// If the value contains "/", the part before is the project and the part after is the issue.
// projectFlag is the value of --project; if non-empty it takes precedence.
// The issue part must be a valid issue key (see ValidateIssueKey).
func (a *App) parseIssueFlag(issueFlag, projectFlag string) (proj, issue string, err error) {
	issue = issueFlag
	proj = projectFlag
	if proj == "" {
		if idx := strings.IndexByte(issueFlag, '/'); idx >= 0 {
			proj = issueFlag[:idx]
			issue = issueFlag[idx+1:]
		}
	}
	if proj == "" {
		cwd, _ := os.Getwd()
		proj, _ = ResolveProjectPath(a.Config, cwd)
	}
	if err := ValidateIssueKey(issue); err != nil {
		return "", "", err
	}
	return proj, issue, nil
}

// resolveByUUID looks up a session by UUID in CCI_BASE and returns its location.
func (a *App) resolveByUUID(sessionID string) (*SessionLocation, error) {
	store := a.store()
	// Try with current project first
	cwd, _ := os.Getwd()
	proj, _ := ResolveProjectPath(a.Config, cwd)
	if proj != "" {
		loc, err := store.FindSessionByUUID(proj, sessionID)
		if err == nil && loc != nil {
			return loc, nil
		}
	}
	// Fallback: search all projects
	loc, err := store.FindSessionByUUIDAnyProject(sessionID)
	if err != nil {
		return nil, err
	}
	if loc == nil {
		return nil, fmt.Errorf("%w for UUID %s", ErrSessionNotFound, sessionID)
	}
	return loc, nil
}

// resolveSummary returns the summary text to store. The literal "-" reads the
// summary from stdin, which keeps long or multi-line text out of argv.
//
// Reading stdin to EOF would leave nothing for a later conflict prompt or for
// the claude child process, so when keepStdin is set the controlling terminal
// is reopened as stdin; commands that cannot do that reject "-" instead of
// silently losing their interactive input.
func (a *App) resolveSummary(v string, keepStdin bool) (string, error) {
	if v != "-" {
		return v, nil
	}
	data, err := io.ReadAll(a.stdin())
	if err != nil {
		return "", fmt.Errorf("read summary from stdin: %w", err)
	}
	a.stdinConsumed = true
	if keepStdin {
		if err := a.restoreStdin(); err != nil {
			return "", fmt.Errorf(`--summary - consumes stdin, which this command still needs (%v)
hint: pass the text directly with --summary "$(cat file)", or set it afterwards with: cci set <alias> --summary -`, err)
		}
	}
	return strings.TrimRight(string(data), "\n"), nil
}

// summaryStatusFormat describes the expected first line of a summary.
const summaryStatusFormat = "[working|review|blocked|done|merged] <note>"

// warnSummaryFormat warns on stderr when a non-empty summary does not start
// with a "[status]" line, the convention that keeps "cci list" scannable.
// It is advisory only: the summary is stored either way.
func (a *App) warnSummaryFormat(summary string) {
	if summary == "" {
		return
	}
	first, _, _ := strings.Cut(summary, "\n")
	first = strings.TrimSpace(first)
	if strings.HasPrefix(first, "[") && strings.Contains(first, "]") {
		return
	}
	fmt.Fprintf(a.Stderr, "warning: the first line of the summary is not in the form %q\n", summaryStatusFormat)
}

// restoreStdin reopens the controlling terminal as stdin after "--summary -"
// consumed the original one. Callers that only *might* need stdin back (the
// conflict prompt) call this lazily, so a non-interactive run that never
// prompts is not forced to have a terminal.
func (a *App) restoreStdin() error {
	if !a.stdinConsumed {
		return nil
	}
	tty, err := a.openTTY()
	if err != nil {
		return err
	}
	// Deliberately not closed: it stays open as this process's stdin (and as
	// the claude child's) for the rest of the run, and is released on exit.
	a.Stdin = tty
	a.stdinConsumed = false
	return nil
}

// parseFlags parses args after moving flags ahead of positional arguments.
// Go's flag package stops at the first non-flag argument, which would silently
// drop the flags in the documented forms like "cci set <alias> --summary <text>".
func (a *App) parseFlags(fs *flag.FlagSet, args []string) error {
	// Defined here rather than stripped from argv up front, so that a global
	// flag cannot be mistaken for the value of a preceding flag. A subcommand
	// that defines its own flag of the same name keeps it (registering twice
	// would panic).
	var verbose *bool
	if fs.Lookup("verbose") == nil {
		verbose = fs.Bool("verbose", false, "enable verbose output")
	}
	if fs.Lookup("v") == nil {
		if verbose == nil {
			verbose = new(bool)
		}
		fs.BoolVar(verbose, "v", false, "enable verbose output")
	}

	permuted, err := permuteArgs(fs, args)
	if err != nil {
		// Mirror how the flag package reports a parse failure.
		fmt.Fprintln(fs.Output(), err)
		fs.Usage()
		return err
	}
	if err := fs.Parse(permuted); err != nil {
		return err
	}
	if verbose != nil && *verbose {
		a.enableVerbose()
	}
	return nil
}

// permuteArgs returns args reordered as flags-then-positionals, preserving the
// relative order of each group. A "--" terminator is re-emitted between the two
// groups and everything after it is kept verbatim, so the flag package still
// stops parsing there. It fails when a flag that takes a value has none, rather
// than letting the reordering turn the first positional argument into that
// value.
func permuteArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var flags, positional []string
	terminated := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			terminated = true
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(arg) < 2 || !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if strings.ContainsRune(name, '=') {
			flags = append(flags, arg) // value is attached to the flag
			continue
		}
		// A non-boolean flag consumes the next argument as its value.
		if f := fs.Lookup(name); f != nil && !isBoolFlag(f) {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("flag needs an argument: %s", arg)
			}
			flags = append(flags, arg, args[i+1])
			i++
			continue
		}
		flags = append(flags, arg)
	}
	if terminated {
		flags = append(flags, "--")
	}
	return append(flags, positional...), nil
}

func isBoolFlag(f *flag.Flag) bool {
	bf, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && bf.IsBoolFlag()
}

// isFlagSet reports whether the named flag was explicitly passed on the command
// line, which distinguishes an empty --summary (clear) from an omitted one (keep).
func isFlagSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// issueRef renders an --issue value to echo back to the user, preserving the
// "project/issue" qualifier they supplied.
func issueRef(issueFlag, proj, issue string) string {
	if issueFlag != "" {
		return issueFlag
	}
	if proj != "" {
		return proj + "/" + issue
	}
	return issue
}

// resolveTarget resolves an alias-or-UUID target to its project, issue and alias.
// issueFlag/projectFlag are only consulted when the target is an alias.
func (a *App) resolveTarget(target, issueFlag, projectFlag string) (proj, issue, alias string, err error) {
	// With an explicit --issue the search never leaves that issue: an alias of
	// 8+ hex characters is indistinguishable from a UUID prefix, and escaping
	// to a global lookup could act on a session in a different project.
	if issueFlag != "" {
		proj, issue, err = a.parseIssueFlag(issueFlag, projectFlag)
		if err != nil {
			return "", "", "", err
		}
		if a.store().SessionExists(proj, issue, target) {
			return proj, issue, target, nil
		}
		if isUUID(target) {
			loc, findErr := a.store().FindSessionInIssue(proj, issue, target)
			if findErr != nil {
				return "", "", "", findErr
			}
			if loc == nil {
				return "", "", "", fmt.Errorf("%w: %s in issue %s (omit --issue to search every project)", ErrSessionNotFound, target, issue)
			}
			return loc.Project, loc.IssueNumber, loc.Alias, nil
		}
		return "", "", "", fmt.Errorf("%w: %s (issue %s)", ErrSessionNotFound, target, issue)
	}
	if isUUID(target) {
		loc, locErr := a.resolveByUUID(target)
		if locErr != nil {
			return "", "", "", locErr
		}
		return loc.Project, loc.IssueNumber, loc.Alias, nil
	}
	return "", "", "", fmt.Errorf("--issue is required (or use UUID)")
}

// runCreate handles: cci new <issue> <alias> [--summary <text>]
func (a *App) runCreate(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	summary := fs.String("summary", "", "session summary (\"-\" reads from stdin)")
	if err := a.parseFlags(fs, args); err != nil {
		return 1
	}
	remaining := fs.Args()
	if len(remaining) < 2 {
		fmt.Fprintln(a.Stderr, "usage: cci new <issue> <alias> [--summary <text>]")
		return 1
	}
	issueNumber, alias := remaining[0], remaining[1]
	if err := ValidateIssueKey(issueNumber); err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	cwd, _ := os.Getwd()
	project, err := ResolveProjectPath(a.Config, cwd)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: resolve project path: %v\n", err)
		return 1
	}

	// new prompts on conflict and hands stdin to claude, so it needs it back.
	summaryText, err := a.resolveSummary(*summary, true)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	store := a.store()

	// Check for duplicate
	if store.SessionExists(project, issueNumber, alias) {
		choice := a.promptConflictPolicy(alias)
		switch choice {
		case "c":
			if a.promptUnavailable {
				return 1
			}
			fmt.Fprintln(a.Stdout, "cancelled")
			return 0
		case "r":
			// continue, will overwrite
		case "k":
			alias = alias + "__" + a.Now().Format("20060102-150405")
		default:
			fmt.Fprintln(a.Stdout, "cancelled")
			return 0
		}
	}

	// Ensure issue directory
	title := FetchIssueTitleContext(ctx, issueNumber)
	if err := store.EnsureIssueDir(project, issueNumber, title); err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	// Create session meta
	sessionID := uuid.New().String()
	git := DetectGitInfoContext(ctx, cwd)
	meta := SessionMeta{
		Title:     alias,
		Summary:   summaryText,
		SessionID: sessionID,
		CreatedAt: a.Now().Format(time.RFC3339),
		Cwd:       cwd,
		Git:       git,
	}
	if err := store.WriteSessionMeta(project, issueNumber, alias, meta); err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	fmt.Fprintf(a.Stdout, "created: %s/%s/%s\n", project, issueNumber, alias)
	fmt.Fprintf(a.Stdout, "session_id: %s\n", sessionID)
	a.warnSummaryFormat(summaryText)

	// Launch claude with the new session ID so the JSONL file gets created.
	// Use git root as working directory so Claude saves JSONL in the correct project dir.
	fmt.Fprintf(a.Stdout, "\nStarting claude session...\n")
	cmd := ExecCommandContext(ctx, "claude", "--session-id", sessionID)
	cmd.Stdin = a.stdin()
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if git != nil && git.Root != "" {
		cmd.Dir = git.Root
	}
	if err := cmd.Run(); err != nil {
		// claude exit is not fatal for cci
		fmt.Fprintf(a.Stderr, "warning: claude exited: %v\n", err)
	}
	return 0
}

func (a *App) promptConflictPolicy(alias string) string {
	if err := a.restoreStdin(); err != nil {
		a.promptUnavailable = true
		fmt.Fprintf(a.Stderr, "session %q already exists, but stdin was consumed by --summary - and no terminal is available (%v)\n", alias, err)
		fmt.Fprintln(a.Stderr, "hint: choose non-interactively with --replace, --keep-both or --cancel")
		return "c"
	}
	fmt.Fprintf(a.Stderr, "session %q already exists. [c]ancel / [r]eplace / [k]eep both? ", alias)
	reader := bufio.NewReader(a.stdin())
	line, err := reader.ReadString('\n')
	choice := strings.TrimSpace(strings.ToLower(line))
	if err != nil && choice == "" {
		// stdin is closed or redirected from /dev/null: nobody answered, so
		// this is a failure rather than a cancel the user chose.
		a.promptUnavailable = true
		fmt.Fprintf(a.Stderr, "\nno answer on stdin (%v)\n", err)
		fmt.Fprintln(a.Stderr, "hint: choose non-interactively with --replace, --keep-both or --cancel")
		return "c"
	}
	return choice
}

// importSession imports an unmanaged claude session into CCI.
// It locates the JSONL file by session ID, extracts the full session ID,
// and creates CCI metadata.
//
// cwd is the directory recorded as the session's working directory and used
// for git detection; empty means the directory cci runs in.
func (a *App) importSession(ctx context.Context, sessionIDPrefix, project, issueNumber, alias, summary, cwd string) (*SessionLocation, error) {
	locator := a.locator()

	// Try to find the full session ID from JSONL files
	fullSessionID, jsonlPath, err := locator.FindFullSessionID(sessionIDPrefix)
	if err != nil {
		return nil, fmt.Errorf("locate session JSONL: %w", err)
	}
	if fullSessionID == "" {
		return nil, fmt.Errorf("session JSONL not found for %s\nhint: make sure you have used the session in claude at least once", sessionIDPrefix)
	}

	store := a.store()

	// Ensure issue directory
	issueTitle := FetchIssueTitleContext(ctx, issueNumber)
	if err := store.EnsureIssueDir(project, issueNumber, issueTitle); err != nil {
		return nil, fmt.Errorf("ensure issue dir: %w", err)
	}

	// Determine alias
	if alias == "" {
		alias = fullSessionID[:8]
	}

	// Handle duplicate alias
	if store.SessionExists(project, issueNumber, alias) {
		alias = alias + "__" + a.Now().Format("20060102-150405")
	}

	// Detect git info
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	git := DetectGitInfoContext(ctx, cwd)

	meta := SessionMeta{
		Title:     alias,
		Summary:   summary,
		SessionID: fullSessionID,
		CreatedAt: a.Now().Format(time.RFC3339),
		Cwd:       cwd,
		Git:       git,
	}
	if err := store.WriteSessionMeta(project, issueNumber, alias, meta); err != nil {
		return nil, fmt.Errorf("write session meta: %w", err)
	}

	// Update index
	locator.updateIndex(fullSessionID, jsonlPath)

	return &SessionLocation{
		Project:     project,
		IssueNumber: issueNumber,
		Alias:       alias,
		Meta:        meta,
	}, nil
}

// runImport handles: cci import <session_id> --issue <issue> [alias] [--cwd <path>]
func (a *App) runImport(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number or key (required)")
	project := fs.String("project", "", "project name")
	summary := fs.String("summary", "", "session summary (\"-\" reads from stdin)")
	cwdFlag := fs.String("cwd", "", "directory to record as the session's cwd and read git info from (default: current directory)")
	if err := a.parseFlags(fs, args); err != nil {
		return 1
	}

	remaining := fs.Args()
	if len(remaining) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci import <session_id> --issue <issue> [alias] [--summary <text>] [--cwd <path>]")
		return 1
	}
	if *issueNum == "" {
		fmt.Fprintln(a.Stderr, "ERROR: --issue is required for import")
		return 1
	}

	sessionIDPrefix := remaining[0]
	var alias string
	if len(remaining) >= 2 {
		alias = remaining[1]
	}

	// The project is still inferred from where cci runs (or --project):
	// --cwd only changes what is recorded about the session itself.
	proj, issue, err := a.parseIssueFlag(*issueNum, *project)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	var sessionCwd string
	if isFlagSet(fs, "cwd") {
		sessionCwd, err = resolveDirFlag(*cwdFlag)
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: --cwd: %v\n", err)
			return 1
		}
	}

	summaryText, err := a.resolveSummary(*summary, false)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	loc, err := a.importSession(ctx, sessionIDPrefix, proj, issue, alias, summaryText, sessionCwd)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	fmt.Fprintf(a.Stdout, "imported: %s/%s/%s\n", proj, issue, loc.Alias)
	fmt.Fprintf(a.Stdout, "session_id: %s\n", loc.Meta.SessionID)
	a.warnSummaryFormat(summaryText)
	return 0
}

// resolveDirFlag turns a directory flag value into an absolute path and
// checks that it names an existing directory.
func resolveDirFlag(v string) (string, error) {
	if v == "" {
		return "", fmt.Errorf("path is empty")
	}
	abs, err := filepath.Abs(v)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("directory does not exist: %s", abs)
		}
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", abs)
	}
	return abs, nil
}

// runDuplicate handles: cci duplicate <base_alias> [<new_alias>]
func (a *App) runDuplicate(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("duplicate", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number or key")
	project := fs.String("project", "", "project name")
	sanitize := fs.Bool("sanitize-parent", false, "clear unresolved parentUuid")
	rebuildIdx := fs.Bool("rebuild-index", false, "rebuild index before locate")
	sessionLogRoot := fs.String("session-log-root", "", "override session log root directory")
	replace := fs.Bool("replace", false, "overwrite existing session on conflict")
	keepBoth := fs.Bool("keep-both", false, "auto-suffix on conflict")
	cancel := fs.Bool("cancel", false, "abort on conflict")
	summary := fs.String("summary", "", "summary for the new session (\"-\" reads from stdin; defaults to the base session's summary)")
	if err := a.parseFlags(fs, args); err != nil {
		return 1
	}

	remaining := fs.Args()
	if len(remaining) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci duplicate <base_alias|UUID> [<new_alias>] [--issue <issue>]")
		return 1
	}

	var baseAlias, newAlias, proj string
	if len(remaining) >= 2 {
		newAlias = remaining[1]
	}

	// The base is resolved exactly like every other target (alias, or UUID
	// scoped by --issue when it is given); a UUID that cci does not manage yet
	// falls back to auto-import.
	proj, issue, alias, err := a.resolveTarget(remaining[0], *issueNum, *project)
	switch {
	case err == nil:
		baseAlias, *issueNum = alias, issue
	case isUUID(remaining[0]) && *issueNum != "" && errors.Is(err, ErrSessionNotFound):
		// Not in the named issue. Importing it there would create a second
		// metadata record for one session_id, so only a session cci does not
		// manage at all may be auto-imported. A failed lookup is not proof of
		// that, so it stops the command rather than falling through.
		existing, findErr := a.store().FindSessionByUUIDAnyProject(remaining[0])
		if findErr != nil {
			fmt.Fprintf(a.Stderr, "ERROR: cannot check whether %s is already managed: %v\n", remaining[0], findErr)
			return 1
		}
		if existing != nil {
			fmt.Fprintf(a.Stderr, "ERROR: session %s is already managed as %s (issue %s)\n", remaining[0], existing.Alias, existing.IssueNumber)
			fmt.Fprintf(a.Stderr, "hint: duplicate it with --issue %s, or omit --issue\n", existing.IssueNumber)
			return 1
		}
		var parsedIssue string
		var parseErr error
		proj, parsedIssue, parseErr = a.parseIssueFlag(*issueNum, *project)
		if parseErr != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", parseErr)
			return 1
		}
		*issueNum = parsedIssue
		fmt.Fprintf(a.Stderr, "session not in cci, auto-importing...\n")
		imported, importErr := a.importSession(ctx, remaining[0], proj, *issueNum, "", "", "")
		if importErr != nil {
			fmt.Fprintf(a.Stderr, "ERROR: auto-import failed: %v\n", importErr)
			return 1
		}
		fmt.Fprintf(a.Stderr, "imported: %s/%s/%s (session_id: %s)\n", proj, *issueNum, imported.Alias, imported.Meta.SessionID)
		baseAlias = imported.Alias
	default:
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		if isUUID(remaining[0]) && errors.Is(err, ErrSessionNotFound) {
			fmt.Fprintln(a.Stderr, "hint: session not managed by cci. Use --issue <issue> to auto-import, or run: cci import <session_id> --issue <issue>")
		}
		return 1
	}

	locator := a.locator()
	if *sessionLogRoot != "" {
		locator.Roots = []string{*sessionLogRoot}
	}

	// Determine duplicate policy from flags
	var dupPolicy DuplicatePolicy
	switch {
	case *replace:
		dupPolicy = DupPolicyReplace
	case *keepBoth:
		dupPolicy = DupPolicyKeep
	case *cancel:
		dupPolicy = DupPolicyCancel
	default:
		dupPolicy = DupPolicyPrompt
	}

	issueTitle := FetchIssueTitleContext(ctx, *issueNum)

	var summaryOverride *string
	if isFlagSet(fs, "summary") {
		// Only the interactive conflict prompt might need stdin back, and it
		// restores the terminal itself if it is ever reached.
		text, err := a.resolveSummary(*summary, false)
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
		summaryOverride = &text
	}

	result, err := Duplicate(a.store(), locator, a.Config, DuplicateOptions{
		BaseAlias:      baseAlias,
		NewAlias:       newAlias,
		IssueNumber:    *issueNum,
		IssueTitle:     issueTitle,
		Project:        proj,
		SanitizeParent: *sanitize,
		RebuildIndex:   *rebuildIdx,
		DupPolicy:      dupPolicy,
		Summary:        summaryOverride,
		PromptFunc:     a.promptConflictPolicy,
	})
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}
	if result.Cancelled {
		if a.promptUnavailable {
			return 1
		}
		fmt.Fprintln(a.Stdout, "cancelled")
		return 0
	}

	fmt.Fprintf(a.Stdout, "duplicated: %s -> %s\n", baseAlias, result.NewAlias)
	fmt.Fprintf(a.Stdout, "session_id: %s\n", result.NewSessionID)
	fmt.Fprintf(a.Stdout, "jsonl: %s\n", result.NewJSONLPath)
	fmt.Fprintf(a.Stdout, "stats: lines=%d uuids=%d parents=%d unresolved=%d\n",
		result.Stats.TotalLines, result.Stats.UUIDsRemapped,
		result.Stats.ParentsRemapped, result.Stats.UnresolvedParent)
	fmt.Fprintf(a.Stdout, "\nResume with:\n  claude --resume %s\n", result.NewSessionID)
	// Only a summary given here is checked; an inherited one was already
	// checked (or predates the check) when the base session got it.
	if summaryOverride != nil {
		a.warnSummaryFormat(*summaryOverride)
	}
	return 0
}

// runMv handles: cci mv <old_alias|UUID> <new_alias>
func (a *App) runMv(_ context.Context, args []string) int {
	fs := flag.NewFlagSet("mv", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number or key")
	project := fs.String("project", "", "project name")
	if err := a.parseFlags(fs, args); err != nil {
		return 1
	}
	remaining := fs.Args()
	if len(remaining) < 2 {
		fmt.Fprintln(a.Stderr, "usage: cci mv <old_alias|UUID> <new_alias> [--issue <issue>]")
		return 1
	}

	proj, issue, oldAlias, err := a.resolveTarget(remaining[0], *issueNum, *project)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	if err := a.store().RenameSession(proj, issue, oldAlias, remaining[1]); err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		if errors.Is(err, ErrSessionExists) {
			fmt.Fprintf(a.Stderr, "hint: pick another name, or remove it first with: cci rm %s --issue %s\n",
				remaining[1], issueRef(*issueNum, proj, issue))
		}
		return 1
	}
	fmt.Fprintf(a.Stdout, "renamed: %s -> %s\n", oldAlias, remaining[1])
	return 0
}

// runSet handles: cci set <alias|UUID> [--title <text>] [--summary <text>] [--append]
// It updates session metadata in place without touching the JSONL log, so an
// agent can record or refine what a session is about at any time.
func (a *App) runSet(_ context.Context, args []string) int {
	fs := flag.NewFlagSet("set", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number or key")
	project := fs.String("project", "", "project name")
	title := fs.String("title", "", "new title")
	summary := fs.String("summary", "", "session summary (\"-\" reads from stdin; empty string clears it)")
	appendSummary := fs.Bool("append", false, "append to the existing summary instead of replacing it")
	if err := a.parseFlags(fs, args); err != nil {
		return 1
	}
	remaining := fs.Args()
	if len(remaining) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci set <alias|UUID> [--title <text>] [--summary <text>] [--append] [--issue <issue>]")
		return 1
	}

	if !isFlagSet(fs, "title") && !isFlagSet(fs, "summary") {
		fmt.Fprintln(a.Stderr, "ERROR: nothing to update: pass --title and/or --summary")
		return 1
	}
	if *appendSummary && !isFlagSet(fs, "summary") {
		fmt.Fprintln(a.Stderr, "ERROR: --append has nothing to append: pass --summary <text>")
		return 1
	}

	// Resolve and check the target before reading stdin: "--summary -" cannot
	// be replayed, so a mistyped alias must not swallow the text first.
	proj, issue, alias, err := a.resolveTarget(remaining[0], *issueNum, *project)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	var upd SessionUpdate
	if isFlagSet(fs, "title") {
		upd.Title = title
		upd.PinTitle = true
	}
	if isFlagSet(fs, "summary") {
		text, err := a.resolveSummary(*summary, false)
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
		if *appendSummary && text == "" {
			fmt.Fprintln(a.Stderr, "ERROR: --append has nothing to append: the summary text is empty")
			return 1
		}
		upd.Summary = &text
		upd.AppendSummary = *appendSummary
	}

	meta, err := a.store().UpdateSessionMeta(proj, issue, alias, upd)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	fmt.Fprintf(a.Stdout, "updated: %s\n", alias)
	fmt.Fprintf(a.Stdout, "Title:      %s\n", meta.Title)
	if meta.Summary != "" {
		fmt.Fprintf(a.Stdout, "Summary:    %s\n", indentBlock(meta.Summary))
	}
	if upd.Summary != nil {
		// Checked after the update so --append judges the combined text.
		a.warnSummaryFormat(meta.Summary)
	}
	return 0
}

// runShow handles: cci show <alias|UUID>
func (a *App) runShow(_ context.Context, args []string) int {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number or key")
	project := fs.String("project", "", "project name")
	if err := a.parseFlags(fs, args); err != nil {
		return 1
	}
	remaining := fs.Args()
	if len(remaining) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci show <alias|UUID> [--issue <issue>]")
		return 1
	}

	proj, issue, alias, err := a.resolveTarget(remaining[0], *issueNum, *project)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}
	meta, err := a.store().ReadSessionMeta(proj, issue, alias)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	fmt.Fprintf(a.Stdout, "Title:      %s\n", meta.Title)
	fmt.Fprintf(a.Stdout, "SessionID:  %s\n", meta.SessionID)
	fmt.Fprintf(a.Stdout, "CreatedAt:  %s\n", meta.CreatedAt)
	if meta.UpdatedAt != "" {
		fmt.Fprintf(a.Stdout, "UpdatedAt:  %s\n", meta.UpdatedAt)
	}
	if meta.Summary != "" {
		fmt.Fprintf(a.Stdout, "Summary:    %s\n", indentBlock(meta.Summary))
	}
	if meta.Cwd != "" {
		fmt.Fprintf(a.Stdout, "Cwd:        %s\n", meta.Cwd)
	}
	if meta.Git != nil {
		fmt.Fprintf(a.Stdout, "Git:        branch=%s commit=%s\n", meta.Git.Branch, meta.Git.Commit)
	}
	if meta.Parent != nil {
		fmt.Fprintf(a.Stdout, "Parent:     %s (session_id=%s)\n", meta.Parent.SessionAlias, meta.Parent.SessionID)
	}
	return 0
}

// runList handles: cci list [<issue>] [--all] [--project <name>] [--limit <n>] [--json] [--agents]
// Shows issues with their child sessions, sorted by most recent session date
// descending. With <issue> ("issue" or "project/issue") only that issue is shown.
// --json prints the same selection as JSON; --agents adds the running claude
// agent (from "claude agents --json") of each session.
func (a *App) runList(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	project := fs.String("project", "", "project name")
	all := fs.Bool("all", false, "list across all projects")
	limit := fs.Int("limit", 30, "max number of issues to display")
	asJSON := fs.Bool("json", false, "print as JSON")
	withAgents := fs.Bool("agents", false, "show running claude agents")
	if err := a.parseFlags(fs, args); err != nil {
		return 1
	}
	remaining := fs.Args()
	if len(remaining) > 1 {
		fmt.Fprintln(a.Stderr, "usage: cci list [<issue>] [--all] [--project <name>] [--limit <n>] [--json] [--agents]")
		return 1
	}

	store := a.store()

	var items []IssueWithSessionsProject
	var issue string
	if *all {
		if len(remaining) == 1 {
			issue = remaining[0]
			if err := ValidateIssueKey(issue); err != nil {
				fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
				return 1
			}
		}
		var err error
		items, err = store.ListAllCrossProject()
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
	} else {
		var proj string
		if len(remaining) == 1 {
			var err error
			proj, issue, err = a.parseIssueFlag(remaining[0], *project)
			if err != nil {
				fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
				return 1
			}
		} else {
			proj = *project
			if proj == "" {
				cwd, _ := os.Getwd()
				proj, _ = ResolveProjectPath(a.Config, cwd)
			}
		}
		list, err := store.ListAll(proj)
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
		for _, it := range list {
			items = append(items, IssueWithSessionsProject{Project: proj, IssueWithSessions: it})
		}
	}

	if issue != "" {
		items = filterIssue(items, issue)
		if len(items) == 0 {
			fmt.Fprintf(a.Stderr, "issue not found: %s\n", issue)
			return 1
		}
	}
	if *limit > 0 && len(items) > *limit {
		items = items[:*limit]
	}

	var agents map[string]AgentInfo
	if *withAgents {
		var err error
		agents, err = a.loadAgents(ctx)
		if err != nil {
			fmt.Fprintf(a.Stderr, "WARNING: cannot list claude agents: %v\n", err)
			agents = nil
		}
	}

	if *asJSON {
		return a.printListJSON(store, items, agents)
	}
	if len(items) == 0 {
		fmt.Fprintln(a.Stdout, "no issues found")
		return 0
	}
	a.printIssueList(store, items, *all, agents)
	return 0
}

// filterIssue keeps only the entries for the given issue key.
func filterIssue(items []IssueWithSessionsProject, issue string) []IssueWithSessionsProject {
	var out []IssueWithSessionsProject
	for _, it := range items {
		if it.IssueNumber == issue {
			out = append(out, it)
		}
	}
	return out
}

// listIssueJSON is one issue in cci list --json.
type listIssueJSON struct {
	Project    string            `json:"project"`
	Issue      string            `json:"issue"`
	IssueTitle string            `json:"issue_title"`
	Sessions   []listSessionJSON `json:"sessions"`
}

// listSessionJSON is one session in cci list --json.
type listSessionJSON struct {
	Alias     string         `json:"alias"`
	SessionID string         `json:"session_id"`
	Title     string         `json:"title"`
	Summary   string         `json:"summary"`
	CreatedAt string         `json:"created_at"`
	UpdatedAt string         `json:"updated_at"`
	Cwd       string         `json:"cwd"`
	Git       *GitInfo       `json:"git"`
	Parent    *ParentInfo    `json:"parent"`
	Agent     *listAgentJSON `json:"agent,omitempty"`
}

// sessionMeta reads a listed session's full metadata. ListAll only carries
// the fields it sorts and prints by, so title, cwd, git etc. come from here;
// a session whose file cannot be read again falls back to the listed fields.
func sessionMeta(store *MetadataStore, project, issue string, s SessionEntry) SessionMeta {
	meta, err := store.ReadSessionMeta(project, issue, s.Alias)
	if err != nil {
		return SessionMeta{Title: s.Alias, SessionID: s.SessionID, CreatedAt: s.CreatedAt, Summary: s.Summary}
	}
	return meta
}

func (a *App) printListJSON(store *MetadataStore, items []IssueWithSessionsProject, agents map[string]AgentInfo) int {
	out := make([]listIssueJSON, 0, len(items))
	for _, it := range items {
		ij := listIssueJSON{
			Project:    it.Project,
			Issue:      it.IssueNumber,
			IssueTitle: it.Title,
			Sessions:   make([]listSessionJSON, 0, len(it.Sessions)),
		}
		for _, s := range it.Sessions {
			meta := sessionMeta(store, it.Project, it.IssueNumber, s)
			sj := listSessionJSON{
				Alias:     s.Alias,
				SessionID: s.SessionID,
				Title:     meta.Title,
				Summary:   meta.Summary,
				CreatedAt: meta.CreatedAt,
				UpdatedAt: meta.UpdatedAt,
				Cwd:       meta.Cwd,
				Git:       meta.Git,
				Parent:    meta.Parent,
			}
			if ag, ok := agents[s.SessionID]; ok {
				sj.Agent = ag.toJSON()
			}
			ij.Sessions = append(ij.Sessions, sj)
		}
		out = append(out, ij)
	}
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}
	return 0
}

// printIssueList prints issues and their sessions for humans. With
// withProject each issue is prefixed by its project ("proj/issue"). A title
// that differs from the alias (cci set --title) follows the alias after " — ";
// a session with a running agent gets its "[kind state] cwd" at the end.
func (a *App) printIssueList(store *MetadataStore, items []IssueWithSessionsProject, withProject bool, agents map[string]AgentInfo) {
	for _, item := range items {
		prefix := ""
		if withProject && item.Project != "" {
			prefix = item.Project + "/"
		}
		if item.Title != "" {
			fmt.Fprintf(a.Stdout, "%s%s  %s\n", prefix, item.IssueNumber, item.Title)
		} else {
			fmt.Fprintf(a.Stdout, "%s%s\n", prefix, item.IssueNumber)
		}
		for _, s := range item.Sessions {
			shortID := s.SessionID
			if len(shortID) >= 8 {
				shortID = shortID[:8]
			}
			line := s.Alias
			meta := sessionMeta(store, item.Project, item.IssueNumber, s)
			if meta.Title != "" && meta.Title != s.Alias {
				line += "  — " + meta.Title
			}
			if ag, ok := agents[s.SessionID]; ok {
				line += "  " + agentLabel(ag)
			}
			fmt.Fprintf(a.Stdout, "  %-8s  %s\n", shortID, line)
			if summary := firstLine(s.Summary); summary != "" {
				fmt.Fprintf(a.Stdout, "  %-8s  %s\n", "", summary)
			}
		}
	}
}

// runRm handles: cci rm <alias|UUID> [--issue <issue>]
func (a *App) runRm(_ context.Context, args []string) int {
	fs := flag.NewFlagSet("rm", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number or key")
	project := fs.String("project", "", "project name")
	if err := a.parseFlags(fs, args); err != nil {
		return 1
	}
	remaining := fs.Args()

	// cci rm --issue <issue>: delete all sessions under the issue
	if len(remaining) == 0 && *issueNum != "" {
		proj, issue, err := a.parseIssueFlag(*issueNum, *project)
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
		sessions, err := a.store().ListSessions(proj, issue)
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
		if len(sessions) == 0 {
			// An issue folder with no sessions left (e.g. only .metadata.json)
			// is still something to remove; only a missing one is an error.
			if _, err := os.Stat(a.store().IssueDir(proj, issue)); err != nil {
				if os.IsNotExist(err) {
					fmt.Fprintf(a.Stderr, "no sessions found for issue %s\n", issue)
				} else {
					fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
				}
				return 1
			}
		}
		exitCode := 0
		for _, sess := range sessions {
			if err := a.store().DeleteSession(proj, issue, sess.Alias); err != nil {
				fmt.Fprintf(a.Stderr, "ERROR: %s: %v\n", sess.Alias, err)
				exitCode = 1
				continue
			}
			fmt.Fprintf(a.Stdout, "removed: %s/%s\n", issue, sess.Alias)
		}
		if exitCode == 0 {
			issueDir := a.store().IssueDir(proj, issue)
			if err := os.RemoveAll(issueDir); err != nil {
				fmt.Fprintf(a.Stderr, "ERROR: removing issue dir: %v\n", err)
				return 1
			}
			fmt.Fprintf(a.Stdout, "removed issue: %s\n", issue)
		}
		return exitCode
	}

	if len(remaining) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci rm <alias|UUID>... [--issue <issue>]")
		return 1
	}

	exitCode := 0
	for _, target := range remaining {
		proj, issue, alias, err := a.resolveTarget(target, *issueNum, *project)
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %s: %v\n", target, err)
			exitCode = 1
			continue
		}

		if err := a.store().DeleteSession(proj, issue, alias); err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %s: %v\n", target, err)
			exitCode = 1
			continue
		}
		fmt.Fprintf(a.Stdout, "removed: %s\n", alias)

		removed, err := a.store().RemoveIssueDirIfEmpty(proj, issue)
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: removing issue dir: %v\n", err)
			exitCode = 1
			continue
		}
		if removed {
			fmt.Fprintf(a.Stdout, "removed issue: %s\n", issue)
		}
	}
	return exitCode
}

// runResume handles: cci resume <UUID>
func (a *App) runResume(ctx context.Context, args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci resume <UUID>")
		return 1
	}

	loc, err := a.resolveByUUID(args[0])
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	fullID := loc.Meta.SessionID
	fmt.Fprintf(a.Stdout, "resuming: %s (%s)\n", loc.Alias, fullID)
	cmd := ExecCommandContext(ctx, "claude", "--resume", fullID)
	cmd.Stdin = a.stdin()
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if loc.Meta.Cwd != "" {
		cmd.Dir = loc.Meta.Cwd
	}
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(a.Stderr, "warning: claude exited: %v\n", err)
	}
	return 0
}

// runLog handles: cci log <UUID>
func (a *App) runLog(_ context.Context, args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci log <UUID>")
		return 1
	}

	loc, err := a.resolveByUUID(args[0])
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	locator := a.locator()
	path, err := locator.FindBySessionID(loc.Meta.SessionID)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	fmt.Fprintln(a.Stdout, path)
	return 0
}

// runConfig handles: cci config
func (a *App) runConfig(_ context.Context, _ []string) int {
	fmt.Fprintf(a.Stdout, "CCI_BASE:           %s\n", a.BaseDir)
	fmt.Fprintf(a.Stdout, "ProjectPathPolicy:  %s\n", a.Config.ProjectPathPolicy)
	fmt.Fprintf(a.Stdout, "SessionLogRoots:    %v\n", a.Config.SessionLogRoots)
	fmt.Fprintf(a.Stdout, "SessionIDKey:       %s\n", a.Config.SessionIDKey)
	fmt.Fprintf(a.Stdout, "ScanHeadLines:      %d\n", a.Config.ScanHeadLines)
	fmt.Fprintf(a.Stdout, "MaxLineSizeBytes:   %d\n", a.Config.MaxLineSizeBytes)
	if len(a.Config.ProjectPathCustom) > 0 {
		fmt.Fprintln(a.Stdout, "ProjectPathCustom:")
		for _, e := range a.Config.ProjectPathCustom {
			fmt.Fprintf(a.Stdout, "  %s -> %s\n", e.DirectoryPath, e.PathName)
		}
	}
	return 0
}

// runIndex handles: cci index rebuild
func (a *App) runIndex(_ context.Context, args []string) int {
	if len(args) < 1 || args[0] != "rebuild" {
		fmt.Fprintln(a.Stderr, "usage: cci index rebuild")
		return 1
	}
	locator := a.locator()
	if err := locator.RebuildIndex(); err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: rebuild index: %v\n", err)
		return 1
	}
	fmt.Fprintln(a.Stdout, "index rebuilt successfully")
	return 0
}

// indentBlock aligns the continuation lines of a multi-line value under the
// "Summary:    " label used by show/set output.
func indentBlock(s string) string {
	return strings.ReplaceAll(s, "\n", "\n            ")
}

// firstLine returns the first non-empty line of s, for one-line list output.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}
