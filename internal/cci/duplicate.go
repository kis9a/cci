package cci

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/google/uuid"
)

// DuplicatePolicy controls what happens when the new alias already exists.
type DuplicatePolicy string

const (
	DupPolicyPrompt  DuplicatePolicy = ""        // interactive prompt (default)
	DupPolicyCancel  DuplicatePolicy = "cancel"  // abort
	DupPolicyReplace DuplicatePolicy = "replace" // overwrite (old session log is not deleted)
	DupPolicyKeep    DuplicatePolicy = "keep"    // auto-suffix
)

// DuplicateOptions configures the duplicate command.
type DuplicateOptions struct {
	BaseAlias      string
	NewAlias       string
	IssueNumber    string
	IssueTitle     string // pre-fetched; empty is fine (EnsureIssueDir uses it if available)
	Project        string
	SanitizeParent bool
	RebuildIndex   bool
	DupPolicy      DuplicatePolicy
	// Summary overrides the new session's summary. When nil the base session's
	// summary is inherited; an empty string starts the fork with none.
	Summary *string
	// PromptFunc is called when DupPolicy is DupPolicyPrompt and alias exists.
	// Returns "c", "r", or "k". If nil, defaults to cancel.
	PromptFunc func(alias string) string
}

// DuplicateResult holds the output of a successful duplicate.
type DuplicateResult struct {
	NewAlias     string
	NewSessionID string
	NewJSONLPath string
	NewMetaPath  string
	Stats        CloneStats
	Cancelled    bool
}

// Duplicate performs the full duplicate workflow:
// 1. Load base session meta -> get baseSessionId
// 2. Locate the base JSONL file
// 3. Resolve alias + ensure issue dir + handle conflicts
// 4. Clone JSONL with uuid remapping
// 5. Write new session meta
//
// Note: External CLI calls (gh, git) should be done by the caller and passed
// via DuplicateOptions (e.g. IssueTitle) so Duplicate remains context-free
// for pure logic and testability.
func Duplicate(store *MetadataStore, locator *SessionLogLocator, cfg Config, opts DuplicateOptions) (DuplicateResult, error) {
	var result DuplicateResult

	// 1. Load base session meta
	baseMeta, err := store.ReadSessionMeta(opts.Project, opts.IssueNumber, opts.BaseAlias)
	if err != nil {
		return result, fmt.Errorf("load base session meta: %w", err)
	}
	baseSessionID := baseMeta.SessionID
	if baseSessionID == "" {
		return result, fmt.Errorf("base session %q has no session_id", opts.BaseAlias)
	}
	slog.Debug("base session loaded", "alias", opts.BaseAlias, "sessionId", baseSessionID)

	// 2. Locate base JSONL
	if opts.RebuildIndex {
		slog.Debug("rebuilding index before locate")
		if err := locator.RebuildIndex(); err != nil {
			return result, fmt.Errorf("rebuild index: %w", err)
		}
	}
	baseJSONLPath, err := locator.FindBySessionID(baseSessionID)
	if err != nil {
		return result, fmt.Errorf("locate base JSONL: %w", err)
	}
	slog.Debug("base JSONL located", "path", baseJSONLPath)

	// 3. Resolve new alias
	newAlias := opts.NewAlias
	if newAlias == "" {
		newAlias = opts.BaseAlias + "__dup-" + store.Now().Format("20060102-150405")
	}

	// Ensure issue directory exists
	if err := store.EnsureIssueDir(opts.Project, opts.IssueNumber, opts.IssueTitle); err != nil {
		return result, fmt.Errorf("ensure issue dir: %w", err)
	}

	// Handle duplicate alias
	if store.SessionExists(opts.Project, opts.IssueNumber, newAlias) {
		newAlias, err = resolveDupPolicy(newAlias, opts, store.Now)
		if err != nil {
			return result, err
		}
		if newAlias == "" {
			result.Cancelled = true
			return result, nil
		}
	}
	result.NewAlias = newAlias

	// 4. Generate new session ID
	newSessionID := uuid.New().String()
	result.NewSessionID = newSessionID

	// 5. Clone JSONL
	outDir := filepath.Dir(baseJSONLPath)
	outPath := filepath.Join(outDir, newSessionID+".jsonl")
	result.NewJSONLPath = outPath

	cloneOpts := CloneOptions{
		SanitizeParent: opts.SanitizeParent,
		SessionIDKey:   cfg.SessionIDKey,
		MaxLineSize:    cfg.MaxLineSizeBytes,
	}
	stats, err := CloneJSONL(baseJSONLPath, outPath, newSessionID, cloneOpts)
	if err != nil {
		return result, fmt.Errorf("clone JSONL: %w", err)
	}
	result.Stats = stats
	slog.Debug("JSONL cloned",
		"lines", stats.TotalLines,
		"uuids", stats.UUIDsRemapped,
		"parents", stats.ParentsRemapped,
		"unresolved", stats.UnresolvedParent,
		"parseErrors", stats.ParseErrors,
	)

	// 6. Write new session meta
	now := store.Now().Format(time.RFC3339)
	summary := baseMeta.Summary
	if opts.Summary != nil {
		summary = *opts.Summary
	}
	newMeta := SessionMeta{
		Title:     newAlias,
		Summary:   summary,
		SessionID: newSessionID,
		CreatedAt: now,
		Cwd:       baseMeta.Cwd,
		Git:       baseMeta.Git,
		Parent: &ParentInfo{
			SessionAlias: opts.BaseAlias,
			SessionID:    baseSessionID,
			ForkedAt:     now,
		},
	}
	if err := store.WriteSessionMeta(opts.Project, opts.IssueNumber, newAlias, newMeta); err != nil {
		return result, fmt.Errorf("write new session meta: %w", err)
	}
	result.NewMetaPath = store.SessionMetaPath(opts.Project, opts.IssueNumber, newAlias)

	return result, nil
}

func resolveDupPolicy(alias string, opts DuplicateOptions, nowFn func() time.Time) (string, error) {
	policy := opts.DupPolicy
	if policy == DupPolicyPrompt {
		if opts.PromptFunc != nil {
			choice := opts.PromptFunc(alias)
			switch choice {
			case "r":
				policy = DupPolicyReplace
			case "k":
				policy = DupPolicyKeep
			default:
				policy = DupPolicyCancel
			}
		} else {
			policy = DupPolicyCancel
		}
	}

	switch policy {
	case DupPolicyCancel:
		return "", nil
	case DupPolicyReplace:
		return alias, nil
	case DupPolicyKeep:
		return alias + "__" + nowFn().Format("20060102-150405"), nil
	default:
		return "", fmt.Errorf("unknown duplicate policy: %s", policy)
	}
}
