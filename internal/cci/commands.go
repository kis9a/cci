package cci

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ExecCommandContext wraps exec.CommandContext for testability.
var ExecCommandContext = exec.CommandContext

var uuidFullPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var uuidPrefixPattern = regexp.MustCompile(`^[0-9a-f]{8,}$`)

// isUUID returns true if s looks like a full UUID or a hex prefix (8+ chars).
func isUUID(s string) bool {
	return uuidFullPattern.MatchString(s) || uuidPrefixPattern.MatchString(s)
}

// parseIssueFlag parses a "project/issue" or plain "issue" value from --issue flag.
// If the value contains "/", the part before is the project and the part after is the issue.
// projectFlag is the value of --project; if non-empty it takes precedence.
func (a *App) parseIssueFlag(issueFlag, projectFlag string) (proj, issue string) {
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
	return proj, issue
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
		return nil, fmt.Errorf("session not found for UUID %s", sessionID)
	}
	return loc, nil
}

// runCreate handles: cci <IssueNumber> <alias>
func (a *App) runCreate(ctx context.Context, issueNumber, alias string) int {
	cwd, _ := os.Getwd()
	project, err := ResolveProjectPath(a.Config, cwd)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: resolve project path: %v\n", err)
		return 1
	}

	store := a.store()

	// Check for duplicate
	if store.SessionExists(project, issueNumber, alias) {
		choice := a.promptConflictPolicy(alias)
		switch choice {
		case "c":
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

	// Launch claude with the new session ID so the JSONL file gets created.
	// Use git root as working directory so Claude saves JSONL in the correct project dir.
	fmt.Fprintf(a.Stdout, "\nStarting claude session...\n")
	cmd := ExecCommandContext(ctx, "claude", "--session-id", sessionID)
	cmd.Stdin = os.Stdin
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
	fmt.Fprintf(a.Stderr, "session %q already exists. [c]ancel / [r]eplace / [k]eep both? ", alias)
	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(strings.ToLower(line))
}

// importSession imports an unmanaged claude session into CCI.
// It locates the JSONL file by session ID, extracts the full session ID,
// and creates CCI metadata.
func (a *App) importSession(ctx context.Context, sessionIDPrefix, project, issueNumber, alias string) (*SessionLocation, error) {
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
	cwd, _ := os.Getwd()
	git := DetectGitInfoContext(ctx, cwd)

	meta := SessionMeta{
		Title:     alias,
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

// runImport handles: cci import <session_id> --issue <number> [alias]
func (a *App) runImport(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number (required)")
	project := fs.String("project", "", "project name")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	remaining := fs.Args()
	if len(remaining) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci import <session_id> --issue <number> [alias]")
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

	proj, issue := a.parseIssueFlag(*issueNum, *project)

	loc, err := a.importSession(ctx, sessionIDPrefix, proj, issue, alias)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}

	fmt.Fprintf(a.Stdout, "imported: %s/%s/%s\n", proj, issue, loc.Alias)
	fmt.Fprintf(a.Stdout, "session_id: %s\n", loc.Meta.SessionID)
	return 0
}

// runDuplicate handles: cci duplicate <base_alias> [<new_alias>]
func (a *App) runDuplicate(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("duplicate", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number")
	project := fs.String("project", "", "project name")
	sanitize := fs.Bool("sanitize-parent", false, "clear unresolved parentUuid")
	rebuildIdx := fs.Bool("rebuild-index", false, "rebuild index before locate")
	sessionLogRoot := fs.String("session-log-root", "", "override session log root directory")
	replace := fs.Bool("replace", false, "overwrite existing session on conflict")
	keepBoth := fs.Bool("keep-both", false, "auto-suffix on conflict")
	cancel := fs.Bool("cancel", false, "abort on conflict")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	remaining := fs.Args()
	if len(remaining) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci duplicate <base_alias|UUID> [<new_alias>] [--issue <number>]")
		return 1
	}

	var baseAlias, newAlias string
	var proj string

	// UUID mode: cci duplicate <UUID> [<new_alias>]
	if isUUID(remaining[0]) {
		loc, err := a.resolveByUUID(remaining[0])
		if err != nil {
			// Fallback: try to find unmanaged session and auto-import
			if *issueNum == "" {
				fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
				fmt.Fprintln(a.Stderr, "hint: session not managed by cci. Use --issue <number> to auto-import, or run: cci import <session_id> --issue <number>")
				return 1
			}
			var parsedIssue string
			proj, parsedIssue = a.parseIssueFlag(*issueNum, *project)
			*issueNum = parsedIssue
			fmt.Fprintf(a.Stderr, "session not in cci, auto-importing...\n")
			imported, importErr := a.importSession(ctx, remaining[0], proj, *issueNum, "")
			if importErr != nil {
				fmt.Fprintf(a.Stderr, "ERROR: auto-import failed: %v\n", importErr)
				return 1
			}
			fmt.Fprintf(a.Stderr, "imported: %s/%s/%s (session_id: %s)\n", proj, *issueNum, imported.Alias, imported.Meta.SessionID)
			loc = imported
		}
		baseAlias = loc.Alias
		if *issueNum == "" {
			*issueNum = loc.IssueNumber
		}
		proj = loc.Project
		if len(remaining) >= 2 {
			newAlias = remaining[1]
		}
	} else {
		baseAlias = remaining[0]
		if len(remaining) >= 2 {
			newAlias = remaining[1]
		}
		if *issueNum == "" {
			fmt.Fprintln(a.Stderr, "ERROR: --issue is required for duplicate (or use UUID)")
			return 1
		}
		var parsedIssue string
		proj, parsedIssue = a.parseIssueFlag(*issueNum, *project)
		*issueNum = parsedIssue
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

	result, err := Duplicate(a.store(), locator, a.Config, DuplicateOptions{
		BaseAlias:      baseAlias,
		NewAlias:       newAlias,
		IssueNumber:    *issueNum,
		IssueTitle:     issueTitle,
		Project:        proj,
		SanitizeParent: *sanitize,
		RebuildIndex:   *rebuildIdx,
		DupPolicy:      dupPolicy,
		PromptFunc:     a.promptConflictPolicy,
	})
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}
	if result.Cancelled {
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
	return 0
}

// runMv handles: cci mv <old_alias|UUID> <new_alias>
func (a *App) runMv(_ context.Context, args []string) int {
	fs := flag.NewFlagSet("mv", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number")
	project := fs.String("project", "", "project name")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	remaining := fs.Args()
	if len(remaining) < 2 {
		fmt.Fprintln(a.Stderr, "usage: cci mv <old_alias|UUID> <new_alias> [--issue <number>]")
		return 1
	}

	var proj, issue, oldAlias string

	if isUUID(remaining[0]) {
		loc, err := a.resolveByUUID(remaining[0])
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
		proj = loc.Project
		issue = loc.IssueNumber
		oldAlias = loc.Alias
	} else {
		if *issueNum == "" {
			fmt.Fprintln(a.Stderr, "ERROR: --issue is required (or use UUID)")
			return 1
		}
		oldAlias = remaining[0]
		proj, issue = a.parseIssueFlag(*issueNum, *project)
	}

	if err := a.store().RenameSession(proj, issue, oldAlias, remaining[1]); err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}
	fmt.Fprintf(a.Stdout, "renamed: %s -> %s\n", oldAlias, remaining[1])
	return 0
}

// runShow handles: cci show <alias|UUID>
func (a *App) runShow(_ context.Context, args []string) int {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number")
	project := fs.String("project", "", "project name")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	remaining := fs.Args()
	if len(remaining) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci show <alias|UUID> [--issue <number>]")
		return 1
	}

	var meta SessionMeta
	var err error

	if isUUID(remaining[0]) {
		loc, locErr := a.resolveByUUID(remaining[0])
		if locErr != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", locErr)
			return 1
		}
		meta = loc.Meta
	} else {
		if *issueNum == "" {
			fmt.Fprintln(a.Stderr, "ERROR: --issue is required (or use UUID)")
			return 1
		}
		proj, issue := a.parseIssueFlag(*issueNum, *project)
		meta, err = a.store().ReadSessionMeta(proj, issue, remaining[0])
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
	}

	fmt.Fprintf(a.Stdout, "Title:      %s\n", meta.Title)
	fmt.Fprintf(a.Stdout, "SessionID:  %s\n", meta.SessionID)
	fmt.Fprintf(a.Stdout, "CreatedAt:  %s\n", meta.CreatedAt)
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

// runList handles: cci list
// Shows all issues with their child sessions, sorted by most recent session date descending.
func (a *App) runList(_ context.Context, args []string) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	project := fs.String("project", "", "project name")
	all := fs.Bool("all", false, "list across all projects")
	limit := fs.Int("limit", 30, "max number of issues to display")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	store := a.store()

	if *all {
		return a.listAllProjects(store, *limit)
	}

	proj := *project
	if proj == "" {
		cwd, _ := os.Getwd()
		proj, _ = ResolveProjectPath(a.Config, cwd)
	}

	items, err := store.ListAll(proj)
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}
	if len(items) == 0 {
		fmt.Fprintln(a.Stdout, "no issues found")
		return 0
	}

	if *limit > 0 && len(items) > *limit {
		items = items[:*limit]
	}

	a.printIssueList(items, "")
	return 0
}

func (a *App) listAllProjects(store *MetadataStore, limit int) int {
	items, err := store.ListAllCrossProject()
	if err != nil {
		fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
		return 1
	}
	if len(items) == 0 {
		fmt.Fprintln(a.Stdout, "no issues found")
		return 0
	}

	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}

	for _, item := range items {
		a.printIssueList([]IssueWithSessions{item.IssueWithSessions}, item.Project)
	}
	return 0
}

func (a *App) printIssueList(items []IssueWithSessions, project string) {
	for _, item := range items {
		prefix := ""
		if project != "" {
			prefix = project + "/"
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
			fmt.Fprintf(a.Stdout, "  %s  %s\n", shortID, s.Alias)
		}
	}
}

// runRm handles: cci rm <alias|UUID> [--issue <number>]
func (a *App) runRm(_ context.Context, args []string) int {
	fs := flag.NewFlagSet("rm", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	issueNum := fs.String("issue", "", "issue number")
	project := fs.String("project", "", "project name")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	remaining := fs.Args()

	// cci rm --issue <number>: delete all sessions under the issue
	if len(remaining) == 0 && *issueNum != "" {
		proj, issue := a.parseIssueFlag(*issueNum, *project)
		sessions, err := a.store().ListSessions(proj, issue)
		if err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %v\n", err)
			return 1
		}
		if len(sessions) == 0 {
			fmt.Fprintf(a.Stderr, "no sessions found for issue %s\n", issue)
			return 1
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
		fmt.Fprintln(a.Stderr, "usage: cci rm <alias|UUID>... [--issue <number>]")
		return 1
	}

	exitCode := 0
	for _, target := range remaining {
		var proj, issue, alias string

		if isUUID(target) {
			loc, err := a.resolveByUUID(target)
			if err != nil {
				fmt.Fprintf(a.Stderr, "ERROR: %s: %v\n", target, err)
				exitCode = 1
				continue
			}
			proj = loc.Project
			issue = loc.IssueNumber
			alias = loc.Alias
		} else {
			if *issueNum == "" {
				fmt.Fprintf(a.Stderr, "ERROR: %s: --issue is required (or use UUID)\n", target)
				exitCode = 1
				continue
			}
			alias = target
			proj, issue = a.parseIssueFlag(*issueNum, *project)
		}

		if err := a.store().DeleteSession(proj, issue, alias); err != nil {
			fmt.Fprintf(a.Stderr, "ERROR: %s: %v\n", target, err)
			exitCode = 1
			continue
		}
		fmt.Fprintf(a.Stdout, "removed: %s\n", alias)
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
	cmd.Stdin = os.Stdin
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
