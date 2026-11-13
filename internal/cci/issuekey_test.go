package cci

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateIssueKey(t *testing.T) {
	valid := []string{"1", "32414", "refactor-auth", "spike_2026.11", "A", "v1.2.3", strings.Repeat("a", 128)}
	for _, k := range valid {
		if err := ValidateIssueKey(k); err != nil {
			t.Errorf("ValidateIssueKey(%q) = %v, want nil", k, err)
		}
	}
	invalid := []string{"", ".", "..", "../x", "a/b", ".hidden", "-flag", "_x", "has space", "日本語", "a\\b", strings.Repeat("a", 129)}
	for _, k := range invalid {
		if err := ValidateIssueKey(k); !errors.Is(err, ErrInvalidIssueKey) {
			t.Errorf("ValidateIssueKey(%q) = %v, want ErrInvalidIssueKey", k, err)
		}
	}
}

func TestEnsureIssueDir_RejectsInvalidKey(t *testing.T) {
	store := &MetadataStore{BaseDir: t.TempDir(), Now: fixedNow}
	if err := store.EnsureIssueDir("p", "../escape", ""); !errors.Is(err, ErrInvalidIssueKey) {
		t.Fatalf("expected ErrInvalidIssueKey, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.BaseDir, "escape")); !os.IsNotExist(err) {
		t.Errorf("directory must not be created outside the project dir")
	}
}

func TestRunCreate_FreeFormKey(t *testing.T) {
	app, stdout, stderr := testApp(t)
	origExec := ExecCommandContext
	defer func() { ExecCommandContext = origExec }()
	ExecCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "true")
	}

	if code := app.runCreate(context.Background(), []string{"refactor-auth", "main"}); code != 0 {
		t.Fatalf("runCreate returned %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "created: /refactor-auth/main") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
	if !app.store().SessionExists("", "refactor-auth", "main") {
		t.Fatal("session should exist under the free-form key")
	}

	stdout.Reset()
	if code := app.runShow(context.Background(), []string{"main", "--issue", "refactor-auth"}); code != 0 {
		t.Fatalf("runShow returned %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Title:      main") {
		t.Errorf("unexpected show output: %s", stdout.String())
	}
}

func TestRunCreate_RejectsInvalidKey(t *testing.T) {
	app, _, stderr := testApp(t)
	for _, key := range []string{"..", "../x", "a/b", ".hidden"} {
		stderr.Reset()
		if code := app.runCreate(context.Background(), []string{key, "main"}); code != 1 {
			t.Errorf("runCreate(%q) returned %d, want 1", key, code)
		}
		if !strings.Contains(stderr.String(), "invalid issue key") {
			t.Errorf("runCreate(%q): unexpected stderr: %s", key, stderr.String())
		}
	}
	entries, _ := os.ReadDir(app.BaseDir)
	if len(entries) != 0 {
		t.Errorf("nothing should be created, found %d entries", len(entries))
	}
}

func TestRunRm_ByIssue_RejectsTraversal(t *testing.T) {
	app, _, stderr := testApp(t)
	// A sibling that "rm --issue .." would have wiped via RemoveAll.
	sentinel := filepath.Join(app.BaseDir, "keep")
	if err := os.MkdirAll(sentinel, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"..", "proj/.."} {
		if code := app.runRm(context.Background(), []string{"--issue", key}); code != 1 {
			t.Errorf("runRm --issue %q returned %d, want 1", key, code)
		}
	}
	if !strings.Contains(stderr.String(), "invalid issue key") {
		t.Errorf("unexpected stderr: %s", stderr.String())
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Errorf("sentinel dir must survive: %v", err)
	}
}

func TestFetchIssueTitle_SkipsGhForFreeFormKey(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "called")
	script := "#!/bin/sh\necho \"$3\" >> " + marker + "\necho 'Issue Title'\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	if got := FetchIssueTitleContext(context.Background(), "refactor-auth"); got != "" {
		t.Errorf("free-form key: got title %q, want empty", got)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("gh must not be called for a free-form key")
	}
	if got := FetchIssueTitleContext(context.Background(), "42"); got != "Issue Title" {
		t.Errorf("numeric key: got %q, want %q", got, "Issue Title")
	}
}

func TestRunList_FilterByIssue(t *testing.T) {
	app, stdout, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "42", "Numbered")
	store.WriteSessionMeta("", "42", "a", SessionMeta{Title: "a", SessionID: "11111111-0000-0000-0000-000000000000", CreatedAt: "2026-03-01T00:00:00Z"})
	store.EnsureIssueDir("", "refactor-auth", "")
	store.WriteSessionMeta("", "refactor-auth", "b", SessionMeta{Title: "b", SessionID: "22222222-0000-0000-0000-000000000000", CreatedAt: "2026-03-02T00:00:00Z"})

	if code := app.runList(context.Background(), []string{"refactor-auth"}); code != 0 {
		t.Fatalf("runList returned %d: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "refactor-auth") || !strings.Contains(out, "  22222222  b") {
		t.Errorf("filtered issue missing:\n%s", out)
	}
	if strings.Contains(out, "42") || strings.Contains(out, "11111111") {
		t.Errorf("other issues must be filtered out:\n%s", out)
	}

	stdout.Reset()
	if code := app.runList(context.Background(), []string{"missing"}); code != 1 {
		t.Errorf("unknown issue: got %d, want 1", code)
	}
	if code := app.runList(context.Background(), []string{".."}); code != 1 {
		t.Errorf("invalid key: got %d, want 1", code)
	}
}
