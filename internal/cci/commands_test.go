package cci

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testApp creates an App with temp dirs and captured output for testing commands.
func testApp(t *testing.T) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	baseDir := t.TempDir()
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	app := &App{
		Stdout:  stdout,
		Stderr:  stderr,
		Now:     fixedNow,
		BaseDir: baseDir,
		Config:  Config{ProjectPathPolicy: PolicyNone},
	}
	return app, stdout, stderr
}

// --- ListAll (unified list) tests ---

func TestRunList_UnifiedOutput(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	// Create two issues with sessions
	store.EnsureIssueDir("", "32414", "Issue A Title")
	writeJSON(filepath.Join(app.BaseDir, "32414", ".metadata.json"), IssueMetadata{
		IssueNumber: "32414", Title: "Issue A Title", CreatedAt: "2026-03-05T00:00:00Z",
	})
	store.WriteSessionMeta("", "32414", "テスト", SessionMeta{
		Title: "テスト", SessionID: "f45d3a94-7d53-4dce-8409-e54d7c12710d", CreatedAt: "2026-03-06T01:18:46+09:00",
	})
	store.WriteSessionMeta("", "32414", "テスト__20260306-095504", SessionMeta{
		Title: "テスト__20260306-095504", SessionID: "d41c6c1a-fd2a-4b39-8b0e-a8e8f31270be", CreatedAt: "2026-03-06T09:55:05+09:00",
	})

	store.EnsureIssueDir("", "32413", "Issue B Title")
	writeJSON(filepath.Join(app.BaseDir, "32413", ".metadata.json"), IssueMetadata{
		IssueNumber: "32413", Title: "Issue B Title", CreatedAt: "2026-03-04T00:00:00Z",
	})
	store.WriteSessionMeta("", "32413", "alpha", SessionMeta{
		Title: "alpha", SessionID: "aaaa-bbbb", CreatedAt: "2026-03-04T01:00:00+09:00",
	})

	code := app.runList(context.Background(), nil)
	if code != 0 {
		t.Fatalf("runList returned %d", code)
	}

	out := stdout.String()

	// Issue numbers without '#'
	if strings.Contains(out, "#32414") {
		t.Error("issue number should not have '#' prefix")
	}
	// Issue 32414 should appear first (has newer session)
	idx32414 := strings.Index(out, "32414")
	idx32413 := strings.Index(out, "32413")
	if idx32414 < 0 || idx32413 < 0 {
		t.Fatalf("both issues should appear in output:\n%s", out)
	}
	if idx32414 > idx32413 {
		t.Errorf("32414 should appear before 32413 (has newer session)")
	}

	// Sessions should be indented under their issue
	if !strings.Contains(out, "  テスト") {
		t.Error("sessions should be indented with 2 spaces")
	}
	// Short session IDs (first 8 chars) should appear before alias
	if !strings.Contains(out, "f45d3a94") {
		t.Error("short session ID should appear in output")
	}
	// Full UUID should NOT appear
	if strings.Contains(out, "f45d3a94-7d53-4dce-8409-e54d7c12710d") {
		t.Error("full UUID should not appear, only short form")
	}
	// No dates in output
	if strings.Contains(out, "2026-03-06T") {
		t.Error("dates should not appear in list output")
	}
}

func TestRunList_Empty(t *testing.T) {
	app, stdout, _ := testApp(t)

	code := app.runList(context.Background(), nil)
	if code != 0 {
		t.Fatalf("runList returned %d", code)
	}
	if !strings.Contains(stdout.String(), "no issues found") {
		t.Error("expected 'no issues found' message")
	}
}

func TestRunList_IssueWithNoSessions(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "100", "Empty Issue")

	code := app.runList(context.Background(), nil)
	if code != 0 {
		t.Fatalf("runList returned %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "100") {
		t.Error("issue 100 should appear even without sessions")
	}
	if !strings.Contains(out, "Empty Issue") {
		t.Error("issue title should appear")
	}
}

func TestRunList_LimitTo30(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	// Create 35 issues
	for i := 1; i <= 35; i++ {
		num := fmt.Sprintf("%d", i)
		store.EnsureIssueDir("", num, fmt.Sprintf("Issue %d", i))
		writeJSON(filepath.Join(app.BaseDir, num, ".metadata.json"), IssueMetadata{
			IssueNumber: num, Title: fmt.Sprintf("Issue %d", i),
			CreatedAt: fmt.Sprintf("2026-03-%02dT00:00:00Z", (i%28)+1),
		})
	}

	code := app.runList(context.Background(), nil)
	if code != 0 {
		t.Fatalf("runList returned %d", code)
	}

	out := stdout.String()
	// Count issue lines (lines that don't start with spaces)
	issueCount := 0
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line != "" && !strings.HasPrefix(line, "  ") {
			issueCount++
		}
	}
	if issueCount > 30 {
		t.Errorf("should show at most 30 issues, got %d", issueCount)
	}
}

func TestRunList_UUIDFirstThenAlias(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "1", "Test")
	writeJSON(filepath.Join(app.BaseDir, "1", ".metadata.json"), IssueMetadata{
		IssueNumber: "1", Title: "Test", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("", "1", "my-session", SessionMeta{
		Title: "my-session", SessionID: "aaaabbbb-cccc-dddd-eeee-ffffffffffff", CreatedAt: "2026-01-02T00:00:00Z",
	})

	code := app.runList(context.Background(), nil)
	if code != 0 {
		t.Fatalf("runList returned %d", code)
	}

	out := stdout.String()
	var sessionLines []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(line, "  ") {
			sessionLines = append(sessionLines, line)
		}
	}
	if len(sessionLines) < 1 {
		t.Fatalf("expected session lines, got:\n%s", out)
	}

	line := sessionLines[0]
	// Short UUID (8 chars) should come before alias
	idxUUID := strings.Index(line, "aaaabbbb")
	idxAlias := strings.Index(line, "my-session")
	if idxUUID < 0 || idxAlias < 0 {
		t.Fatalf("expected UUID and alias in line: %q", line)
	}
	if idxUUID > idxAlias {
		t.Errorf("UUID should appear before alias: %q", line)
	}
	// UUID should be truncated to 8 chars (no dash after)
	if strings.Contains(line, "aaaabbbb-") {
		t.Errorf("UUID should be truncated to 8 chars, got full form in: %q", line)
	}
}

// --- ListAll sorting tests ---

func TestListAll_SortByLatestSession(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	// Issue with old created_at but newest session
	store.EnsureIssueDir("", "1", "Old Issue")
	writeJSON(filepath.Join(dir, "1", ".metadata.json"), IssueMetadata{
		IssueNumber: "1", Title: "Old Issue", CreatedAt: "2020-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("", "1", "new-sess", SessionMeta{
		Title: "new-sess", SessionID: "s1", CreatedAt: "2030-01-01T00:00:00Z",
	})

	// Issue with new created_at but no sessions
	store.EnsureIssueDir("", "2", "New Issue No Sessions")
	writeJSON(filepath.Join(dir, "2", ".metadata.json"), IssueMetadata{
		IssueNumber: "2", Title: "New Issue No Sessions", CreatedAt: "2029-01-01T00:00:00Z",
	})

	// Issue with medium created_at and medium session
	store.EnsureIssueDir("", "3", "Medium Issue")
	writeJSON(filepath.Join(dir, "3", ".metadata.json"), IssueMetadata{
		IssueNumber: "3", Title: "Medium Issue", CreatedAt: "2025-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("", "3", "med-sess", SessionMeta{
		Title: "med-sess", SessionID: "s3", CreatedAt: "2029-06-01T00:00:00Z",
	})

	items, err := store.ListAll("")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("items=%d, want 3", len(items))
	}
	// Order: issue 1 (2030), issue 3 (2029-06), issue 2 (2029)
	if items[0].IssueNumber != "1" {
		t.Errorf("first=%s, want 1", items[0].IssueNumber)
	}
	if items[1].IssueNumber != "3" {
		t.Errorf("second=%s, want 3", items[1].IssueNumber)
	}
	if items[2].IssueNumber != "2" {
		t.Errorf("third=%s, want 2", items[2].IssueNumber)
	}
}

func TestListAll_SessionsSortedDescending(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	store.EnsureIssueDir("", "10", "Test")
	store.WriteSessionMeta("", "10", "oldest", SessionMeta{
		Title: "oldest", SessionID: "s1", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("", "10", "middle", SessionMeta{
		Title: "middle", SessionID: "s2", CreatedAt: "2026-06-01T00:00:00Z",
	})
	store.WriteSessionMeta("", "10", "newest", SessionMeta{
		Title: "newest", SessionID: "s3", CreatedAt: "2026-12-01T00:00:00Z",
	})

	items, err := store.ListAll("")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items=%d, want 1", len(items))
	}
	sessions := items[0].Sessions
	if len(sessions) != 3 {
		t.Fatalf("sessions=%d, want 3", len(sessions))
	}
	if sessions[0].Alias != "newest" {
		t.Errorf("first session=%s, want newest", sessions[0].Alias)
	}
	if sessions[2].Alias != "oldest" {
		t.Errorf("last session=%s, want oldest", sessions[2].Alias)
	}
}

// --- UUID resolution tests ---

func TestFindSessionByUUID_MultipleIssues(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	// Sessions across multiple issues
	store.EnsureIssueDir("proj", "10", "A")
	store.WriteSessionMeta("proj", "10", "s1", SessionMeta{
		Title: "s1", SessionID: "uuid-10-s1", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.EnsureIssueDir("proj", "20", "B")
	store.WriteSessionMeta("proj", "20", "s2", SessionMeta{
		Title: "s2", SessionID: "uuid-20-s2", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("proj", "20", "s3", SessionMeta{
		Title: "s3", SessionID: "uuid-20-s3", CreatedAt: "2026-01-01T00:00:00Z",
	})

	// Find in issue 10
	loc, err := store.FindSessionByUUID("proj", "uuid-10-s1")
	if err != nil {
		t.Fatal(err)
	}
	if loc == nil || loc.IssueNumber != "10" || loc.Alias != "s1" {
		t.Errorf("unexpected loc: %+v", loc)
	}

	// Find in issue 20
	loc, err = store.FindSessionByUUID("proj", "uuid-20-s3")
	if err != nil {
		t.Fatal(err)
	}
	if loc == nil || loc.IssueNumber != "20" || loc.Alias != "s3" {
		t.Errorf("unexpected loc: %+v", loc)
	}
}

func TestFindSessionByUUID_EmptyProject(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	// Flat layout (no project)
	store.EnsureIssueDir("", "5", "Flat")
	store.WriteSessionMeta("", "5", "flat-sess", SessionMeta{
		Title: "flat-sess", SessionID: "flat-uuid", CreatedAt: "2026-01-01T00:00:00Z",
	})

	loc, err := store.FindSessionByUUID("", "flat-uuid")
	if err != nil {
		t.Fatal(err)
	}
	if loc == nil || loc.Alias != "flat-sess" {
		t.Errorf("expected flat-sess, got %+v", loc)
	}
}

func TestFindSessionByUUIDAnyProject_NotFound(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	store.EnsureIssueDir("projX", "1", "X")
	store.WriteSessionMeta("projX", "1", "s", SessionMeta{
		Title: "s", SessionID: "known-uuid", CreatedAt: "2026-01-01T00:00:00Z",
	})

	loc, err := store.FindSessionByUUIDAnyProject("nonexistent-uuid")
	if err != nil {
		t.Fatal(err)
	}
	if loc != nil {
		t.Error("expected nil for nonexistent UUID")
	}
}

// --- UUID-based command tests (show, mv) ---

func TestRunShow_ByUUID(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "42", "Test Issue")
	store.WriteSessionMeta("", "42", "my-session", SessionMeta{
		Title:     "my-session",
		SessionID: "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
		CreatedAt: "2026-03-06T12:00:00Z",
		Cwd:       "/tmp/test",
	})

	code := app.runShow(context.Background(), []string{"a1b2c3d4-e5f6-7890-abcd-ef1234567890"})
	if code != 0 {
		t.Fatalf("runShow returned %d", code)
	}

	out := stdout.String()
	if !strings.Contains(out, "my-session") {
		t.Error("output should contain session title")
	}
	if !strings.Contains(out, "a1b2c3d4-e5f6-7890-abcd-ef1234567890") {
		t.Error("output should contain session ID")
	}
}

func TestRunShow_ByUUID_NotFound(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runShow(context.Background(), []string{"a1b2c3d4-e5f6-7890-abcd-ef1234567890"})
	if code != 1 {
		t.Fatalf("runShow should return 1 for not found, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session not found") {
		t.Errorf("stderr should contain 'session not found', got: %s", stderr.String())
	}
}

func TestRunShow_ByAlias_RequiresIssue(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runShow(context.Background(), []string{"my-alias"})
	if code != 1 {
		t.Fatalf("runShow should return 1 without --issue, got %d", code)
	}
	if !strings.Contains(stderr.String(), "--issue is required") {
		t.Errorf("expected --issue required error, got: %s", stderr.String())
	}
}

func TestRunMv_ByUUID(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "50", "MV Test")
	store.WriteSessionMeta("", "50", "old-name", SessionMeta{
		Title:     "old-name",
		SessionID: "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
		CreatedAt: "2026-03-06T12:00:00Z",
	})

	code := app.runMv(context.Background(), []string{"a1b2c3d4-e5f6-7890-abcd-ef1234567890", "new-name"})
	if code != 0 {
		t.Fatalf("runMv returned %d", code)
	}

	out := stdout.String()
	if !strings.Contains(out, "renamed: old-name -> new-name") {
		t.Errorf("unexpected output: %s", out)
	}

	// Verify old name gone, new name exists
	if store.SessionExists("", "50", "old-name") {
		t.Error("old session should not exist")
	}
	meta, err := store.ReadSessionMeta("", "50", "new-name")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Title != "new-name" {
		t.Errorf("Title=%s, want new-name", meta.Title)
	}
}

func TestRunMv_ByUUID_NotFound(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runMv(context.Background(), []string{"a1b2c3d4-e5f6-7890-abcd-ef1234567890", "new"})
	if code != 1 {
		t.Fatalf("runMv should return 1 for not found, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session not found") {
		t.Errorf("stderr should contain 'session not found', got: %s", stderr.String())
	}
}

func TestRunMv_ByAlias_RequiresIssue(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runMv(context.Background(), []string{"old", "new"})
	if code != 1 {
		t.Fatalf("runMv should return 1 without --issue, got %d", code)
	}
	if !strings.Contains(stderr.String(), "--issue is required") {
		t.Errorf("expected --issue required error, got: %s", stderr.String())
	}
}

// --- rm tests ---

func TestRunRm_ByUUID(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "60", "Rm Test")
	store.WriteSessionMeta("", "60", "to-delete", SessionMeta{
		Title:     "to-delete",
		SessionID: "a1b2c3d4-e5f6-7890-abcd-ef1234567890",
		CreatedAt: "2026-03-06T12:00:00Z",
	})

	code := app.runRm(context.Background(), []string{"a1b2c3d4-e5f6-7890-abcd-ef1234567890"})
	if code != 0 {
		t.Fatalf("runRm returned %d", code)
	}
	if !strings.Contains(stdout.String(), "removed: to-delete") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
	if store.SessionExists("", "60", "to-delete") {
		t.Error("session should be deleted")
	}
}

func TestRunRm_ByShortUUID(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "61", "Rm Short")
	store.WriteSessionMeta("", "61", "short-del", SessionMeta{
		Title:     "short-del",
		SessionID: "abcdef01-2345-6789-abcd-ef0123456789",
		CreatedAt: "2026-03-06T12:00:00Z",
	})

	code := app.runRm(context.Background(), []string{"abcdef01"})
	if code != 0 {
		t.Fatalf("runRm returned %d", code)
	}
	if !strings.Contains(stdout.String(), "removed: short-del") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
}

func TestRunRm_ByAlias(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "62", "Rm Alias")
	store.WriteSessionMeta("", "62", "my-session", SessionMeta{
		Title: "my-session", SessionID: "sid-1", CreatedAt: "2026-03-06T12:00:00Z",
	})

	code := app.runRm(context.Background(), []string{"--issue", "62", "my-session"})
	if code != 0 {
		t.Fatalf("runRm returned %d", code)
	}
	if !strings.Contains(stdout.String(), "removed: my-session") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
	if store.SessionExists("", "62", "my-session") {
		t.Error("session should be deleted")
	}
}

func TestRunRm_NotFound(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runRm(context.Background(), []string{"a1b2c3d4-e5f6-7890-abcd-ef1234567890"})
	if code != 1 {
		t.Fatalf("should return 1 for not found, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session not found") {
		t.Errorf("expected error, got: %s", stderr.String())
	}
}

func TestRunRm_RequiresIssueForAlias(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runRm(context.Background(), []string{"some-alias"})
	if code != 1 {
		t.Fatalf("should return 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "--issue is required") {
		t.Errorf("expected --issue required, got: %s", stderr.String())
	}
}

func TestRunRm_MultipleUUIDs(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "70", "Multi Rm")
	store.WriteSessionMeta("", "70", "sess-a", SessionMeta{
		Title: "sess-a", SessionID: "11111111-1111-1111-1111-111111111111", CreatedAt: "2026-03-06T12:00:00Z",
	})
	store.WriteSessionMeta("", "70", "sess-b", SessionMeta{
		Title: "sess-b", SessionID: "22222222-2222-2222-2222-222222222222", CreatedAt: "2026-03-06T12:01:00Z",
	})

	code := app.runRm(context.Background(), []string{"11111111", "22222222"})
	if code != 0 {
		t.Fatalf("runRm returned %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "removed: sess-a") {
		t.Errorf("expected sess-a removed, got: %s", out)
	}
	if !strings.Contains(out, "removed: sess-b") {
		t.Errorf("expected sess-b removed, got: %s", out)
	}
	if store.SessionExists("", "70", "sess-a") || store.SessionExists("", "70", "sess-b") {
		t.Error("both sessions should be deleted")
	}
}

func TestRunRm_MultipleUUIDs_PartialFailure(t *testing.T) {
	app, stdout, stderr := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "71", "Partial Rm")
	store.WriteSessionMeta("", "71", "exists", SessionMeta{
		Title: "exists", SessionID: "33333333-3333-3333-3333-333333333333", CreatedAt: "2026-03-06T12:00:00Z",
	})

	code := app.runRm(context.Background(), []string{"33333333", "44444444-4444-4444-4444-444444444444"})
	if code != 1 {
		t.Fatalf("should return 1 on partial failure, got %d", code)
	}
	if !strings.Contains(stdout.String(), "removed: exists") {
		t.Errorf("should remove existing session, got: %s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "44444444") {
		t.Errorf("should report error for missing session, got: %s", stderr.String())
	}
}

func TestRunRm_ByIssue(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "72", "Issue Rm")
	store.WriteSessionMeta("", "72", "s1", SessionMeta{
		Title: "s1", SessionID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", CreatedAt: "2026-03-06T12:00:00Z",
	})
	store.WriteSessionMeta("", "72", "s2", SessionMeta{
		Title: "s2", SessionID: "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", CreatedAt: "2026-03-06T12:01:00Z",
	})

	code := app.runRm(context.Background(), []string{"--issue", "72"})
	if code != 0 {
		t.Fatalf("runRm returned %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "removed: 72/s1") {
		t.Errorf("expected s1 removed, got: %s", out)
	}
	if !strings.Contains(out, "removed: 72/s2") {
		t.Errorf("expected s2 removed, got: %s", out)
	}
	if !strings.Contains(out, "removed issue: 72") {
		t.Errorf("expected issue dir removed, got: %s", out)
	}
	if store.SessionExists("", "72", "s1") || store.SessionExists("", "72", "s2") {
		t.Error("all sessions should be deleted")
	}
	// Issue directory itself should be gone
	issueDir := store.IssueDir("", "72")
	if _, err := os.Stat(issueDir); !os.IsNotExist(err) {
		t.Error("issue directory should be deleted")
	}
}

func TestRunRm_ByIssue_NoSessions(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runRm(context.Background(), []string{"--issue", "999"})
	if code != 1 {
		t.Fatalf("should return 1 for empty issue, got %d", code)
	}
	if !strings.Contains(stderr.String(), "no sessions found") {
		t.Errorf("expected no sessions message, got: %s", stderr.String())
	}
}

// --- resume tests ---

func TestRunResume_ByShortUUID(t *testing.T) {
	app, stdout, _ := testApp(t)

	origExec := ExecCommandContext
	defer func() { ExecCommandContext = origExec }()

	var capturedArgs []string
	ExecCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		capturedArgs = append([]string{name}, args...)
		return exec.CommandContext(ctx, "true")
	}

	store := app.store()
	store.EnsureIssueDir("", "70", "Resume Test")
	store.WriteSessionMeta("", "70", "my-sess", SessionMeta{
		Title: "my-sess", SessionID: "abcdef01-2345-6789-abcd-ef0123456789", CreatedAt: "2026-03-06T12:00:00Z",
	})

	code := app.runResume(context.Background(), []string{"abcdef01"})
	if code != 0 {
		t.Fatalf("runResume returned %d", code)
	}
	if !strings.Contains(stdout.String(), "resuming: my-sess") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
	if len(capturedArgs) < 3 || capturedArgs[0] != "claude" || capturedArgs[1] != "--resume" {
		t.Fatalf("expected claude --resume call, got: %v", capturedArgs)
	}
	if capturedArgs[2] != "abcdef01-2345-6789-abcd-ef0123456789" {
		t.Errorf("expected full UUID, got: %s", capturedArgs[2])
	}
}

func TestRunResume_NotFound(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runResume(context.Background(), []string{"deadbeef"})
	if code != 1 {
		t.Fatalf("expected 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session not found") {
		t.Errorf("expected not found error, got: %s", stderr.String())
	}
}

// --- log tests ---

func TestRunLog_ShowsPath(t *testing.T) {
	app, stdout, _ := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024

	store := app.store()
	sid := "a1b2c3d4-e5f6-7890-abcd-ef1234567890"
	store.EnsureIssueDir("", "80", "Log Test")
	store.WriteSessionMeta("", "80", "log-sess", SessionMeta{
		Title: "log-sess", SessionID: sid, CreatedAt: "2026-03-06T12:00:00Z",
	})
	writeTestJSONL(t, sessionDir, sid+".jsonl", []map[string]any{
		{"sessionId": sid, "uuid": "u1"},
	})

	code := app.runLog(context.Background(), []string{"a1b2c3d4"})
	if code != 0 {
		t.Fatalf("runLog returned %d", code)
	}
	out := strings.TrimSpace(stdout.String())
	if !strings.HasSuffix(out, sid+".jsonl") {
		t.Errorf("expected JSONL path, got: %s", out)
	}
}

func TestRunLog_NotFound(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runLog(context.Background(), []string{"deadbeef"})
	if code != 1 {
		t.Fatalf("expected 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session not found") {
		t.Errorf("expected not found error, got: %s", stderr.String())
	}
}

// --- config tests ---

func TestRunConfig(t *testing.T) {
	app, stdout, _ := testApp(t)
	app.Config.SessionLogRoots = []string{"/tmp/roots"}
	app.Config.SessionIDKey = "sessionId"
	app.Config.ScanHeadLines = 50
	app.Config.MaxLineSizeBytes = 10485760

	code := app.runConfig(context.Background(), nil)
	if code != 0 {
		t.Fatalf("runConfig returned %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, app.BaseDir) {
		t.Error("should contain CCI_BASE")
	}
	if !strings.Contains(out, "/tmp/roots") {
		t.Error("should contain SessionLogRoots")
	}
	if !strings.Contains(out, "sessionId") {
		t.Error("should contain SessionIDKey")
	}
}

// --- Duplicate UUID mode tests ---

func TestRunDuplicate_ByUUID(t *testing.T) {
	app, stdout, _ := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024

	store := app.store()
	baseSID := "a1b2c3d4-e5f6-7890-abcd-ef1234567890"

	store.EnsureIssueDir("", "77", "Dup Test")
	store.WriteSessionMeta("", "77", "base-session", SessionMeta{
		Title:     "base-session",
		SessionID: baseSID,
		CreatedAt: "2026-03-06T12:00:00Z",
		Cwd:       "/tmp",
	})

	writeTestJSONL(t, sessionDir, baseSID+".jsonl", []map[string]any{
		{"sessionId": baseSID, "uuid": "u1", "message": "hello"},
		{"sessionId": baseSID, "uuid": "u2", "parentUuid": "u1", "message": "hi"},
	})

	code := app.runDuplicate(context.Background(), []string{baseSID, "new-dup"})
	if code != 0 {
		t.Fatalf("runDuplicate returned %d", code)
	}

	out := stdout.String()
	if !strings.Contains(out, "duplicated: base-session -> new-dup") {
		t.Errorf("unexpected output: %s", out)
	}
	if !strings.Contains(out, "session_id:") {
		t.Error("output should contain new session_id")
	}
}

func TestRunDuplicate_ByUUID_NotFound(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runDuplicate(context.Background(), []string{"a1b2c3d4-e5f6-7890-abcd-ef1234567890"})
	if code != 1 {
		t.Fatalf("should return 1 for not found, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session not found") {
		t.Errorf("stderr should contain 'session not found', got: %s", stderr.String())
	}
}

func TestRunDuplicate_ByAlias_RequiresIssue(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runDuplicate(context.Background(), []string{"some-alias"})
	if code != 1 {
		t.Fatalf("should return 1 without --issue, got %d", code)
	}
	if !strings.Contains(stderr.String(), "--issue is required") {
		t.Errorf("expected --issue required error, got: %s", stderr.String())
	}
}

// --- isUUID edge cases ---

func TestIsUUID_EdgeCases(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"f45d3a94-7d53-4dce-8409-e54d7c12710d", true},
		{"00000000-0000-0000-0000-000000000000", true},
		{"F45D3A94-7D53-4DCE-8409-E54D7C12710D", false}, // uppercase not matched
		{"f45d3a94-7d53-4dce-8409-e54d7c12710", false},   // too short
		{"f45d3a94-7d53-4dce-8409-e54d7c12710dd", false},  // too long
		{"f45d3a947d534dce8409e54d7c12710d", true},         // no dashes - valid as hex prefix
		{" f45d3a94-7d53-4dce-8409-e54d7c12710d", false},  // leading space
		{"f45d3a94-7d53-4dce-8409-e54d7c12710d ", false},  // trailing space
		{"テスト", false},
		{"32414", false},
		{"duplicate", false},
	}
	for _, tt := range tests {
		if got := isUUID(tt.input); got != tt.want {
			t.Errorf("isUUID(%q)=%v, want %v", tt.input, got, tt.want)
		}
	}
}

// --- runCreate claude launch test ---

func TestRunCreate_LaunchesClaude(t *testing.T) {
	app, stdout, _ := testApp(t)

	// Stub ExecCommandContext to avoid actually running claude
	origExec := ExecCommandContext
	defer func() { ExecCommandContext = origExec }()

	var capturedArgs []string
	ExecCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		capturedArgs = append([]string{name}, args...)
		// Return a command that just exits successfully
		return exec.CommandContext(ctx, "true")
	}

	code := app.Run(context.Background(), []string{"new", "999", "test-session"})
	if code != 0 {
		t.Fatalf("runCreate returned %d, stdout=%s", code, stdout.String())
	}

	// Verify claude was called with --session-id
	if len(capturedArgs) < 3 {
		t.Fatalf("expected claude call, got args: %v", capturedArgs)
	}
	if capturedArgs[0] != "claude" {
		t.Errorf("expected 'claude', got %s", capturedArgs[0])
	}
	if capturedArgs[1] != "--session-id" {
		t.Errorf("expected '--session-id', got %s", capturedArgs[1])
	}
	// Third arg should be a UUID
	if capturedArgs[2] == "" {
		t.Error("session ID should not be empty")
	}

	out := stdout.String()
	if !strings.Contains(out, "created:") {
		t.Error("output should contain 'created:'")
	}
	if !strings.Contains(out, "Starting claude session") {
		t.Error("output should mention starting claude")
	}
}

func TestRunCreate_ClaudeFailureIsNonFatal(t *testing.T) {
	app, _, stderr := testApp(t)

	origExec := ExecCommandContext
	defer func() { ExecCommandContext = origExec }()

	ExecCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "false") // exits with code 1
	}

	code := app.Run(context.Background(), []string{"new", "888", "test-fail"})
	// Should still return 0 since claude failure is non-fatal
	if code != 0 {
		t.Fatalf("runCreate should return 0 even if claude fails, got %d", code)
	}
	if !strings.Contains(stderr.String(), "warning: claude exited") {
		t.Error("should warn about claude exit")
	}
}

func TestRunCreate_NoGitRoot(t *testing.T) {
	app, stdout, _ := testApp(t)

	origExec := ExecCommandContext
	defer func() { ExecCommandContext = origExec }()

	var capturedDir string
	ExecCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "true")
		capturedDir = cmd.Dir // will be "" (inherits process cwd)
		return cmd
	}

	// Run in a non-git temp directory
	origDir, _ := os.Getwd()
	tmpDir := t.TempDir()
	os.Chdir(tmpDir)
	defer os.Chdir(origDir)

	code := app.Run(context.Background(), []string{"new", "777", "no-git-session"})
	if code != 0 {
		t.Fatalf("runCreate returned %d, stdout=%s", code, stdout.String())
	}

	// cmd.Dir should be empty (no git root), meaning it inherits cwd
	if capturedDir != "" {
		t.Errorf("expected empty Dir (no git root), got %q", capturedDir)
	}
}

// --- import tests ---

func TestRunImport_Basic(t *testing.T) {
	app, stdout, _ := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024

	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	writeTestJSONL(t, sessionDir, sid+".jsonl", []map[string]any{
		{"sessionId": sid, "uuid": "u1", "message": "hello"},
	})

	code := app.runImport(context.Background(), []string{"--issue", "42", sid})
	if code != 0 {
		t.Fatalf("runImport returned %d", code)
	}

	out := stdout.String()
	if !strings.Contains(out, "imported:") {
		t.Errorf("expected 'imported:', got: %s", out)
	}
	if !strings.Contains(out, sid) {
		t.Errorf("expected session_id in output, got: %s", out)
	}

	// Verify session meta was created
	store := app.store()
	sessions, _ := store.ListSessions("", "42")
	if len(sessions) == 0 {
		t.Fatal("expected at least one session after import")
	}
	if sessions[0].SessionID != sid {
		t.Errorf("SessionID=%s, want %s", sessions[0].SessionID, sid)
	}
}

func TestRunImport_ByPrefix(t *testing.T) {
	app, stdout, _ := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024

	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	writeTestJSONL(t, sessionDir, sid+".jsonl", []map[string]any{
		{"sessionId": sid, "uuid": "u1"},
	})

	// Use prefix
	code := app.runImport(context.Background(), []string{"--issue", "42", "53e380dd"})
	if code != 0 {
		t.Fatalf("runImport returned %d", code)
	}

	out := stdout.String()
	if !strings.Contains(out, sid) {
		t.Errorf("expected full session_id in output, got: %s", out)
	}
}

func TestRunImport_WithAlias(t *testing.T) {
	app, stdout, _ := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024

	sid := "aabbccdd-1234-5678-abcd-ef0123456789"
	writeTestJSONL(t, sessionDir, sid+".jsonl", []map[string]any{
		{"sessionId": sid, "uuid": "u1"},
	})

	code := app.runImport(context.Background(), []string{"--issue", "42", sid, "my-alias"})
	if code != 0 {
		t.Fatalf("runImport returned %d", code)
	}

	out := stdout.String()
	if !strings.Contains(out, "my-alias") {
		t.Errorf("expected alias in output, got: %s", out)
	}

	store := app.store()
	meta, err := store.ReadSessionMeta("", "42", "my-alias")
	if err != nil {
		t.Fatal(err)
	}
	if meta.SessionID != sid {
		t.Errorf("SessionID=%s, want %s", meta.SessionID, sid)
	}
}

func TestRunImport_RequiresIssue(t *testing.T) {
	app, _, stderr := testApp(t)

	code := app.runImport(context.Background(), []string{"53e380dd"})
	if code != 1 {
		t.Fatalf("expected 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "--issue is required") {
		t.Errorf("expected --issue error, got: %s", stderr.String())
	}
}

func TestRunImport_NotFound(t *testing.T) {
	app, _, stderr := testApp(t)
	app.Config.SessionLogRoots = []string{t.TempDir()}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024

	code := app.runImport(context.Background(), []string{"--issue", "42", "deadbeef"})
	if code != 1 {
		t.Fatalf("expected 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "not found") {
		t.Errorf("expected not found error, got: %s", stderr.String())
	}
}

// --- duplicate auto-import tests ---

func TestRunDuplicate_AutoImport(t *testing.T) {
	app, stdout, stderr := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024

	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	writeTestJSONL(t, sessionDir, sid+".jsonl", []map[string]any{
		{"sessionId": sid, "uuid": "u1", "message": "hello"},
		{"sessionId": sid, "uuid": "u2", "parentUuid": "u1", "message": "hi"},
	})

	// cp with UUID not in CCI + --issue should auto-import then duplicate
	code := app.runDuplicate(context.Background(), []string{"--issue", "42", sid, "my-copy"})
	if code != 0 {
		t.Fatalf("runDuplicate returned %d, stderr=%s", code, stderr.String())
	}

	out := stdout.String()
	if !strings.Contains(out, "duplicated:") {
		t.Errorf("expected 'duplicated:', got: %s", out)
	}
	if !strings.Contains(out, "my-copy") {
		t.Errorf("expected 'my-copy' in output, got: %s", out)
	}
	// stderr should mention auto-import
	if !strings.Contains(stderr.String(), "auto-importing") {
		t.Errorf("expected auto-import message, got: %s", stderr.String())
	}
}

func TestRunDuplicate_AutoImport_RequiresIssue(t *testing.T) {
	app, _, stderr := testApp(t)
	app.Config.SessionLogRoots = []string{t.TempDir()}

	// UUID not in CCI, no --issue
	code := app.runDuplicate(context.Background(), []string{"53e380dd"})
	if code != 1 {
		t.Fatalf("expected 1, got %d", code)
	}
	errOut := stderr.String()
	if !strings.Contains(errOut, "hint:") {
		t.Errorf("expected hint about --issue, got: %s", errOut)
	}
}

// --- ListAll with project (PolicyBasename) ---

func TestListAll_WithProject(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	store.EnsureIssueDir("myproj", "1", "Issue 1")
	store.WriteSessionMeta("myproj", "1", "sess", SessionMeta{
		Title: "sess", SessionID: "s1", CreatedAt: "2026-01-01T00:00:00Z",
	})

	// Different project should not appear
	store.EnsureIssueDir("otherproj", "2", "Issue 2")
	store.WriteSessionMeta("otherproj", "2", "other", SessionMeta{
		Title: "other", SessionID: "s2", CreatedAt: "2026-01-01T00:00:00Z",
	})

	items, err := store.ListAll("myproj")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items=%d, want 1 (only myproj)", len(items))
	}
	if items[0].IssueNumber != "1" {
		t.Errorf("IssueNumber=%s, want 1", items[0].IssueNumber)
	}
}

// --- List output format ---

func TestRunList_OutputFormat(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("", "12345", "Some Feature")
	writeJSON(filepath.Join(app.BaseDir, "12345", ".metadata.json"), IssueMetadata{
		IssueNumber: "12345", Title: "Some Feature", CreatedAt: "2026-03-01T00:00:00Z",
	})
	store.WriteSessionMeta("", "12345", "review-a", SessionMeta{
		Title: "review-a", SessionID: "aaaa-bbbb-cccc-dddd-eeee", CreatedAt: "2026-03-05T10:00:00Z",
	})
	store.WriteSessionMeta("", "12345", "review-b-long-name", SessionMeta{
		Title: "review-b-long-name", SessionID: "1111-2222-3333-4444-5555", CreatedAt: "2026-03-05T11:00:00Z",
	})

	code := app.runList(context.Background(), nil)
	if code != 0 {
		t.Fatalf("runList returned %d", code)
	}

	out := stdout.String()
	lines := strings.Split(strings.TrimSpace(out), "\n")

	// First line should be the issue
	if !strings.HasPrefix(lines[0], "12345") {
		t.Errorf("first line should start with issue number: %s", lines[0])
	}
	if !strings.Contains(lines[0], "Some Feature") {
		t.Errorf("first line should contain title: %s", lines[0])
	}

	// Session lines should be indented
	for _, line := range lines[1:] {
		if !strings.HasPrefix(line, "  ") {
			t.Errorf("session line should be indented: %q", line)
		}
	}
}

// --- List --all tests ---

func TestRunList_All_CrossProject(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	// Project A: issue with newer session
	store.EnsureIssueDir("proj-a", "10", "Feature A")
	writeJSON(filepath.Join(app.BaseDir, "proj-a", "10", ".metadata.json"), IssueMetadata{
		IssueNumber: "10", Title: "Feature A", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("proj-a", "10", "sess-a", SessionMeta{
		Title: "sess-a", SessionID: "aaaaaaaa-1111-2222-3333-444444444444", CreatedAt: "2026-03-10T00:00:00Z",
	})

	// Project B: issue with older session
	store.EnsureIssueDir("proj-b", "20", "Feature B")
	writeJSON(filepath.Join(app.BaseDir, "proj-b", "20", ".metadata.json"), IssueMetadata{
		IssueNumber: "20", Title: "Feature B", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("proj-b", "20", "sess-b", SessionMeta{
		Title: "sess-b", SessionID: "bbbbbbbb-1111-2222-3333-444444444444", CreatedAt: "2026-03-05T00:00:00Z",
	})

	// Project C: issue with newest session
	store.EnsureIssueDir("proj-c", "30", "Feature C")
	writeJSON(filepath.Join(app.BaseDir, "proj-c", "30", ".metadata.json"), IssueMetadata{
		IssueNumber: "30", Title: "Feature C", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("proj-c", "30", "sess-c", SessionMeta{
		Title: "sess-c", SessionID: "cccccccc-1111-2222-3333-444444444444", CreatedAt: "2026-03-15T00:00:00Z",
	})

	code := app.runList(context.Background(), []string{"--all"})
	if code != 0 {
		t.Fatalf("runList --all returned %d", code)
	}

	out := stdout.String()

	// All three projects should appear
	if !strings.Contains(out, "proj-a/10") {
		t.Error("proj-a/10 should appear in output")
	}
	if !strings.Contains(out, "proj-b/20") {
		t.Error("proj-b/20 should appear in output")
	}
	if !strings.Contains(out, "proj-c/30") {
		t.Error("proj-c/30 should appear in output")
	}

	// Order: proj-c (Mar 15) -> proj-a (Mar 10) -> proj-b (Mar 5)
	idxC := strings.Index(out, "proj-c/30")
	idxA := strings.Index(out, "proj-a/10")
	idxB := strings.Index(out, "proj-b/20")
	if idxC > idxA {
		t.Errorf("proj-c should appear before proj-a (newer session)")
	}
	if idxA > idxB {
		t.Errorf("proj-a should appear before proj-b (newer session)")
	}

	// Sessions should still be indented
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(line, "  ") {
			// session line — check it has short UUID
			if !strings.Contains(line, "  sess-") {
				t.Errorf("session line should contain alias: %q", line)
			}
		}
	}
}

func TestRunList_All_Empty(t *testing.T) {
	app, stdout, _ := testApp(t)

	code := app.runList(context.Background(), []string{"--all"})
	if code != 0 {
		t.Fatalf("runList --all returned %d", code)
	}
	if !strings.Contains(stdout.String(), "no issues found") {
		t.Error("expected 'no issues found' for empty --all")
	}
}

func TestRunList_All_Limit(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	// Create 5 projects with 1 issue each
	for i := 1; i <= 5; i++ {
		proj := fmt.Sprintf("proj-%d", i)
		num := fmt.Sprintf("%d", i)
		store.EnsureIssueDir(proj, num, fmt.Sprintf("Issue %d", i))
		writeJSON(filepath.Join(app.BaseDir, proj, num, ".metadata.json"), IssueMetadata{
			IssueNumber: num, Title: fmt.Sprintf("Issue %d", i),
			CreatedAt: fmt.Sprintf("2026-03-%02dT00:00:00Z", i),
		})
		store.WriteSessionMeta(proj, num, fmt.Sprintf("s%d", i), SessionMeta{
			Title: fmt.Sprintf("s%d", i), SessionID: fmt.Sprintf("sid-%d", i),
			CreatedAt: fmt.Sprintf("2026-03-%02dT00:00:00Z", i),
		})
	}

	code := app.runList(context.Background(), []string{"--all", "--limit", "3"})
	if code != 0 {
		t.Fatalf("runList returned %d", code)
	}

	out := stdout.String()
	// Count issue lines (lines that don't start with spaces)
	issueCount := 0
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line != "" && !strings.HasPrefix(line, "  ") {
			issueCount++
		}
	}
	if issueCount != 3 {
		t.Errorf("expected 3 issues with --limit 3, got %d\n%s", issueCount, out)
	}
}

func TestRunList_All_ProjectPrefixInOutput(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	store.EnsureIssueDir("my-repo", "42", "Test Issue")
	writeJSON(filepath.Join(app.BaseDir, "my-repo", "42", ".metadata.json"), IssueMetadata{
		IssueNumber: "42", Title: "Test Issue", CreatedAt: "2026-03-01T00:00:00Z",
	})
	store.WriteSessionMeta("my-repo", "42", "fix-bug", SessionMeta{
		Title: "fix-bug", SessionID: "deadbeef-1234-5678-abcd-ef0123456789", CreatedAt: "2026-03-01T00:00:00Z",
	})

	code := app.runList(context.Background(), []string{"--all"})
	if code != 0 {
		t.Fatalf("runList returned %d", code)
	}

	out := stdout.String()
	lines := strings.Split(strings.TrimSpace(out), "\n")

	// Issue line should have "project/issue  title" format
	if !strings.HasPrefix(lines[0], "my-repo/42") {
		t.Errorf("issue line should have project prefix: %q", lines[0])
	}
	if !strings.Contains(lines[0], "Test Issue") {
		t.Errorf("issue line should contain title: %q", lines[0])
	}

	// Session line should NOT have project prefix
	if len(lines) < 2 {
		t.Fatal("expected session line")
	}
	if strings.Contains(lines[1], "my-repo") {
		t.Errorf("session line should not have project prefix: %q", lines[1])
	}
}

func TestRunList_All_MultipleIssuesPerProject(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()

	// Project with two issues
	store.EnsureIssueDir("proj-x", "1", "Issue 1")
	writeJSON(filepath.Join(app.BaseDir, "proj-x", "1", ".metadata.json"), IssueMetadata{
		IssueNumber: "1", Title: "Issue 1", CreatedAt: "2026-03-01T00:00:00Z",
	})
	store.WriteSessionMeta("proj-x", "1", "s1", SessionMeta{
		Title: "s1", SessionID: "sid-1", CreatedAt: "2026-03-10T00:00:00Z",
	})

	store.EnsureIssueDir("proj-x", "2", "Issue 2")
	writeJSON(filepath.Join(app.BaseDir, "proj-x", "2", ".metadata.json"), IssueMetadata{
		IssueNumber: "2", Title: "Issue 2", CreatedAt: "2026-03-02T00:00:00Z",
	})
	store.WriteSessionMeta("proj-x", "2", "s2", SessionMeta{
		Title: "s2", SessionID: "sid-2", CreatedAt: "2026-03-05T00:00:00Z",
	})

	// Another project
	store.EnsureIssueDir("proj-y", "3", "Issue 3")
	writeJSON(filepath.Join(app.BaseDir, "proj-y", "3", ".metadata.json"), IssueMetadata{
		IssueNumber: "3", Title: "Issue 3", CreatedAt: "2026-03-03T00:00:00Z",
	})
	store.WriteSessionMeta("proj-y", "3", "s3", SessionMeta{
		Title: "s3", SessionID: "sid-3", CreatedAt: "2026-03-07T00:00:00Z",
	})

	code := app.runList(context.Background(), []string{"--all"})
	if code != 0 {
		t.Fatalf("runList returned %d", code)
	}

	out := stdout.String()

	// Global sort order: proj-x/1 (Mar 10) -> proj-y/3 (Mar 7) -> proj-x/2 (Mar 5)
	idx1 := strings.Index(out, "proj-x/1")
	idx3 := strings.Index(out, "proj-y/3")
	idx2 := strings.Index(out, "proj-x/2")
	if idx1 < 0 || idx3 < 0 || idx2 < 0 {
		t.Fatalf("all issues should appear:\n%s", out)
	}
	if idx1 > idx3 {
		t.Errorf("proj-x/1 (Mar 10) should appear before proj-y/3 (Mar 7)")
	}
	if idx3 > idx2 {
		t.Errorf("proj-y/3 (Mar 7) should appear before proj-x/2 (Mar 5)")
	}
}

// --- ListProjects / ListAllCrossProject unit tests ---

func TestListProjects(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	store.EnsureIssueDir("alpha", "1", "A")
	store.EnsureIssueDir("beta", "2", "B")
	// Hidden dir should be excluded
	os.MkdirAll(filepath.Join(dir, ".index"), 0o755)

	projects, err := store.ListProjects()
	if err != nil {
		t.Fatal(err)
	}

	if len(projects) != 2 {
		t.Fatalf("projects=%d, want 2", len(projects))
	}
	// ReadDir returns sorted by name
	if projects[0] != "alpha" || projects[1] != "beta" {
		t.Errorf("projects=%v, want [alpha beta]", projects)
	}
}

func TestListAllCrossProject_SortOrder(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	// proj-a: old session
	store.EnsureIssueDir("proj-a", "1", "A")
	writeJSON(filepath.Join(dir, "proj-a", "1", ".metadata.json"), IssueMetadata{
		IssueNumber: "1", Title: "A", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("proj-a", "1", "old", SessionMeta{
		Title: "old", SessionID: "s1", CreatedAt: "2026-01-01T00:00:00Z",
	})

	// proj-b: newest session
	store.EnsureIssueDir("proj-b", "2", "B")
	writeJSON(filepath.Join(dir, "proj-b", "2", ".metadata.json"), IssueMetadata{
		IssueNumber: "2", Title: "B", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("proj-b", "2", "new", SessionMeta{
		Title: "new", SessionID: "s2", CreatedAt: "2026-12-01T00:00:00Z",
	})

	// proj-c: middle session
	store.EnsureIssueDir("proj-c", "3", "C")
	writeJSON(filepath.Join(dir, "proj-c", "3", ".metadata.json"), IssueMetadata{
		IssueNumber: "3", Title: "C", CreatedAt: "2026-01-01T00:00:00Z",
	})
	store.WriteSessionMeta("proj-c", "3", "mid", SessionMeta{
		Title: "mid", SessionID: "s3", CreatedAt: "2026-06-01T00:00:00Z",
	})

	items, err := store.ListAllCrossProject()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("items=%d, want 3", len(items))
	}

	// Order: proj-b (Dec) -> proj-c (Jun) -> proj-a (Jan)
	if items[0].Project != "proj-b" {
		t.Errorf("first=%s, want proj-b", items[0].Project)
	}
	if items[1].Project != "proj-c" {
		t.Errorf("second=%s, want proj-c", items[1].Project)
	}
	if items[2].Project != "proj-a" {
		t.Errorf("third=%s, want proj-a", items[2].Project)
	}
}

func TestListAllCrossProject_Empty(t *testing.T) {
	dir := t.TempDir()
	store := &MetadataStore{BaseDir: dir, Now: fixedNow}

	items, err := store.ListAllCrossProject()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Errorf("items=%d, want 0", len(items))
	}
}

// --- summary (set / new / show / list) tests ---

func TestRunSet_SummaryByAlias(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "review-a", SessionMeta{
		Title: "review-a", SessionID: "sid-1", CreatedAt: "2026-03-05T10:00:00Z",
	})

	code := app.Run(context.Background(), []string{"set", "review-a", "--issue", "42", "--summary", "reproducing the 500 on /orders"})
	if code != 0 {
		t.Fatalf("set returned %d", code)
	}

	meta, err := store.ReadSessionMeta("", "42", "review-a")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "reproducing the 500 on /orders" {
		t.Errorf("Summary=%q", meta.Summary)
	}
	if meta.UpdatedAt == "" {
		t.Error("UpdatedAt should be set")
	}
	if !strings.Contains(stdout.String(), "updated: review-a") {
		t.Errorf("output should confirm the update: %s", stdout.String())
	}
}

func TestRunSet_ByUUID(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	sid := "a1b2c3d4-e5f6-7890-abcd-ef1234567890"
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "review-a", SessionMeta{
		Title: "review-a", SessionID: sid, CreatedAt: "2026-03-05T10:00:00Z",
	})

	// Short UUID prefix, no --issue needed.
	code := app.runSet(context.Background(), []string{"a1b2c3d4", "--summary", "by uuid", "--title", "Renamed"})
	if code != 0 {
		t.Fatalf("set returned %d", code)
	}
	meta, err := store.ReadSessionMeta("", "42", "review-a")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "by uuid" {
		t.Errorf("Summary=%q", meta.Summary)
	}
	if meta.Title != "Renamed" {
		t.Errorf("Title=%q, want Renamed", meta.Title)
	}
}

func TestRunSet_Append(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "s", SessionMeta{
		Title: "s", Summary: "step 1 done", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runSet(context.Background(), []string{"s", "--issue", "42", "--summary", "step 2 done", "--append"}); code != 0 {
		t.Fatalf("set returned %d", code)
	}
	meta, _ := store.ReadSessionMeta("", "42", "s")
	if meta.Summary != "step 1 done\nstep 2 done" {
		t.Errorf("Summary=%q", meta.Summary)
	}
}

func TestRunSet_ClearSummary(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "s", SessionMeta{
		Title: "s", Summary: "stale", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runSet(context.Background(), []string{"s", "--issue", "42", "--summary", ""}); code != 0 {
		t.Fatalf("set returned %d", code)
	}
	meta, _ := store.ReadSessionMeta("", "42", "s")
	if meta.Summary != "" {
		t.Errorf("Summary=%q, want cleared", meta.Summary)
	}
}

func TestRunSet_TitleOnlyKeepsSummary(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "s", SessionMeta{
		Title: "s", Summary: "keep me", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runSet(context.Background(), []string{"s", "--issue", "42", "--title", "New"}); code != 0 {
		t.Fatalf("set returned %d", code)
	}
	meta, _ := store.ReadSessionMeta("", "42", "s")
	if meta.Summary != "keep me" {
		t.Errorf("Summary=%q, want untouched", meta.Summary)
	}
	if meta.Title != "New" {
		t.Errorf("Title=%q", meta.Title)
	}
}

func TestRunSet_NoFlagsIsAnError(t *testing.T) {
	app, _, stderr := testApp(t)
	if code := app.runSet(context.Background(), []string{"s", "--issue", "42"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "nothing to update") {
		t.Errorf("stderr=%q", stderr.String())
	}
}

func TestRunSet_RequiresIssueForAlias(t *testing.T) {
	app, _, stderr := testApp(t)
	if code := app.runSet(context.Background(), []string{"s", "--summary", "x"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "--issue is required") {
		t.Errorf("stderr=%q", stderr.String())
	}
}

func TestRunSet_NoTarget(t *testing.T) {
	app, _, stderr := testApp(t)
	if code := app.runSet(context.Background(), []string{"--summary", "x"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "usage: cci set") {
		t.Errorf("stderr=%q", stderr.String())
	}
}

func TestRunCreate_WithSummary(t *testing.T) {
	app, _, _ := testApp(t)

	origExec := ExecCommandContext
	defer func() { ExecCommandContext = origExec }()
	ExecCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "true")
	}

	code := app.Run(context.Background(), []string{"new", "555", "with-summary", "--summary", "port the parser to the new AST"})
	if code != 0 {
		t.Fatalf("new returned %d", code)
	}

	meta, err := app.store().ReadSessionMeta("", "555", "with-summary")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "port the parser to the new AST" {
		t.Errorf("Summary=%q", meta.Summary)
	}
}

func TestRunShow_PrintsSummary(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "s", SessionMeta{
		Title:     "s",
		Summary:   "first line\nsecond line",
		SessionID: "sid",
		CreatedAt: "2026-03-05T10:00:00Z",
		UpdatedAt: "2026-03-06T10:00:00Z",
	})

	if code := app.runShow(context.Background(), []string{"s", "--issue", "42"}); code != 0 {
		t.Fatalf("show returned %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "Summary:    first line") || !strings.Contains(out, "second line") {
		t.Errorf("show should print the whole summary:\n%s", out)
	}
	if !strings.Contains(out, "UpdatedAt:  2026-03-06T10:00:00Z") {
		t.Errorf("show should print UpdatedAt:\n%s", out)
	}
}

func TestRunList_ShowsSummaryFirstLine(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "with", SessionMeta{
		Title: "with", Summary: "why this fork exists\nmore detail", SessionID: "aaaaaaaa-1111", CreatedAt: "2026-03-05T10:00:00Z",
	})
	store.WriteSessionMeta("", "42", "without", SessionMeta{
		Title: "without", SessionID: "bbbbbbbb-2222", CreatedAt: "2026-03-04T10:00:00Z",
	})

	if code := app.runList(context.Background(), nil); code != 0 {
		t.Fatalf("list returned %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "why this fork exists") {
		t.Errorf("list should show the summary's first line:\n%s", out)
	}
	if strings.Contains(out, "more detail") {
		t.Errorf("list should show only the first line:\n%s", out)
	}
	// The session without a summary must not gain a blank line.
	if strings.Contains(out, "without\n \n") {
		t.Errorf("unexpected blank summary line:\n%s", out)
	}
}

func TestPermuteArgs(t *testing.T) {
	newFS := func() *flag.FlagSet {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.String("issue", "", "")
		fs.String("summary", "", "")
		fs.Bool("append", false, "")
		return fs
	}

	tests := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{name: "flags after positional",
			in:   []string{"alias", "--issue", "42", "--summary", "s"},
			want: []string{"--issue", "42", "--summary", "s", "alias"}},
		{name: "already ordered",
			in:   []string{"--issue", "42", "alias"},
			want: []string{"--issue", "42", "alias"}},
		{name: "bool flag takes no value",
			in:   []string{"alias", "--append", "other"},
			want: []string{"--append", "alias", "other"}},
		{name: "attached value",
			in:   []string{"alias", "--summary=x"},
			want: []string{"--summary=x", "alias"}},
		{name: "dash is a value, not a flag",
			in:   []string{"alias", "--summary", "-"},
			want: []string{"--summary", "-", "alias"}},
		{name: "double dash is preserved",
			in:   []string{"--append", "--", "--not-a-flag"},
			want: []string{"--append", "--", "--not-a-flag"}},
		{name: "positional order preserved",
			in:   []string{"a", "--issue", "42", "b", "c"},
			want: []string{"--issue", "42", "a", "b", "c"}},
		{name: "unknown flag is left for the parser to reject",
			in:   []string{"alias", "--nope"},
			want: []string{"--nope", "alias"}},
		{name: "value flag with no value fails",
			in:      []string{"alias", "--summary"},
			wantErr: true},
		{name: "value flag with no value fails even with positionals present",
			in:      []string{"base", "fork", "--issue", "42", "--summary"},
			wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := permuteArgs(newFS(), tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("permuteArgs(%v) = %v, want an error", tt.in, got)
				}
				if !strings.Contains(err.Error(), "flag needs an argument") {
					t.Errorf("err=%q", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(got, "\x00") != strings.Join(tt.want, "\x00") {
				t.Errorf("permuteArgs(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// A value-less flag must never be reordered ahead of the positional arguments:
// doing so binds the first positional to the flag and silently targets the
// wrong session.
func TestParseFlags_MissingValueDoesNotEatPositional(t *testing.T) {
	app, _, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "base", SessionMeta{
		Title: "base", SessionID: "sid-base", CreatedAt: "2026-03-05T10:00:00Z",
	})

	code := app.runDuplicate(context.Background(), []string{"base", "fork", "--issue", "42", "--summary"})
	if code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "flag needs an argument: --summary") {
		t.Errorf("stderr should report the missing value, got: %q", stderr.String())
	}
	if strings.Contains(stderr.String(), "load base session meta") {
		t.Error("must not fall through to duplicating with a mis-bound base alias")
	}
}

func TestRunSet_DoubleDashTarget(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "-weird", SessionMeta{
		Title: "-weird", SessionID: "sid-weird", CreatedAt: "2026-03-05T10:00:00Z",
	})

	code := app.runSet(context.Background(), []string{"--issue", "42", "--summary", "x", "--", "-weird"})
	if code != 0 {
		t.Fatalf("set returned %d", code)
	}
	meta, err := store.ReadSessionMeta("", "42", "-weird")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "x" {
		t.Errorf("Summary=%q", meta.Summary)
	}
}

// --- stdin handling for --summary - ---

// stdinFile returns an *os.File holding content, for use as App.Stdin.
func stdinFile(t *testing.T, content string) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestResolveSummary_Stdin(t *testing.T) {
	app, _, _ := testApp(t)
	app.Stdin = stdinFile(t, "line one\nline two\n")

	got, err := app.resolveSummary("-", false)
	if err != nil {
		t.Fatal(err)
	}
	if got != "line one\nline two" {
		t.Errorf("got %q, want the stdin text with the trailing newline trimmed", got)
	}
}

func TestResolveSummary_Literal(t *testing.T) {
	app, _, _ := testApp(t)
	got, err := app.resolveSummary("plain text", true)
	if err != nil {
		t.Fatal(err)
	}
	if got != "plain text" {
		t.Errorf("got %q", got)
	}
}

func TestResolveSummary_KeepStdinRestoresTerminal(t *testing.T) {
	app, _, _ := testApp(t)
	app.Stdin = stdinFile(t, "summary text\n")
	tty := stdinFile(t, "r\n") // stands in for /dev/tty
	app.openTTYFunc = func() (*os.File, error) { return tty, nil }

	got, err := app.resolveSummary("-", true)
	if err != nil {
		t.Fatal(err)
	}
	if got != "summary text" {
		t.Errorf("got %q", got)
	}
	if app.stdin() != tty {
		t.Error("stdin should have been restored to the terminal")
	}
	// The restored stdin must still be readable for a prompt.
	if choice := app.promptConflictPolicy("alias"); choice != "r" {
		t.Errorf("prompt read %q from the restored stdin, want \"r\"", choice)
	}
}

func TestResolveSummary_KeepStdinWithoutTerminalFails(t *testing.T) {
	app, _, _ := testApp(t)
	app.Stdin = stdinFile(t, "summary text\n")
	app.openTTYFunc = func() (*os.File, error) { return nil, fmt.Errorf("no such device") }

	_, err := app.resolveSummary("-", true)
	if err == nil {
		t.Fatal("expected an error when stdin cannot be restored")
	}
	if !strings.Contains(err.Error(), "cci set") {
		t.Errorf("error should point at the alternative, got: %v", err)
	}
}

// cci new hands stdin to the claude child process, so "--summary -" must not
// leave it at EOF.
func TestRunCreate_SummaryFromStdinKeepsClaudeInteractive(t *testing.T) {
	app, _, _ := testApp(t)
	app.Stdin = stdinFile(t, "what this session is for\n")
	tty := stdinFile(t, "")
	app.openTTYFunc = func() (*os.File, error) { return tty, nil }

	origExec := ExecCommandContext
	defer func() { ExecCommandContext = origExec }()
	var child *exec.Cmd
	ExecCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		child = exec.CommandContext(ctx, "true")
		return child
	}

	code := app.Run(context.Background(), []string{"new", "666", "s", "--summary", "-"})
	if code != 0 {
		t.Fatalf("new returned %d", code)
	}
	meta, err := app.store().ReadSessionMeta("", "666", "s")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "what this session is for" {
		t.Errorf("Summary=%q", meta.Summary)
	}
	if app.stdin() != tty {
		t.Error("stdin should have been restored before launching claude")
	}
	if child == nil || child.Stdin != tty {
		t.Errorf("claude should be launched with the restored stdin, got %v", child.Stdin)
	}
}

func TestRunCreate_SummaryFromStdinWithoutTerminalFails(t *testing.T) {
	app, _, stderr := testApp(t)
	app.Stdin = stdinFile(t, "summary\n")
	app.openTTYFunc = func() (*os.File, error) { return nil, fmt.Errorf("no tty") }

	origExec := ExecCommandContext
	defer func() { ExecCommandContext = origExec }()
	launched := false
	ExecCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		launched = true
		return exec.CommandContext(ctx, "true")
	}

	if code := app.Run(context.Background(), []string{"new", "667", "s", "--summary", "-"}); code != 1 {
		t.Fatal("expected exit 1 when stdin cannot be restored")
	}
	if launched {
		t.Error("claude must not be launched with an exhausted stdin")
	}
	if !strings.Contains(stderr.String(), "--summary - consumes stdin") {
		t.Errorf("stderr=%q", stderr.String())
	}
}

// duplicate only needs stdin if it actually reaches the conflict prompt, so
// "--summary -" works without a terminal.
func TestRunDuplicate_SummaryFromStdinWithExplicitPolicy(t *testing.T) {
	app, _, _ := testApp(t)
	app.Stdin = stdinFile(t, "fork rationale\n")
	app.openTTYFunc = func() (*os.File, error) { return nil, fmt.Errorf("no tty") }

	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024
	app.Config.ScanHeadLines = 10

	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "base", SessionMeta{
		Title: "base", SessionID: "sid-base", CreatedAt: "2026-03-05T10:00:00Z",
	})
	if err := os.WriteFile(filepath.Join(sessionDir, "sid-base.jsonl"),
		[]byte(`{"sessionId":"sid-base","uuid":"u1"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code := app.runDuplicate(context.Background(), []string{"base", "fork", "--issue", "42", "--summary", "-", "--replace"})
	if code != 0 {
		t.Fatalf("duplicate returned %d", code)
	}
	meta, err := store.ReadSessionMeta("", "42", "fork")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "fork rationale" {
		t.Errorf("Summary=%q", meta.Summary)
	}
}

// --- global flag handling ---

// A global flag after the subcommand name must be parsed as a flag, never
// stripped from argv: stripping it would silently bind the following argument
// to the preceding value-taking flag.
func TestRun_VerboseAfterSubcommandDoesNotEatValues(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "s", SessionMeta{
		Title: "s", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z",
	})

	code := app.Run(context.Background(), []string{"set", "s", "--issue", "42", "--verbose", "--summary", "S"})
	if code != 0 {
		t.Fatalf("set returned %d", code)
	}
	meta, err := store.ReadSessionMeta("", "42", "s")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "S" {
		t.Errorf("Summary=%q, want %q", meta.Summary, "S")
	}
	if !app.Verbose {
		t.Error("--verbose after the subcommand should still enable verbose mode")
	}
}

func TestRun_GlobalVerboseBeforeSubcommand(t *testing.T) {
	app, stdout, _ := testApp(t)
	if code := app.Run(context.Background(), []string{"--verbose", "config"}); code != 0 {
		t.Fatalf("config returned %d", code)
	}
	if !app.Verbose {
		t.Error("leading --verbose should enable verbose mode")
	}
	if !strings.Contains(stdout.String(), "CCI_BASE:") {
		t.Errorf("config output missing: %q", stdout.String())
	}
}

// "-v" is a value like any other once it follows a value-taking flag, which is
// how the flag package behaves; what matters is that nothing shifts.
func TestRun_VerboseAsFlagValue(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "s", SessionMeta{
		Title: "s", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.Run(context.Background(), []string{"set", "s", "--issue", "42", "--title", "-v", "--summary", "S"}); code != 0 {
		t.Fatalf("set returned %d", code)
	}
	meta, _ := store.ReadSessionMeta("", "42", "s")
	if meta.Title != "-v" {
		t.Errorf("Title=%q, want the literal flag value %q", meta.Title, "-v")
	}
	if meta.Summary != "S" {
		t.Errorf("Summary=%q, want %q (must not be swallowed)", meta.Summary, "S")
	}
}

func TestRun_VerboseOnFlaglessSubcommand(t *testing.T) {
	app, _, _ := testApp(t)
	if code := app.Run(context.Background(), []string{"index", "rebuild", "--verbose"}); code != 0 {
		t.Fatalf("index rebuild returned %d", code)
	}
	if !app.Verbose {
		t.Error("--verbose should be honoured by flagless subcommands too")
	}
}

func TestRunSet_AppendWithoutSummaryIsAnError(t *testing.T) {
	app, _, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "s", SessionMeta{
		Title: "s", Summary: "keep", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runSet(context.Background(), []string{"s", "--issue", "42", "--title", "T", "--append"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "--append has nothing to append") {
		t.Errorf("stderr=%q", stderr.String())
	}
	// The title must not have been applied either.
	meta, _ := store.ReadSessionMeta("", "42", "s")
	if meta.Title != "s" {
		t.Errorf("Title=%q, want the rejected update not to have been written", meta.Title)
	}
}

// setupDuplicate builds an issue with one base session and its JSONL log.
func setupDuplicate(t *testing.T, app *App) *MetadataStore {
	t.Helper()
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024
	app.Config.ScanHeadLines = 10

	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "base", SessionMeta{
		Title: "base", SessionID: "sid-base", CreatedAt: "2026-03-05T10:00:00Z",
	})
	if err := os.WriteFile(filepath.Join(sessionDir, "sid-base.jsonl"),
		[]byte(`{"sessionId":"sid-base","uuid":"u1"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return store
}

// The conflict prompt is what needs stdin back, so a duplicate that never hits
// a conflict must not require a terminal.
func TestRunDuplicate_SummaryFromStdinNeedsNoTTYWithoutConflict(t *testing.T) {
	app, _, _ := testApp(t)
	app.Stdin = stdinFile(t, "fork rationale\n")
	app.openTTYFunc = func() (*os.File, error) { return nil, fmt.Errorf("no tty") }
	store := setupDuplicate(t, app)

	code := app.runDuplicate(context.Background(), []string{"base", "gamma", "--issue", "42", "--summary", "-"})
	if code != 0 {
		t.Fatalf("duplicate returned %d", code)
	}
	meta, err := store.ReadSessionMeta("", "42", "gamma")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "fork rationale" {
		t.Errorf("Summary=%q", meta.Summary)
	}
}

// When a conflict does arise and stdin cannot be restored, the run fails
// loudly instead of reporting a cancel the user never chose.
func TestRunDuplicate_ConflictWithoutTTYFails(t *testing.T) {
	app, stdout, stderr := testApp(t)
	app.Stdin = stdinFile(t, "fork rationale\n")
	app.openTTYFunc = func() (*os.File, error) { return nil, fmt.Errorf("no tty") }
	store := setupDuplicate(t, app)
	store.WriteSessionMeta("", "42", "gamma", SessionMeta{
		Title: "gamma", SessionID: "sid-gamma", CreatedAt: "2026-03-05T11:00:00Z",
	})

	code := app.runDuplicate(context.Background(), []string{"base", "gamma", "--issue", "42", "--summary", "-"})
	if code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "--replace, --keep-both or --cancel") {
		t.Errorf("stderr should say how to choose non-interactively: %q", stderr.String())
	}
	if strings.Contains(stdout.String(), "cancelled") {
		t.Error("a forced give-up must not be reported as a normal cancel")
	}
}

// The prompt restores the terminal itself when one exists.
func TestRunDuplicate_ConflictRestoresTTYForPrompt(t *testing.T) {
	app, stdout, _ := testApp(t)
	app.Stdin = stdinFile(t, "fork rationale\n")
	tty := stdinFile(t, "r\n") // choose [r]eplace at the prompt
	app.openTTYFunc = func() (*os.File, error) { return tty, nil }
	store := setupDuplicate(t, app)
	store.WriteSessionMeta("", "42", "gamma", SessionMeta{
		Title: "gamma", SessionID: "sid-gamma", CreatedAt: "2026-03-05T11:00:00Z",
	})

	code := app.runDuplicate(context.Background(), []string{"base", "gamma", "--issue", "42", "--summary", "-"})
	if code != 0 {
		t.Fatalf("duplicate returned %d, stdout=%s", code, stdout.String())
	}
	meta, err := store.ReadSessionMeta("", "42", "gamma")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "fork rationale" || meta.SessionID == "sid-gamma" {
		t.Errorf("gamma should have been replaced by the fork, got %+v", meta)
	}
}

func TestRunSet_AppendEmptyStdinIsAnError(t *testing.T) {
	app, stdout, stderr := testApp(t)
	app.Stdin = stdinFile(t, "")
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "s", SessionMeta{
		Title: "s", Summary: "keep", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runSet(context.Background(), []string{"s", "--issue", "42", "--summary", "-", "--append"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "the summary text is empty") {
		t.Errorf("stderr=%q", stderr.String())
	}
	if strings.Contains(stdout.String(), "updated:") {
		t.Error("a no-op append must not report an update")
	}
	meta, _ := store.ReadSessionMeta("", "42", "s")
	if meta.UpdatedAt != "" {
		t.Error("a rejected update must not stamp updated_at")
	}
}

// An alias that looks like a UUID prefix is still reachable via --issue.
func TestResolveTarget_HexAliasPrefersExistingSession(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "deadbeef", SessionMeta{
		Title: "deadbeef", SessionID: "11111111-2222-3333-4444-555555555555", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runSet(context.Background(), []string{"deadbeef", "--issue", "42", "--summary", "x"}); code != 0 {
		t.Fatalf("set returned %d", code)
	}
	meta, err := store.ReadSessionMeta("", "42", "deadbeef")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "x" {
		t.Errorf("Summary=%q", meta.Summary)
	}
}

// A UUID prefix with no session file of that name still resolves by UUID.
func TestResolveTarget_UUIDPrefixStillWinsWhenNoSuchAlias(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "review-a", SessionMeta{
		Title: "review-a", SessionID: "a1b2c3d4-e5f6-7890-abcd-ef1234567890", CreatedAt: "2026-03-05T10:00:00Z",
	})

	proj, issue, alias, err := app.resolveTarget("a1b2c3d4", "42", "")
	if err != nil {
		t.Fatal(err)
	}
	if proj != "" || issue != "42" || alias != "review-a" {
		t.Errorf("got (%q,%q,%q), want the UUID lookup result", proj, issue, alias)
	}
}

// --- destructive-operation guards ---

func TestRunMv_RefusesToOverwriteExistingSession(t *testing.T) {
	app, stdout, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "100", "Issue")
	store.WriteSessionMeta("", "100", "a", SessionMeta{
		Title: "a", SessionID: "sid-a", CreatedAt: "2026-03-05T10:00:00Z",
	})
	store.WriteSessionMeta("", "100", "z", SessionMeta{
		Title: "z", Summary: "z matters", SessionID: "sid-z", CreatedAt: "2026-03-05T11:00:00Z",
	})

	if code := app.runMv(context.Background(), []string{"a", "z", "--issue", "100"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session already exists") {
		t.Errorf("stderr=%q", stderr.String())
	}
	if strings.Contains(stdout.String(), "renamed") {
		t.Error("must not report a rename it refused")
	}

	// Both sessions must be intact.
	z, err := store.ReadSessionMeta("", "100", "z")
	if err != nil {
		t.Fatal(err)
	}
	if z.SessionID != "sid-z" || z.Summary != "z matters" {
		t.Errorf("target session was clobbered: %+v", z)
	}
	if !store.SessionExists("", "100", "a") {
		t.Error("source session must survive a refused rename")
	}
}

// An explicit --issue must scope the lookup: a UUID-looking target that is not
// in that issue must not resolve to a session elsewhere.
func TestResolveTarget_IssueScopesUUIDLookup(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "100", "Issue 100")
	store.WriteSessionMeta("", "100", "a", SessionMeta{
		Title: "a", SessionID: "aaaaaaaa-1111-2222-3333-444444444444", CreatedAt: "2026-03-05T10:00:00Z",
	})
	store.EnsureIssueDir("", "200", "Issue 200")
	store.WriteSessionMeta("", "200", "victim", SessionMeta{
		Title: "victim", SessionID: "deadbeef-1111-2222-3333-444444444444", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if _, _, _, err := app.resolveTarget("deadbeef", "100", ""); err == nil {
		t.Fatal("a UUID from another issue must not resolve under --issue 100")
	}

	// Without --issue the global lookup still finds it.
	_, issue, alias, err := app.resolveTarget("deadbeef", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if issue != "200" || alias != "victim" {
		t.Errorf("got issue %q alias %q, want 200/victim", issue, alias)
	}

	// And a UUID that is in the named issue still resolves.
	_, issue, alias, err = app.resolveTarget("aaaaaaaa", "100", "")
	if err != nil {
		t.Fatal(err)
	}
	if issue != "100" || alias != "a" {
		t.Errorf("got issue %q alias %q, want 100/a", issue, alias)
	}
}

func TestRunRm_IssueScopedUUIDDoesNotDeleteElsewhere(t *testing.T) {
	app, _, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "100", "Issue 100")
	store.EnsureIssueDir("", "200", "Issue 200")
	store.WriteSessionMeta("", "200", "victim", SessionMeta{
		Title: "victim", SessionID: "deadbeef-1111-2222-3333-444444444444", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runRm(context.Background(), []string{"deadbeef", "--issue", "100"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !store.SessionExists("", "200", "victim") {
		t.Fatal("rm --issue 100 deleted a session in issue 200")
	}
	if !strings.Contains(stderr.String(), "session not found: deadbeef in issue 100") {
		t.Errorf("stderr=%q", stderr.String())
	}
}

// "--summary -" cannot be replayed, so a bad target must be rejected before
// stdin is read.
func TestRunSet_UnknownTargetDoesNotConsumeStdin(t *testing.T) {
	app, _, stderr := testApp(t)
	stdin := stdinFile(t, "a carefully written summary\n")
	app.Stdin = stdin
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")

	if code := app.runSet(context.Background(), []string{"typo", "--issue", "42", "--summary", "-"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session not found") {
		t.Errorf("stderr=%q", stderr.String())
	}
	// stdin must still hold the text.
	rest, err := io.ReadAll(stdin)
	if err != nil {
		t.Fatal(err)
	}
	if string(rest) != "a carefully written summary\n" {
		t.Errorf("stdin was consumed before the target check, left: %q", string(rest))
	}
}

func TestRunConfig_AcceptsGlobalFlags(t *testing.T) {
	app, stdout, _ := testApp(t)
	if code := app.Run(context.Background(), []string{"config", "--verbose"}); code != 0 {
		t.Fatalf("config returned %d", code)
	}
	if !app.Verbose {
		t.Error("cci config --verbose should enable verbose mode")
	}
	if !strings.Contains(stdout.String(), "CCI_BASE:") {
		t.Errorf("config output missing: %q", stdout.String())
	}
}

// Renaming a session onto its own name must be a no-op, never a delete.
func TestRunMv_SameNameIsANoOp(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "foo", SessionMeta{
		Title: "foo", Summary: "matters", SessionID: "sid-foo", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runMv(context.Background(), []string{"foo", "foo", "--issue", "42"}); code != 0 {
		t.Fatalf("mv returned %d", code)
	}
	meta, err := store.ReadSessionMeta("", "42", "foo")
	if err != nil {
		t.Fatalf("the session must still exist: %v", err)
	}
	if meta.SessionID != "sid-foo" || meta.Summary != "matters" {
		t.Errorf("metadata was altered: %+v", meta)
	}
}

// A mistyped source must be reported as a missing source, not as a conflict
// with the destination.
func TestRunMv_MissingSourceIsNotReportedAsAConflict(t *testing.T) {
	app, _, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "good", SessionMeta{
		Title: "good", SessionID: "sid-good", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runMv(context.Background(), []string{"typo", "good", "--issue", "42"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	out := stderr.String()
	if strings.Contains(out, "already exists") || strings.Contains(out, "cci rm good") {
		t.Errorf("must not blame the destination or suggest deleting it: %q", out)
	}
	if !strings.Contains(out, "typo") {
		t.Errorf("error should name the missing source: %q", out)
	}
	if !store.SessionExists("", "42", "good") {
		t.Error("destination must be untouched")
	}
}

// duplicate resolves its base the same way every other command does.
func TestRunDuplicate_HexAliasResolvesLikeOtherCommands(t *testing.T) {
	app, stdout, stderr := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024
	app.Config.ScanHeadLines = 10

	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "deadbeef", SessionMeta{
		Title: "deadbeef", SessionID: "sid-base", CreatedAt: "2026-03-05T10:00:00Z",
	})
	if err := os.WriteFile(filepath.Join(sessionDir, "sid-base.jsonl"),
		[]byte(`{"sessionId":"sid-base","uuid":"u1"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code := app.runDuplicate(context.Background(), []string{"deadbeef", "fork", "--issue", "42"})
	if code != 0 {
		t.Fatalf("duplicate returned %d, stderr=%s", code, stderr.String())
	}
	if !store.SessionExists("", "42", "fork") {
		t.Error("fork was not created")
	}
	if !strings.Contains(stdout.String(), "duplicated: deadbeef -> fork") {
		t.Errorf("stdout=%q", stdout.String())
	}
}

// A UUID that cci already manages under a different issue must never be
// re-imported: that would leave two metadata records for one session_id.
// The JSONL is present here, so auto-import would otherwise succeed.
func TestRunDuplicate_UUIDManagedElsewhereIsNotReimported(t *testing.T) {
	app, stdout, stderr := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024
	app.Config.ScanHeadLines = 10

	const sid = "deadbeef-1111-2222-3333-444444444444"
	store := app.store()
	store.EnsureIssueDir("", "100", "Issue 100")
	store.EnsureIssueDir("", "200", "Issue 200")
	store.WriteSessionMeta("", "200", "elsewhere", SessionMeta{
		Title: "elsewhere", Summary: "the real record", SessionID: sid, CreatedAt: "2026-03-05T10:00:00Z",
	})
	if err := os.WriteFile(filepath.Join(sessionDir, sid+".jsonl"),
		[]byte(`{"sessionId":"`+sid+`","uuid":"u1"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code := app.runDuplicate(context.Background(), []string{"deadbeef", "fork", "--issue", "100"})
	if code != 1 {
		t.Fatalf("expected exit 1, got %d (stdout=%s)", code, stdout.String())
	}
	if !strings.Contains(stderr.String(), "already managed as elsewhere (issue 200)") {
		t.Errorf("stderr should point at the existing record: %q", stderr.String())
	}

	// No shadow record and no fork anywhere.
	sessions, err := store.ListSessions("", "100")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 0 {
		t.Errorf("issue 100 should still be empty, got %+v", sessions)
	}
	if store.SessionExists("", "200", "fork") {
		t.Error("nothing should have been forked")
	}
}

// Duplicating it under its own issue still works.
func TestRunDuplicate_UUIDInItsOwnIssue(t *testing.T) {
	app, _, stderr := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024
	app.Config.ScanHeadLines = 10

	const sid = "deadbeef-1111-2222-3333-444444444444"
	store := app.store()
	store.EnsureIssueDir("", "200", "Issue 200")
	store.WriteSessionMeta("", "200", "elsewhere", SessionMeta{
		Title: "elsewhere", Summary: "the real record", SessionID: sid, CreatedAt: "2026-03-05T10:00:00Z",
	})
	if err := os.WriteFile(filepath.Join(sessionDir, sid+".jsonl"),
		[]byte(`{"sessionId":"`+sid+`","uuid":"u1"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if code := app.runDuplicate(context.Background(), []string{"deadbeef", "fork", "--issue", "200"}); code != 0 {
		t.Fatalf("duplicate returned %d, stderr=%s", code, stderr.String())
	}
	meta, err := store.ReadSessionMeta("", "200", "fork")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Summary != "the real record" {
		t.Errorf("the fork should inherit the base summary, got %q", meta.Summary)
	}
}

// A title set explicitly stays put across a rename, even when it happens to
// equal the old alias.
func TestRunMv_PinnedTitleDoesNotFollowAlias(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "foo", SessionMeta{
		Title: "foo", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z",
	})

	// Deliberately pin the title to the same text as the alias.
	if code := app.runSet(context.Background(), []string{"foo", "--issue", "42", "--title", "foo"}); code != 0 {
		t.Fatal("set --title failed")
	}
	if code := app.runMv(context.Background(), []string{"foo", "bar", "--issue", "42"}); code != 0 {
		t.Fatal("mv failed")
	}
	meta, err := store.ReadSessionMeta("", "42", "bar")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Title != "foo" {
		t.Errorf("Title=%q, want the pinned title %q", meta.Title, "foo")
	}
}

// An unpinned title still follows the alias.
func TestRunMv_UnpinnedTitleFollowsAlias(t *testing.T) {
	app, _, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Issue")
	store.WriteSessionMeta("", "42", "foo", SessionMeta{
		Title: "foo", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runMv(context.Background(), []string{"foo", "bar", "--issue", "42"}); code != 0 {
		t.Fatal("mv failed")
	}
	meta, _ := store.ReadSessionMeta("", "42", "bar")
	if meta.Title != "bar" {
		t.Errorf("Title=%q, want %q", meta.Title, "bar")
	}
}

// Every command reports a missing target the same way.
func TestResolveTarget_MissingAliasIsReportedUniformly(t *testing.T) {
	app, _, _ := testApp(t)
	app.store().EnsureIssueDir("", "42", "Issue")

	if _, _, _, err := app.resolveTarget("typo", "42", ""); err == nil {
		t.Fatal("expected an error")
	} else if !strings.Contains(err.Error(), "session not found: typo (issue 42)") {
		t.Errorf("err=%q", err)
	}
}

func TestRunMv_MissingSourceMessage(t *testing.T) {
	app, _, stderr := testApp(t)
	app.store().EnsureIssueDir("", "42", "Issue")

	if code := app.runMv(context.Background(), []string{"typo", "bar", "--issue", "42"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session not found: typo (issue 42)") {
		t.Errorf("stderr should not expose an internal read error: %q", stderr.String())
	}
	if strings.Contains(stderr.String(), "read session meta") {
		t.Errorf("internal error leaked: %q", stderr.String())
	}
}

func TestRunRm_MissingAliasMessage(t *testing.T) {
	app, _, stderr := testApp(t)
	app.store().EnsureIssueDir("", "42", "Issue")

	if code := app.runRm(context.Background(), []string{"typo", "--issue", "42"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "session not found: typo (issue 42)") {
		t.Errorf("stderr=%q", stderr.String())
	}
}

// A subcommand that defines its own -v must keep it instead of panicking.
func TestParseFlags_DoesNotClobberASubcommandFlag(t *testing.T) {
	app, _, _ := testApp(t)
	fs := flag.NewFlagSet("custom", flag.ContinueOnError)
	fs.SetOutput(app.Stderr)
	own := fs.String("v", "", "a subcommand's own -v")

	if err := app.parseFlags(fs, []string{"-v", "value"}); err != nil {
		t.Fatal(err)
	}
	if *own != "value" {
		t.Errorf("own -v = %q, want %q", *own, "value")
	}
	if app.Verbose {
		t.Error("the subcommand's own -v must not enable verbose mode")
	}
}

// A closed stdin means nobody answered the prompt: that is a failure, not a
// cancel the user chose.
func TestRunDuplicate_ConflictWithClosedStdinFails(t *testing.T) {
	app, stdout, stderr := testApp(t)
	app.Stdin = stdinFile(t, "") // already at EOF, like < /dev/null
	store := setupDuplicate(t, app)
	store.WriteSessionMeta("", "42", "gamma", SessionMeta{
		Title: "gamma", SessionID: "sid-gamma", CreatedAt: "2026-03-05T11:00:00Z",
	})

	code := app.runDuplicate(context.Background(), []string{"base", "gamma", "--issue", "42"})
	if code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if strings.Contains(stdout.String(), "cancelled") {
		t.Error("an unanswered prompt must not be reported as a cancel")
	}
	if !strings.Contains(stderr.String(), "--replace, --keep-both or --cancel") {
		t.Errorf("stderr should say how to choose non-interactively: %q", stderr.String())
	}
	// The existing session must be untouched.
	meta, err := store.ReadSessionMeta("", "42", "gamma")
	if err != nil {
		t.Fatal(err)
	}
	if meta.SessionID != "sid-gamma" {
		t.Errorf("gamma was replaced: %+v", meta)
	}
}

// An I/O failure while resolving must not be read as "cci does not manage this
// session" and trigger an auto-import.
func TestRunDuplicate_LookupErrorDoesNotAutoImport(t *testing.T) {
	app, _, stderr := testApp(t)
	app.Config.SessionLogRoots = []string{t.TempDir()}

	// A plain file where the issue directory belongs makes the issue-scoped
	// lookup fail with ENOTDIR rather than "not found".
	if err := os.WriteFile(filepath.Join(app.BaseDir, "42"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}

	code := app.runDuplicate(context.Background(), []string{"deadbeef-1111-2222-3333-444444444444", "fork", "--issue", "42"})
	if code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if strings.Contains(stderr.String(), "auto-importing") {
		t.Errorf("a lookup failure must not be treated as unmanaged: %q", stderr.String())
	}
	if strings.Contains(stderr.String(), "not managed by cci") {
		t.Errorf("an I/O failure must not be reported as unmanaged: %q", stderr.String())
	}
}

// The hint echoes the --issue value as typed, project qualifier included.
func TestRunMv_ConflictHintKeepsProjectQualifier(t *testing.T) {
	app, _, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("proj", "42", "Issue")
	store.WriteSessionMeta("proj", "42", "alpha", SessionMeta{
		Title: "alpha", SessionID: "sid-a", CreatedAt: "2026-03-05T10:00:00Z",
	})
	store.WriteSessionMeta("proj", "42", "beta", SessionMeta{
		Title: "beta", SessionID: "sid-b", CreatedAt: "2026-03-05T10:00:00Z",
	})

	if code := app.runMv(context.Background(), []string{"alpha", "beta", "--issue", "proj/42"}); code != 1 {
		t.Fatalf("expected exit 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "cci rm beta --issue proj/42") {
		t.Errorf("hint dropped the project qualifier: %q", stderr.String())
	}
}
