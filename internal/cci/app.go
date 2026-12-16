package cci

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// App is the main application struct, serving as the entry point for all commands.
type App struct {
	Stdout io.Writer
	Stderr io.Writer
	// Stdin is the interactive input for prompts and for the claude child
	// process. It is a *os.File because a child process needs a real terminal,
	// not a pipe. nil means os.Stdin.
	Stdin   *os.File
	Now     func() time.Time
	BaseDir string
	Config  Config
	Verbose bool

	// openTTYFunc opens the controlling terminal; nil uses /dev/tty. Overridden
	// in tests, where the test process may or may not have a terminal.
	openTTYFunc func() (*os.File, error)
	// stdinConsumed records that "--summary -" read stdin to EOF, so it has to
	// be restored from the terminal before any later interactive use.
	stdinConsumed bool
	// promptUnavailable records that a conflict prompt had to give up because
	// stdin could not be restored; the cancel it returns is a failure, not a
	// choice the user made.
	promptUnavailable bool
	// agentsFunc returns the output of "claude agents --json" (cci list
	// --agents); nil runs claude. Overridden in tests.
	agentsFunc func(ctx context.Context) ([]byte, error)
}

// stdin returns the interactive input to use.
func (a *App) stdin() *os.File {
	if a.Stdin != nil {
		return a.Stdin
	}
	return os.Stdin
}

// openTTY opens the controlling terminal, so stdin can be restored after it has
// been consumed (see resolveSummary).
func (a *App) openTTY() (*os.File, error) {
	if a.openTTYFunc != nil {
		return a.openTTYFunc()
	}
	return os.OpenFile("/dev/tty", os.O_RDWR, 0)
}

// NewApp creates a new App with defaults.
func NewApp() (*App, error) {
	baseDir := ResolveCCIBase()
	if baseDir == "" {
		return nil, fmt.Errorf("cannot determine CCI_BASE: set CCI_BASE env or ensure HOME is set")
	}
	cfg, err := LoadConfig(baseDir)
	if err != nil {
		slog.Warn("failed to load config, using defaults", "error", err)
		cfg = DefaultConfig()
	}
	return &App{
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		Stdin:   os.Stdin,
		Now:     time.Now,
		BaseDir: baseDir,
		Config:  cfg,
	}, nil
}

// isGlobalFlag reports whether arg is one of the global (pre-subcommand) flags.
func isGlobalFlag(arg string) bool {
	return arg == "--verbose" || arg == "-v"
}

// enableVerbose turns on debug logging.
func (a *App) enableVerbose() {
	a.Verbose = true
	slog.SetDefault(slog.New(slog.NewTextHandler(a.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
}

// stripGlobalFlags removes the global flags from a subcommand's arguments.
// Only safe for subcommands that define no value-taking flags of their own;
// everything else picks the global flags up through App.parseFlags.
func (a *App) stripGlobalFlags(args []string) []string {
	var out []string
	for _, arg := range args {
		if isGlobalFlag(arg) {
			a.enableVerbose()
			continue
		}
		out = append(out, arg)
	}
	return out
}

// Run dispatches to the appropriate subcommand.
// Handles global --verbose flag before dispatching.
func (a *App) Run(ctx context.Context, args []string) int {
	// Consume the global flags that precede the subcommand name. Flags that
	// come after it belong to the subcommand and are parsed there: removing
	// them here would silently steal the value of the preceding flag, as in
	// "cci set s --title -v --summary S".
	for len(args) > 0 && isGlobalFlag(args[0]) {
		a.enableVerbose()
		args = args[1:]
	}

	if len(args) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci <command> [args...]")
		fmt.Fprintln(a.Stderr, "commands: new, duplicate, import, mv, set, rm, show, reply, resume, log, config, list, index")
		return 1
	}

	switch args[0] {
	case "new", "create":
		return a.runCreate(ctx, args[1:])
	case "duplicate", "dup", "cp":
		return a.runDuplicate(ctx, args[1:])
	case "mv":
		return a.runMv(ctx, args[1:])
	case "rm":
		return a.runRm(ctx, args[1:])
	case "set":
		return a.runSet(ctx, args[1:])
	case "show":
		return a.runShow(ctx, args[1:])
	case "reply":
		return a.runReply(ctx, args[1:])
	case "resume":
		return a.runResume(ctx, a.stripGlobalFlags(args[1:]))
	case "log":
		return a.runLog(ctx, a.stripGlobalFlags(args[1:]))
	case "config":
		return a.runConfig(ctx, a.stripGlobalFlags(args[1:]))
	case "list", "ls":
		return a.runList(ctx, args[1:])
	case "index":
		return a.runIndex(ctx, a.stripGlobalFlags(args[1:]))
	case "import":
		return a.runImport(ctx, args[1:])
	case "help", "--help", "-h":
		a.printHelp()
		return 0
	case "version", "--version":
		fmt.Fprintln(a.Stdout, "cci version dev")
		return 0
	default:
		fmt.Fprintf(a.Stderr, "unknown command: %s\n", args[0])
		a.printHelp()
		return 1
	}
}

func (a *App) printHelp() {
	fmt.Fprintln(a.Stdout, `cci - Claude Code Issue session manager

Usage:
  cci [--verbose] <command> [args...]

Commands:
  new <issue> <alias>                    Create session metadata and launch claude
  import <session_id> --issue <issue>    Import an existing claude session into cci
                                         (--cwd <path> records cwd/git from <path>)
  cp <base_alias|UUID> [<new>]           Duplicate a session (alias: dup)
  mv <old_alias|UUID> <new_alias>        Rename a session
  set <alias|UUID> [--title|--summary]   Update a session's title and/or summary
  rm <alias|UUID> | --issue <issue>      Remove sessions (and the issue once it is empty)
  resume <UUID>                          Resume a claude session
  show <alias|UUID>                      Show session metadata
  reply <alias|UUID> [--all] [--json]    Print the session's last assistant reply
  log <UUID>                             Show JSONL file path for a session
  config                                 Show current configuration
  list [<issue>] [--all] [--json] [--agents]
                                         List issues and sessions (one issue with <issue>;
                                         --json for machine output, --agents adds running agents)
  index rebuild                          Rebuild session index

Global Options:
  --verbose, -v           Enable verbose output

Command Options:
  --issue <issue>         Specify issue number or key (not needed with UUID)

  <issue> is a GitHub issue number (title fetched via gh) or any key for
  work without an issue: letters, digits, '.', '_', '-' (e.g. refactor-auth)
  --project <name>        Specify project name
  --title <text>          Set the session title (set)
  --summary <text>        Set the session summary ("-" reads stdin; new/import/cp/set)
                          first line should be "[working|review|blocked|done|merged] <note>"
                          (warns on stderr otherwise)
  --cwd <path>            Record cwd and git info from <path> (import)
  --append                Append to the existing summary instead of replacing (set)
  --sanitize-parent       Clear unresolved parentUuid references
  --rebuild-index         Rebuild index before locating session
  --all                   List across all projects (list); every reply (reply)
  --limit <n>             Max number of issues to list (list; default 30)
  --json                  Print as JSON (list, reply)
  --agents                Show the running claude agent of each session (list)
  --replace               Overwrite existing session on conflict
  --keep-both             Auto-suffix on conflict
  --cancel                Abort on conflict`)
}

func (a *App) store() *MetadataStore {
	return &MetadataStore{
		BaseDir: a.BaseDir,
		Now:     a.Now,
	}
}

func (a *App) locator() *SessionLogLocator {
	return &SessionLogLocator{
		Roots:         a.Config.SessionLogRoots,
		ScanHeadLines: a.Config.ScanHeadLines,
		MaxLineSize:   a.Config.MaxLineSizeBytes,
		SessionIDKey:  a.Config.SessionIDKey,
		IndexPath:     filepath.Join(a.BaseDir, ".index", "sessions.json"),
	}
}
