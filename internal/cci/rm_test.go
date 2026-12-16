package cci

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRm_LastSessionRemovesIssueDir(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "rm-last", "Issue")
	store.WriteSessionMeta("", "rm-last", "only", SessionMeta{Title: "only", SessionID: "sid-1", CreatedAt: "2026-03-06T12:00:00Z"})

	if code := app.runRm(context.Background(), []string{"--issue", "rm-last", "only"}); code != 0 {
		t.Fatalf("runRm returned %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "removed: only") || !strings.Contains(out, "removed issue: rm-last") {
		t.Errorf("unexpected output: %s", out)
	}
	if _, err := os.Stat(store.IssueDir("", "rm-last")); !os.IsNotExist(err) {
		t.Errorf("issue directory should be removed, stat err=%v", err)
	}
}

func TestRunRm_KeepsIssueDirWhileSessionsRemain(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "rm-keep", "Issue")
	store.WriteSessionMeta("", "rm-keep", "a", SessionMeta{Title: "a", SessionID: "sid-a", CreatedAt: "2026-03-06T12:00:00Z"})
	store.WriteSessionMeta("", "rm-keep", "b", SessionMeta{Title: "b", SessionID: "sid-b", CreatedAt: "2026-03-06T12:01:00Z"})

	if code := app.runRm(context.Background(), []string{"--issue", "rm-keep", "a"}); code != 0 {
		t.Fatalf("runRm returned %d", code)
	}
	if strings.Contains(stdout.String(), "removed issue") {
		t.Errorf("issue should be kept: %s", stdout.String())
	}
	if !store.SessionExists("", "rm-keep", "b") {
		t.Error("remaining session should be untouched")
	}
}

// Removing every session of an issue in one call removes the issue once.
func TestRunRm_MultipleTargetsRemoveIssueAfterLast(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "rm-multi", "Issue")
	store.WriteSessionMeta("", "rm-multi", "a", SessionMeta{Title: "a", SessionID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", CreatedAt: "2026-03-06T12:00:00Z"})
	store.WriteSessionMeta("", "rm-multi", "b", SessionMeta{Title: "b", SessionID: "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", CreatedAt: "2026-03-06T12:01:00Z"})

	code := app.runRm(context.Background(), []string{"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"})
	if code != 0 {
		t.Fatalf("runRm returned %d", code)
	}
	out := stdout.String()
	if n := strings.Count(out, "removed issue: rm-multi"); n != 1 {
		t.Errorf("expected one 'removed issue' line, got %d: %s", n, out)
	}
	if !strings.HasSuffix(out, "removed issue: rm-multi\n") {
		t.Errorf("issue should be removed after the last session: %s", out)
	}
}

// A file that is not a readable session keeps the issue directory.
func TestRunRm_KeepsIssueDirWithOtherFiles(t *testing.T) {
	app, stdout, _ := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "rm-other", "Issue")
	store.WriteSessionMeta("", "rm-other", "only", SessionMeta{Title: "only", SessionID: "sid-1", CreatedAt: "2026-03-06T12:00:00Z"})
	if err := os.WriteFile(filepath.Join(store.IssueDir("", "rm-other"), "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if code := app.runRm(context.Background(), []string{"--issue", "rm-other", "only"}); code != 0 {
		t.Fatalf("runRm returned %d", code)
	}
	if strings.Contains(stdout.String(), "removed issue") {
		t.Errorf("issue dir with other files should be kept: %s", stdout.String())
	}
	if _, err := os.Stat(store.IssueDir("", "rm-other")); err != nil {
		t.Errorf("issue directory should remain: %v", err)
	}
}

func TestRunRm_ByIssue_EmptyIssueDirIsRemoved(t *testing.T) {
	app, stdout, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "rm-empty", "Issue")

	code := app.runRm(context.Background(), []string{"--issue", "rm-empty"})
	if code != 0 {
		t.Fatalf("runRm returned %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "removed issue: rm-empty") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
	if _, err := os.Stat(store.IssueDir("", "rm-empty")); !os.IsNotExist(err) {
		t.Errorf("issue directory should be removed, stat err=%v", err)
	}
}

func TestRemoveIssueDirIfEmpty_MissingDir(t *testing.T) {
	app, _, _ := testApp(t)
	removed, err := app.store().RemoveIssueDirIfEmpty("", "nope")
	if err != nil || removed {
		t.Errorf("removed=%v err=%v, want false, nil", removed, err)
	}
}
