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
	Stdout  io.Writer
	Stderr  io.Writer
	Now     func() time.Time
	BaseDir string
	Config  Config
	Verbose bool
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
		Now:     time.Now,
		BaseDir: baseDir,
		Config:  cfg,
	}, nil
}

// Run dispatches to the appropriate subcommand.
// Handles global --verbose flag before dispatching.
func (a *App) Run(ctx context.Context, args []string) int {
	// Extract global --verbose flag
	var filtered []string
	for _, arg := range args {
		if arg == "--verbose" || arg == "-v" {
			a.Verbose = true
		} else {
			filtered = append(filtered, arg)
		}
	}
	args = filtered

	if a.Verbose {
		slog.SetDefault(slog.New(slog.NewTextHandler(a.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
	}

	if len(args) < 1 {
		fmt.Fprintln(a.Stderr, "usage: cci <command> [args...]")
		fmt.Fprintln(a.Stderr, "commands: new, duplicate, import, mv, rm, show, resume, log, config, list, index")
		return 1
	}

	switch args[0] {
	case "new", "create":
		if len(args) < 3 {
			fmt.Fprintln(a.Stderr, "usage: cci new <IssueNumber> <alias>")
			return 1
		}
		return a.runCreate(ctx, args[1], args[2])
	case "duplicate", "dup", "cp":
		return a.runDuplicate(ctx, args[1:])
	case "mv":
		return a.runMv(ctx, args[1:])
	case "rm":
		return a.runRm(ctx, args[1:])
	case "show":
		return a.runShow(ctx, args[1:])
	case "resume":
		return a.runResume(ctx, args[1:])
	case "log":
		return a.runLog(ctx, args[1:])
	case "config":
		return a.runConfig(ctx, args[1:])
	case "list", "ls":
		return a.runList(ctx, args[1:])
	case "index":
		return a.runIndex(ctx, args[1:])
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
  new <IssueNumber> <alias>               Create session metadata and launch claude
  import <session_id> --issue <number>   Import an existing claude session into cci
  cp <base_alias|UUID> [<new>]           Duplicate a session (alias: dup)
  mv <old_alias|UUID> <new_alias>        Rename a session
  rm <alias|UUID>                        Remove a session
  resume <UUID>                          Resume a claude session
  show <alias|UUID>                      Show session metadata
  log <UUID>                             Show JSONL file path for a session
  config                                 Show current configuration
  list [--all]                            List all issues and sessions
  index rebuild                          Rebuild session index

Global Options:
  --verbose, -v           Enable verbose output

Command Options:
  --issue <number>        Specify issue number (not needed with UUID)
  --project <name>        Specify project name
  --sanitize-parent       Clear unresolved parentUuid references
  --rebuild-index         Rebuild index before locating session
  --all                   List across all projects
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
