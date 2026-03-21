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
cci <issue_number> <alias>       # Create a session
claude --resume <session_id>     # Resume in Claude Code
cci duplicate <base> [new]       # Fork a session
```

## Commands

### create

```bash
cci <issue_number> <alias>
```

Creates an issue directory and session metadata.
If the alias already exists, prompts for `[c]ancel / [r]eplace / [k]eep both`.

### duplicate

```bash
cci duplicate <base_alias> [<new_alias>] --issue <number> [options]
```

Clones the base session's JSONL, remapping all `uuid` / `parentUuid` values to new UUIDs.

| Option | Description |
|--------|-------------|
| `--issue <number>` | **Required.** Issue number |
| `--project <name>` | Project name (inferred from cwd if omitted) |
| `--replace` | Overwrite on conflict |
| `--keep-both` | Auto-suffix on conflict |
| `--cancel` | Abort on conflict |
| `--sanitize-parent` | Clear unresolved parentUuid |
| `--rebuild-index` | Rebuild index before locating |
| `--session-log-root <path>` | Temporarily override JSONL search root |

If `new_alias` is omitted, `<base>__dup-YYYYMMDD-HHMMSS` is generated automatically.

### list

```bash
cci list                          # List issues
cci list <issue_number>           # List sessions for an issue
cci list --project <name>         # Specify project
```

### show

```bash
cci show <alias> --issue <number>
```

Displays session metadata details.

### mv

```bash
cci mv <old_alias> <new_alias> --issue <number>
```

Renames a session alias.

### index rebuild

```bash
cci index rebuild
```

Rebuilds the sessionId-to-JSONL-path index.

## Directory Structure

```
$CCI_BASE/
  <project>/
    <issue_number>/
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
  "session_id": "uuid-...",
  "created_at": "2026-03-05T10:00:00Z",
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
