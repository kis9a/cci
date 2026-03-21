package cci

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDuplicate_FullWorkflow(t *testing.T) {
	baseDir := t.TempDir()
	sessionDir := t.TempDir()

	store := &MetadataStore{BaseDir: baseDir, Now: fixedNow}
	project := "proj"
	issue := "99"

	// Setup: create base session
	os.MkdirAll(filepath.Join(baseDir, project, issue), 0o755)
	baseSID := "base-session-id-123"
	store.WriteSessionMeta(project, issue, "base", SessionMeta{
		Title:     "base",
		SessionID: baseSID,
		CreatedAt: "2026-03-05T10:00:00Z",
		Cwd:       "/tmp",
	})

	// Setup: create base JSONL in session dir
	writeTestJSONL(t, sessionDir, "base-session-id-123.jsonl", []map[string]any{
		{"sessionId": baseSID, "uuid": "u1", "type": "human", "message": "hello"},
		{"sessionId": baseSID, "uuid": "u2", "parentUuid": "u1", "type": "assistant", "message": "hi"},
		{"sessionId": baseSID, "uuid": "u3", "parentUuid": "u2", "type": "human", "message": "bye"},
	})

	locator := &SessionLogLocator{
		Roots:         []string{sessionDir},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
	}

	cfg := Config{SessionIDKey: "sessionId", MaxLineSizeBytes: 1024 * 1024}

	result, err := Duplicate(store, locator, cfg, DuplicateOptions{
		BaseAlias:   "base",
		NewAlias:    "reviewC",
		IssueNumber: issue,
		Project:     project,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Check result
	if result.NewSessionID == "" {
		t.Error("NewSessionID is empty")
	}
	if result.NewSessionID == baseSID {
		t.Error("NewSessionID should differ from base")
	}

	// Check new JSONL exists
	if _, err := os.Stat(result.NewJSONLPath); err != nil {
		t.Fatalf("new JSONL not found: %v", err)
	}

	// Check stats
	if result.Stats.TotalLines != 3 {
		t.Errorf("TotalLines=%d, want 3", result.Stats.TotalLines)
	}
	if result.Stats.UUIDsRemapped != 3 {
		t.Errorf("UUIDsRemapped=%d, want 3", result.Stats.UUIDsRemapped)
	}

	// Check new session meta
	newMeta, err := store.ReadSessionMeta(project, issue, "reviewC")
	if err != nil {
		t.Fatal(err)
	}
	if newMeta.SessionID != result.NewSessionID {
		t.Errorf("meta SessionID=%s, want %s", newMeta.SessionID, result.NewSessionID)
	}
	if newMeta.Parent == nil {
		t.Fatal("Parent info is nil")
	}
	if newMeta.Parent.SessionAlias != "base" {
		t.Errorf("Parent.SessionAlias=%s, want base", newMeta.Parent.SessionAlias)
	}
	if newMeta.Parent.SessionID != baseSID {
		t.Errorf("Parent.SessionID=%s, want %s", newMeta.Parent.SessionID, baseSID)
	}

	// Verify JSONL content integrity
	lines := readTestJSONL(t, result.NewJSONLPath)
	for i, l := range lines {
		sid, _ := l["sessionId"].(string)
		if sid != result.NewSessionID {
			t.Errorf("line %d sessionId=%s, want %s", i, sid, result.NewSessionID)
		}
	}
	// Chain integrity
	uuid0, _ := lines[0]["uuid"].(string)
	uuid1, _ := lines[1]["uuid"].(string)
	p1, _ := lines[1]["parentUuid"].(string)
	p2, _ := lines[2]["parentUuid"].(string)
	if p1 != uuid0 {
		t.Errorf("line 1 parentUuid=%s, want %s", p1, uuid0)
	}
	if p2 != uuid1 {
		t.Errorf("line 2 parentUuid=%s, want %s", p2, uuid1)
	}
}

func TestDuplicate_AutoAlias(t *testing.T) {
	baseDir := t.TempDir()
	sessionDir := t.TempDir()

	now := time.Date(2026, 3, 5, 14, 30, 45, 0, time.UTC)
	store := &MetadataStore{BaseDir: baseDir, Now: func() time.Time { return now }}
	project := "proj"
	issue := "10"

	os.MkdirAll(filepath.Join(baseDir, project, issue), 0o755)
	baseSID := "auto-base-sid"
	store.WriteSessionMeta(project, issue, "work", SessionMeta{
		Title: "work", SessionID: baseSID, CreatedAt: "2026-03-05T10:00:00Z",
	})
	writeTestJSONL(t, sessionDir, "auto-base-sid.jsonl", []map[string]any{
		{"sessionId": baseSID, "uuid": "x"},
	})

	locator := &SessionLogLocator{
		Roots:         []string{sessionDir},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
	}
	cfg := Config{SessionIDKey: "sessionId", MaxLineSizeBytes: 1024 * 1024}

	result, err := Duplicate(store, locator, cfg, DuplicateOptions{
		BaseAlias:   "work",
		NewAlias:    "", // auto-generate
		IssueNumber: issue,
		Project:     project,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Auto alias should be: work__dup-20260305-143045
	expectedAlias := "work__dup-20260305-143045"
	newMeta, err := store.ReadSessionMeta(project, issue, expectedAlias)
	if err != nil {
		t.Fatalf("auto-generated alias %q not found: %v", expectedAlias, err)
	}
	if newMeta.SessionID != result.NewSessionID {
		t.Errorf("SessionID mismatch")
	}
}

func TestDuplicate_BaseNotFound(t *testing.T) {
	baseDir := t.TempDir()
	store := &MetadataStore{BaseDir: baseDir, Now: fixedNow}
	locator := &SessionLogLocator{Roots: []string{t.TempDir()}}
	cfg := Config{}

	_, err := Duplicate(store, locator, cfg, DuplicateOptions{
		BaseAlias:   "nonexistent",
		IssueNumber: "1",
		Project:     "p",
	})
	if err == nil {
		t.Error("expected error for nonexistent base")
	}
}

func TestDuplicate_ConflictCancel(t *testing.T) {
	baseDir := t.TempDir()
	sessionDir := t.TempDir()
	store := &MetadataStore{BaseDir: baseDir, Now: fixedNow}
	project := "proj"
	issue := "50"

	os.MkdirAll(filepath.Join(baseDir, project, issue), 0o755)
	baseSID := "conflict-sid"
	store.WriteSessionMeta(project, issue, "base", SessionMeta{
		Title: "base", SessionID: baseSID, CreatedAt: "2026-03-05T10:00:00Z",
	})
	// Pre-create the target alias to trigger conflict
	store.WriteSessionMeta(project, issue, "target", SessionMeta{
		Title: "target", SessionID: "old", CreatedAt: "2026-03-05T10:00:00Z",
	})
	writeTestJSONL(t, sessionDir, "conflict-sid.jsonl", []map[string]any{
		{"sessionId": baseSID, "uuid": "u1"},
	})

	locator := &SessionLogLocator{
		Roots: []string{sessionDir}, ScanHeadLines: 10,
		MaxLineSize: 1024 * 1024, SessionIDKey: "sessionId",
	}
	cfg := Config{SessionIDKey: "sessionId", MaxLineSizeBytes: 1024 * 1024}

	result, err := Duplicate(store, locator, cfg, DuplicateOptions{
		BaseAlias: "base", NewAlias: "target", IssueNumber: issue,
		Project: project, DupPolicy: DupPolicyCancel,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Cancelled {
		t.Error("expected Cancelled=true")
	}
}

func TestDuplicate_ConflictKeep(t *testing.T) {
	baseDir := t.TempDir()
	sessionDir := t.TempDir()
	store := &MetadataStore{BaseDir: baseDir, Now: fixedNow}
	project := "proj"
	issue := "51"

	os.MkdirAll(filepath.Join(baseDir, project, issue), 0o755)
	baseSID := "keep-sid"
	store.WriteSessionMeta(project, issue, "base", SessionMeta{
		Title: "base", SessionID: baseSID, CreatedAt: "2026-03-05T10:00:00Z",
	})
	store.WriteSessionMeta(project, issue, "dup", SessionMeta{
		Title: "dup", SessionID: "old", CreatedAt: "2026-03-05T10:00:00Z",
	})
	writeTestJSONL(t, sessionDir, "keep-sid.jsonl", []map[string]any{
		{"sessionId": baseSID, "uuid": "u1"},
	})

	locator := &SessionLogLocator{
		Roots: []string{sessionDir}, ScanHeadLines: 10,
		MaxLineSize: 1024 * 1024, SessionIDKey: "sessionId",
	}
	cfg := Config{SessionIDKey: "sessionId", MaxLineSizeBytes: 1024 * 1024}

	result, err := Duplicate(store, locator, cfg, DuplicateOptions{
		BaseAlias: "base", NewAlias: "dup", IssueNumber: issue,
		Project: project, DupPolicy: DupPolicyKeep,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Cancelled {
		t.Error("should not be cancelled")
	}
	// NewAlias should have a suffix
	if result.NewAlias == "dup" {
		t.Error("expected suffixed alias, got original 'dup'")
	}
	if !strings.HasPrefix(result.NewAlias, "dup__") {
		t.Errorf("NewAlias=%s, expected prefix 'dup__'", result.NewAlias)
	}
}

func TestDuplicate_EnsuresIssueDir(t *testing.T) {
	baseDir := t.TempDir()
	sessionDir := t.TempDir()
	store := &MetadataStore{BaseDir: baseDir, Now: fixedNow}
	project := "proj"
	issue := "999"

	// Only create the base session dir, NOT the issue dir for the target
	os.MkdirAll(filepath.Join(baseDir, project, issue), 0o755)
	baseSID := "ensure-sid"
	store.WriteSessionMeta(project, issue, "base", SessionMeta{
		Title: "base", SessionID: baseSID, CreatedAt: "2026-03-05T10:00:00Z",
	})
	writeTestJSONL(t, sessionDir, "ensure-sid.jsonl", []map[string]any{
		{"sessionId": baseSID, "uuid": "u1"},
	})

	locator := &SessionLogLocator{
		Roots: []string{sessionDir}, ScanHeadLines: 10,
		MaxLineSize: 1024 * 1024, SessionIDKey: "sessionId",
	}
	cfg := Config{SessionIDKey: "sessionId", MaxLineSizeBytes: 1024 * 1024}

	_, err := Duplicate(store, locator, cfg, DuplicateOptions{
		BaseAlias: "base", NewAlias: "new-session", IssueNumber: issue, Project: project,
	})
	if err != nil {
		t.Fatal(err)
	}

	// .metadata.json should exist
	metaPath := filepath.Join(baseDir, project, issue, ".metadata.json")
	if _, err := os.Stat(metaPath); err != nil {
		t.Errorf(".metadata.json not found after duplicate: %v", err)
	}
}
