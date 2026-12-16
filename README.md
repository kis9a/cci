# cci - Claude Code Issue Session Manager

A CLI tool for managing Claude Code sessions per Issue.
Enables session forking by cloning JSONL files with full UUID/parentUuid chain normalization.

## Installation

```bash
go install github.com/kis9a/cci/cmd/cci@latest
```

## Environment Variables

| Variable | Description | Default |
|----------|-------------|---------|
| `CCI_BASE` | Metadata storage directory | `~/.cci` |
| `CCI_SESSION_LOG_ROOTS` | JSONL search roots (`:` separated) | `~/.claude/projects` |

## Basic Flow

```bash
cci new <issue> <alias>          # Create a session
claude --resume <session_id>     # Resume in Claude Code
cci duplicate <base> [new]       # Fork a session
cci set <alias|UUID> --summary "what this session is about"
```

`<issue>` is either a GitHub issue number or any key for work that has no issue
(see [Issue keys](#issue-keys)).

`title` and `summary` are both optional free-form metadata: `summary` is meant
for a description of what a session is doing, written or updated at any time.

## Commands

### create

```bash
cci new <issue> <alias> [--summary <text>]
```

Creates an issue directory and session metadata.
When `<issue>` is a number, the issue title is fetched with `gh`.
If the alias already exists, prompts for `[c]ancel / [r]eplace / [k]eep both`.

### import

```bash
cci import <session_id> --issue <issue> [alias] [--summary <text>] [--cwd <path>]
```

Registers an existing `claude` session (found by full ID or 8+ character prefix)
under an issue. `alias` defaults to the first 8 characters of the session ID.

| Option | Description |
|--------|-------------|
| `--issue <issue>` | **Required.** Issue number or key |
| `--project <name>` | Project name (inferred from cwd if omitted) |
| `--summary <text>` | Session summary (`-` reads stdin) |
| `--cwd <path>` | Record `<path>` as the session's `cwd` and read git info from it |

By default the session's `cwd` and `git` metadata come from the directory
`cci import` runs in. With `--cwd`, they come from `<path>` instead, so a
session that ran in another worktree can be imported from the main checkout:

```bash
cci import a1b2c3d4 --issue 1234 review-a --cwd ../wt/review-a
```

The project is still inferred from where `cci` runs (or `--project`); only the
recorded `cwd` / `git` change. A relative `<path>` is made absolute, and a path
that is not an existing directory is an error.

### duplicate

```bash
cci duplicate <base_alias> [<new_alias>] --issue <issue> [options]
```

Clones the base session's JSONL, remapping all `uuid` / `parentUuid` values to new UUIDs.

| Option | Description |
|--------|-------------|
| `--issue <issue>` | **Required.** Issue number or key |
| `--project <name>` | Project name (inferred from cwd if omitted) |
| `--replace` | Overwrite on conflict |
| `--keep-both` | Auto-suffix on conflict |
| `--cancel` | Abort on conflict |
| `--summary <text>` | Summary for the new session (defaults to the base session's) |
| `--sanitize-parent` | Clear unresolved parentUuid |
| `--rebuild-index` | Rebuild index before locating |
| `--session-log-root <path>` | Temporarily override JSONL search root |

If `new_alias` is omitted, `<base>__dup-YYYYMMDD-HHMMSS` is generated automatically.

### list

```bash
cci list                          # List issues
cci list <issue>                  # List sessions for an issue
cci list --project <name>         # Specify project
cci list --all                    # List across all projects
cci list --limit 10               # Show at most 10 issues (default 30)
cci list --json                   # Same selection as JSON
cci list --agents                 # Show the running claude agent of each session
```

A session whose title differs from its alias (set with `cci set --title`)
shows it after the alias:

```
42  Issue title
  9c0d1e2f  worker-ui  — UI rework  [bg working] /path/to/worktree
            first line of the summary
```

`--json` honours `<issue>`, `--all`, `--project` and `--limit`, and prints
`[]` (exit 0) when there is nothing to list; an unknown `<issue>` is still an
error:

```json
[{"project": "", "issue": "42", "issue_title": "Issue title",
  "sessions": [{"alias": "worker-ui", "session_id": "...", "title": "UI rework",
    "summary": "...", "created_at": "...", "updated_at": "...", "cwd": "...",
    "git": {"root": "...", "branch": "...", "commit": "..."},
    "parent": {"session_alias": "...", "session_id": "...", "forked_at": "..."}}]}]
```

`--agents` runs `claude agents --json` and matches its entries to sessions by
session ID, appending `[kind state status] cwd` (`bg` = background) to each
running session; with `--json` such sessions get an
`"agent": {"name", "kind", "state", "status", "cwd"}` object. If `claude` is
missing or fails, a warning goes to stderr and the list is printed without
agents.

### show

```bash
cci show <alias> --issue <issue>
```

Displays session metadata details.

### reply

```bash
cci reply <alias|UUID> [--issue <issue>] [--all] [--json]
```

Prints the last assistant text reply of a session, read from its JSONL log, so
the final answer of a Claude Code worker run in the background can be collected
without opening the log. Only the `text` blocks of assistant messages count;
messages that hold only tool calls or thinking are ignored.

| Option | Description |
|--------|-------------|
| `--issue <issue>` | Issue number or key (not needed when the target is a UUID) |
| `--all` | Print every assistant reply in order, each under a `----- [n/N] -----` separator |
| `--json` | Print `{"session_id": ..., "alias": ..., "text": ...}` (with `--all`, also `"texts": [...]`) |

```bash
cci reply worker-a --issue 1234
cci reply a1b2c3d4 --json | jq -r .text
```

Lines that are not valid JSON, and lines longer than `maxLineSizeBytes` (config, default 10MB), are
skipped. When the log holds no assistant text yet (for example the session is
still starting), a hint is printed to stderr and the exit code is 1.

### mv

```bash
cci mv <old_alias> <new_alias> --issue <issue>
```

Renames a session alias. The title follows the new alias unless it was set
explicitly with `cci set --title` (recorded as `title_pinned`), in which case it
is preserved along with the summary. Renaming onto an existing alias is refused
rather than overwriting it; renaming to the same name is a no-op.

### set

```bash
cci set <alias|UUID> [--title <text>] [--summary <text>] [--append] [--issue <issue>]
```

Updates a session's `title` and/or `summary` in place, stamping `updated_at`.
Only the flags you pass are changed, and the JSONL log is never touched, so a
session's description can be written and refined at any point during its life.

| Option | Description |
|--------|-------------|
| `--title <text>` | Set the human-readable title (independent of the alias) |
| `--summary <text>` | Set the summary. `-` reads it from stdin; `""` clears it |
| `--append` | Append to the existing summary instead of replacing it |
| `--issue <issue>` | Issue number or key (not needed when the target is a UUID) |

```bash
cci set review-a --issue 1234 --summary "Repro of the flaky checkout test"
cci set a1b2c3d4 --summary "Confirmed: time.Now leaks into the fixture" --append
cci set a1b2c3d4 --summary -  <<'EOF'
Multi-line summaries can be piped in on stdin,
which keeps long text out of argv.
EOF
```

`--summary` is also accepted by `new`, `import`, and `duplicate`, so a session
can be described the moment it is created:

```bash
cci new 1234 review-a --summary "Repro of the flaky checkout test"
cci import a1b2c3d4 --issue 1234 --summary "Imported from an ad-hoc session"
cci duplicate review-a review-b --issue 1234 --summary "Fork: try the fake clock"
```

`duplicate` inherits the base session's summary when `--summary` is omitted.

By convention the first line of a summary is a status tag and a short note,
`[working|review|blocked|done|merged] <note>`, so `cci list` shows each
session's state at a glance:

```bash
cci set review-a --issue 1234 --summary "[review] fix is up, waiting on CI"
```

When a non-empty summary given to `set`, `new`, `import`, or `duplicate` does
not start with such a line (it must begin with `[` and contain `]`), cci prints
a warning on stderr but still stores the summary and exits 0. With `--append`
the first line of the combined summary is checked. An inherited summary
(`duplicate` without `--summary`) and `--summary ""` are not checked.

Note that `--summary -` reads stdin to EOF. `new` hands stdin to `claude`, so it
reopens `/dev/tty` afterwards and fails with a hint when there is no terminal.
`duplicate` only needs stdin back if it reaches the interactive conflict prompt,
so it works without a terminal unless the alias already exists (pass
`--replace` / `--keep-both` / `--cancel` to decide non-interactively).

Flags may be written before or after the positional arguments, so
`cci show <alias> --issue 5` now works; previously flags placed after a
positional argument were silently ignored. An alias that looks like a UUID
prefix (8+ hex characters) is resolved as an alias when `--issue` is given and a
session of that name exists. An explicit `--issue` also scopes UUID lookup to
that issue, so a target that is not found there is reported instead of silently
resolving to a session in another issue or project; omit `--issue` to search
every project.

### rm

```bash
cci rm <alias|UUID>... [--issue <issue>]
cci rm --issue <issue>
```

Removes session metadata (the JSONL log is left alone). When the last session
of an issue is removed, the issue folder (now holding only `.metadata.json`) is
removed as well and `removed issue: <issue>` is printed; a folder holding any
other file is kept.

`cci rm --issue <issue>` removes every session of the issue and then the issue
folder. It also succeeds on an issue folder with no sessions left; it is an
error only when the issue folder does not exist.

### index rebuild

```bash
cci index rebuild
```

Rebuilds the sessionId-to-JSONL-path index.

## Issue keys

Sessions are grouped by an issue key, which is one of:

- **A GitHub issue number** (`1234`): `cci new` / `import` / `duplicate` fetch the
  issue title with `gh issue view`.
- **Any free-form key** for work without an issue (`refactor-auth`,
  `spike_2026.11`): `gh` is not called, and `cci list` shows the key with no title.

A key becomes a directory name, so it must match `[A-Za-z0-9][A-Za-z0-9._-]*`
(max 128 chars). `/` is not allowed: in `--issue` it separates the project
(`--issue myproj/refactor-auth`).

```bash
cci new refactor-auth main
cci show main --issue refactor-auth
```

## Directory Structure

```
$CCI_BASE/
  <project>/
    <issue>/
      .metadata.json          # Issue metadata
      <alias>.json            # Session metadata
  .index/
    sessions.json             # sessionId -> JSONL path index
```

## Config File

Optional `$CCI_BASE/.config`:

```json
{
  "sessionLogRoots": ["~/.claude/projects"],
  "sessionIdKey": "sessionId",
  "scanHeadLines": 50,
  "maxLineSizeBytes": 10485760,
  "projectPathPolicy": "custom",
  "projectPathCustomConfig": [
    {"directoryPath": "~/dev/myorg", "pathName": "myorg"}
  ]
}
```

`projectPathPolicy` can be `"basename"` (default), `"none"`, or `"custom"`.
When `"custom"`, `projectPathCustomConfig` maps cwd prefixes to project names.

## Session Metadata Format

```json
{
  "title": "review-a",
  "title_pinned": true,
  "summary": "Repro of the flaky checkout test; suspect the clock stub.",
  "session_id": "uuid-...",
  "created_at": "2026-03-05T10:00:00Z",
  "updated_at": "2026-03-06T09:12:00Z",
  "cwd": "/path/to/project",
  "git": {
    "branch": "feature-x",
    "commit": "abc1234"
  },
  "parent": {
    "session_alias": "base",
    "session_id": "uuid-...",
    "forked_at": "2026-03-05T11:00:00Z"
  }
}
```

## JSONL Duplication

The `duplicate` command processes JSONL in two passes:

1. **Pass 1**: Read all lines and build a UUID mapping (old UUID -> new UUID)
2. **Pass 2**: Rewrite `sessionId`, `uuid`, and `parentUuid` using the mapping

This correctly handles forward references in `parentUuid` (DAG structures).

## Development

```bash
go test ./... -race -count=1
go vet ./...
go build ./cmd/cci
```

## License

MIT
