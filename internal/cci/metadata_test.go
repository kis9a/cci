package cci

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixedNow() time.Time {
	return time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
}

func TestMetadataStore_CreateAndRead(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	project := "myproject"
	issue := "123"
	alias := "review-a"

	// Ensure issue dir
	if err := store.EnsureIssueDir(project, issue, "Test Issue"); err != nil {
		t.Fatal(err)
	}

	// Check .metadata.json
	metaPath := filepath.Join(dir, project, issue, ".metadata.json")
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatalf(".metadata.json not created: %v", err)
	}

	// Write session meta
	meta := SessionMeta{
		Title:     alias,
		SessionID: "sid-abc",
		CreatedAt: fixedNow().Format(time.RFC3339),
		Cwd:       "/tmp",
	}
	if err := store.WriteSessionMeta(project, issue, alias, meta); err != nil {
		t.Fatal(err)
	}

	// Read back
	got, err := store.ReadSessionMeta(project, issue, alias)
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != "sid-abc" {
		t.Errorf("SessionID=%s, want sid-abc", got.SessionID)
	}
	if got.Title != alias {
		t.Errorf("Title=%s, want %s", got.Title, alias)
	}
}

func TestMetadataStore_SessionExists(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	if store.SessionExists("p", "1", "x") {
		t.Error("should not exist")
	}

	os.MkdirAll(filepath.Join(dir, "p", "1"), 0o755)
	writeJSON(filepath.Join(dir, "p", "1", "x.json"), SessionMeta{Title: "x"})

	if !store.SessionExists("p", "1", "x") {
		t.Error("should exist")
	}
}

func TestMetadataStore_RenameSession(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	project := "proj"
	issue := "42"
	os.MkdirAll(filepath.Join(dir, project, issue), 0o755)

	meta := SessionMeta{Title: "old", SessionID: "sid-1", CreatedAt: "2026-03-05T12:00:00Z"}
	store.WriteSessionMeta(project, issue, "old", meta)

	if err := store.RenameSession(project, issue, "old", "new"); err != nil {
		t.Fatal(err)
	}

	// Old should not exist
	if store.SessionExists(project, issue, "old") {
		t.Error("old should not exist after rename")
	}

	// New should exist with updated title
	got, err := store.ReadSessionMeta(project, issue, "new")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "new" {
		t.Errorf("Title=%s, want 'new'", got.Title)
	}
	if got.SessionID != "sid-1" {
		t.Errorf("SessionID=%s, want sid-1", got.SessionID)
	}
}

func TestMetadataStore_ListIssues(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	// Create two issues
	store.EnsureIssueDir("proj", "1", "First Issue")
	// Manually set different created_at for ordering
	writeJSON(filepath.Join(dir, "proj", "1", ".metadata.json"), IssueMetadata{
		IssueNumber: "1", Title: "First Issue", CreatedAt: "2026-03-01T00:00:00Z",
	})

	store.EnsureIssueDir("proj", "2", "Second Issue")
	writeJSON(filepath.Join(dir, "proj", "2", ".metadata.json"), IssueMetadata{
		IssueNumber: "2", Title: "Second Issue", CreatedAt: "2026-03-05T00:00:00Z",
	})

	issues, err := store.ListIssues("proj")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 2 {
		t.Fatalf("issues=%d, want 2", len(issues))
	}
	// Should be sorted descending by created_at
	if issues[0].IssueNumber != "2" {
		t.Errorf("first issue=%s, want 2 (newer)", issues[0].IssueNumber)
	}
}

func TestMetadataStore_ListSessions(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	project := "proj"
	issue := "10"
	os.MkdirAll(filepath.Join(dir, project, issue), 0o755)

	writeJSON(filepath.Join(dir, project, issue, ".metadata.json"), IssueMetadata{
		IssueNumber: "10", Title: "Test",
	})

	store.WriteSessionMeta(project, issue, "alpha", SessionMeta{
		Title: "alpha", SessionID: "s1", CreatedAt: "2026-03-01T00:00:00Z",
	})
	store.WriteSessionMeta(project, issue, "beta", SessionMeta{
		Title: "beta", SessionID: "s2", CreatedAt: "2026-03-05T00:00:00Z",
	})

	sessions, err := store.ListSessions(project, issue)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Fatalf("sessions=%d, want 2", len(sessions))
	}
	if sessions[0].Alias != "beta" {
		t.Errorf("first session=%s, want beta (newer)", sessions[0].Alias)
	}
}

func TestMetadataStore_EnsureIssueDirIdempotent(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	// Call twice - should not error
	if err := store.EnsureIssueDir("p", "1", "Title"); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureIssueDir("p", "1", "Title Changed"); err != nil {
		t.Fatal(err)
	}

	// Original metadata should be preserved (not overwritten)
	meta, _ := readIssueMetadata(filepath.Join(dir, "p", "1", ".metadata.json"))
	if meta.Title != "Title" {
		t.Errorf("Title=%s, want 'Title' (original preserved)", meta.Title)
	}
}

func readIssueMetadata(path string) (IssueMetadata, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return IssueMetadata{}, err
	}
	var meta IssueMetadata
	err = json.Unmarshal(data, &meta)
	return meta, err
}

func TestMetadataStore_ListAll(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	// Issue 1: older issue, but has a newer session
	store.EnsureIssueDir("proj", "100", "Old Issue")
	writeJSON(filepath.Join(dir, "proj", "100", ".metadata.json"), IssueMetadata{
		IssueNumber: "100", Title: "Old Issue", CreatedAt: "2026-03-01T00:00:00Z",
	})
	store.WriteSessionMeta("proj", "100", "recent", SessionMeta{
		Title: "recent", SessionID: "s-recent", CreatedAt: "2026-03-10T00:00:00Z",
	})

	// Issue 2: newer issue, but sessions are older
	store.EnsureIssueDir("proj", "200", "New Issue")
	writeJSON(filepath.Join(dir, "proj", "200", ".metadata.json"), IssueMetadata{
		IssueNumber: "200", Title: "New Issue", CreatedAt: "2026-03-05T00:00:00Z",
	})
	store.WriteSessionMeta("proj", "200", "old-sess", SessionMeta{
		Title: "old-sess", SessionID: "s-old", CreatedAt: "2026-03-02T00:00:00Z",
	})

	items, err := store.ListAll("proj")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("items=%d, want 2", len(items))
	}
	// Issue 100 should be first (has session with 2026-03-10)
	if items[0].IssueNumber != "100" {
		t.Errorf("first issue=%s, want 100 (has most recent session)", items[0].IssueNumber)
	}
	if len(items[0].Sessions) != 1 {
		t.Errorf("issue 100 sessions=%d, want 1", len(items[0].Sessions))
	}
}

func TestMetadataStore_FindSessionByUUID(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	store.EnsureIssueDir("proj", "42", "Test")
	store.WriteSessionMeta("proj", "42", "my-session", SessionMeta{
		Title: "my-session", SessionID: "abc-def-123", CreatedAt: "2026-03-05T00:00:00Z",
	})

	loc, err := store.FindSessionByUUID("proj", "abc-def-123")
	if err != nil {
		t.Fatal(err)
	}
	if loc == nil {
		t.Fatal("expected to find session")
	}
	if loc.Alias != "my-session" {
		t.Errorf("Alias=%s, want my-session", loc.Alias)
	}
	if loc.IssueNumber != "42" {
		t.Errorf("IssueNumber=%s, want 42", loc.IssueNumber)
	}

	// Not found
	loc, err = store.FindSessionByUUID("proj", "nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	if loc != nil {
		t.Error("expected nil for nonexistent UUID")
	}
}

func TestMetadataStore_FindSessionByUUIDAnyProject(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	store.EnsureIssueDir("projA", "10", "Issue A")
	store.WriteSessionMeta("projA", "10", "sess-a", SessionMeta{
		Title: "sess-a", SessionID: "uuid-in-projA", CreatedAt: "2026-03-05T00:00:00Z",
	})

	store.EnsureIssueDir("projB", "20", "Issue B")
	store.WriteSessionMeta("projB", "20", "sess-b", SessionMeta{
		Title: "sess-b", SessionID: "uuid-in-projB", CreatedAt: "2026-03-05T00:00:00Z",
	})

	loc, err := store.FindSessionByUUIDAnyProject("uuid-in-projB")
	if err != nil {
		t.Fatal(err)
	}
	if loc == nil {
		t.Fatal("expected to find session in projB")
	}
	if loc.Project != "projB" {
		t.Errorf("Project=%s, want projB", loc.Project)
	}
	if loc.Alias != "sess-b" {
		t.Errorf("Alias=%s, want sess-b", loc.Alias)
	}
}

func TestIsUUID(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"f45d3a94-7d53-4dce-8409-e54d7c12710d", true},
		{"d41c6c1a-fd2a-4b39-8b0e-a8e8f31270be", true},
		{"f45d3a94", true},  // short prefix (8 hex chars)
		{"3f234227", true},  // short prefix
		{"not-a-uuid", false},
		{"32414", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := isUUID(tt.input); got != tt.want {
			t.Errorf("isUUID(%q)=%v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestFindSessionByUUID_PrefixMatch(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	store.EnsureIssueDir("proj", "42", "Test")
	store.WriteSessionMeta("proj", "42", "my-session", SessionMeta{
		Title: "my-session", SessionID: "3f234227-3a99-44fb-8fdd-2aac060629bf", CreatedAt: "2026-03-05T00:00:00Z",
	})

	// Full UUID match
	loc, err := store.FindSessionByUUID("proj", "3f234227-3a99-44fb-8fdd-2aac060629bf")
	if err != nil {
		t.Fatal(err)
	}
	if loc == nil {
		t.Fatal("expected to find session by full UUID")
	}

	// Short prefix match (8 hex chars)
	loc, err = store.FindSessionByUUID("proj", "3f234227")
	if err != nil {
		t.Fatal(err)
	}
	if loc == nil {
		t.Fatal("expected to find session by short prefix")
	}
	if loc.Alias != "my-session" {
		t.Errorf("Alias=%s, want my-session", loc.Alias)
	}

	// Non-matching prefix
	loc, err = store.FindSessionByUUID("proj", "ffffffff")
	if err != nil {
		t.Fatal(err)
	}
	if loc != nil {
		t.Error("expected nil for non-matching prefix")
	}
}

func TestMetadataStore_RenameSessionPreservesCustomTitle(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	project := "proj"
	issue := "42"
	os.MkdirAll(filepath.Join(dir, project, issue), 0o755)

	store.WriteSessionMeta(project, issue, "old", SessionMeta{
		Title:     "Custom human title",
		Summary:   "investigating the flaky test",
		SessionID: "sid-1",
		CreatedAt: "2026-03-05T12:00:00Z",
	})

	if err := store.RenameSession(project, issue, "old", "new"); err != nil {
		t.Fatal(err)
	}

	got, err := store.ReadSessionMeta(project, issue, "new")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Custom human title" {
		t.Errorf("Title=%q, want the custom title preserved", got.Title)
	}
	if got.Summary != "investigating the flaky test" {
		t.Errorf("Summary=%q, want it preserved across rename", got.Summary)
	}
}

func TestUpdateSessionMeta(t *testing.T) {
	project, issue := "proj", "42"

	newStore := func(t *testing.T) *MetadataStore {
		t.Helper()
		dir := t.TempDir()
		store := &MetadataStore{BaseDir: dir, Now: fixedNow}
		os.MkdirAll(filepath.Join(dir, project, issue), 0o755)
		store.WriteSessionMeta(project, issue, "s1", SessionMeta{
			Title:     "s1",
			Summary:   "first note",
			SessionID: "sid-1",
			CreatedAt: "2026-03-05T12:00:00Z",
		})
		return store
	}

	str := func(s string) *string { return &s }

	tests := []struct {
		name        string
		upd         SessionUpdate
		wantTitle   string
		wantSummary string
	}{
		{"summary only", SessionUpdate{Summary: str("second note")}, "s1", "second note"},
		{"title only", SessionUpdate{Title: str("New Title")}, "New Title", "first note"},
		{"both", SessionUpdate{Title: str("T"), Summary: str("S")}, "T", "S"},
		{"append", SessionUpdate{Summary: str("more"), AppendSummary: true}, "s1", "first note\nmore"},
		{"append empty is a no-op", SessionUpdate{Summary: str(""), AppendSummary: true}, "s1", "first note"},
		{"clear", SessionUpdate{Summary: str("")}, "s1", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newStore(t)
			meta, err := store.UpdateSessionMeta(project, issue, "s1", tt.upd)
			if err != nil {
				t.Fatal(err)
			}
			if meta.Title != tt.wantTitle {
				t.Errorf("Title=%q, want %q", meta.Title, tt.wantTitle)
			}
			if meta.Summary != tt.wantSummary {
				t.Errorf("Summary=%q, want %q", meta.Summary, tt.wantSummary)
			}
			if meta.UpdatedAt == "" {
				t.Error("UpdatedAt should be stamped")
			}
			// Fields not covered by the update must survive.
			if meta.SessionID != "sid-1" || meta.CreatedAt != "2026-03-05T12:00:00Z" {
				t.Errorf("unrelated fields changed: %+v", meta)
			}

			// And the change must be on disk.
			onDisk, err := store.ReadSessionMeta(project, issue, "s1")
			if err != nil {
				t.Fatal(err)
			}
			if onDisk.Summary != tt.wantSummary || onDisk.Title != tt.wantTitle {
				t.Errorf("on-disk meta = %+v, want title %q summary %q", onDisk, tt.wantTitle, tt.wantSummary)
			}
		})
	}
}

func TestUpdateSessionMeta_NotFound(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}
	s := "x"
	if _, err := store.UpdateSessionMeta("proj", "42", "missing", SessionUpdate{Summary: &s}); err == nil {
		t.Error("expected error for missing session")
	}
}

func TestSessionUpdate_IsEmpty(t *testing.T) {
	s := ""
	if !(SessionUpdate{}).IsEmpty() {
		t.Error("zero SessionUpdate should be empty")
	}
	if (SessionUpdate{Summary: &s}).IsEmpty() {
		t.Error("update with an empty-but-set summary should not be empty")
	}
}

func TestMetadataStore_RenameSessionStampsUpdatedAt(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}
	project, issue := "proj", "42"
	os.MkdirAll(filepath.Join(dir, project, issue), 0o755)
	store.WriteSessionMeta(project, issue, "old", SessionMeta{
		Title: "old", SessionID: "sid-1", CreatedAt: "2026-03-05T12:00:00Z",
	})

	if err := store.RenameSession(project, issue, "old", "new"); err != nil {
		t.Fatal(err)
	}
	got, err := store.ReadSessionMeta(project, issue, "new")
	if err != nil {
		t.Fatal(err)
	}
	if got.UpdatedAt == "" {
		t.Error("rename should stamp updated_at like any other metadata change")
	}
}
