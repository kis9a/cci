package cci

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// importTestApp returns an app whose session log root holds one JSONL for sid.
func importTestApp(t *testing.T, sid string) (*App, *bytes.Buffer) {
	t.Helper()
	app, _, stderr := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024 * 1024
	writeTestJSONL(t, sessionDir, sid+".jsonl", []map[string]any{
		{"sessionId": sid, "uuid": "u1"},
	})
	return app, stderr
}

// gitRepo creates a git repository with one commit on branch "wt-branch".
func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "wt-branch"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func sameDir(t *testing.T, got, want string) bool {
	t.Helper()
	g, err1 := filepath.EvalSymlinks(got)
	w, err2 := filepath.EvalSymlinks(want)
	return err1 == nil && err2 == nil && g == w
}

func TestRunImport_CwdRecordsGivenDirectory(t *testing.T) {
	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	app, _ := importTestApp(t, sid)
	repo := gitRepo(t)

	code := app.runImport(context.Background(), []string{"--issue", "42", sid, "wt", "--cwd", repo})
	if code != 0 {
		t.Fatalf("runImport returned %d", code)
	}

	// The project is still inferred from where cci runs, not from --cwd.
	meta, err := app.store().ReadSessionMeta("", "42", "wt")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Cwd != repo {
		t.Errorf("Cwd=%q, want %q", meta.Cwd, repo)
	}
	if meta.Git == nil {
		t.Fatal("Git should be detected from --cwd")
	}
	if !sameDir(t, meta.Git.Root, repo) {
		t.Errorf("Git.Root=%q, want %q", meta.Git.Root, repo)
	}
	if meta.Git.Branch != "wt-branch" {
		t.Errorf("Git.Branch=%q, want wt-branch", meta.Git.Branch)
	}
}

func TestRunImport_CwdRelativeIsMadeAbsolute(t *testing.T) {
	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	app, _ := importTestApp(t, sid)
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(parent)

	code := app.runImport(context.Background(), []string{"--issue", "42", sid, "rel", "--cwd", "wt"})
	if code != 0 {
		t.Fatalf("runImport returned %d", code)
	}
	meta, err := app.store().ReadSessionMeta("", "42", "rel")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(meta.Cwd) {
		t.Errorf("Cwd=%q should be absolute", meta.Cwd)
	}
	if !sameDir(t, meta.Cwd, filepath.Join(parent, "wt")) {
		t.Errorf("Cwd=%q, want %q", meta.Cwd, filepath.Join(parent, "wt"))
	}
}

func TestRunImport_CwdMissingDirectoryIsAnError(t *testing.T) {
	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	app, stderr := importTestApp(t, sid)
	missing := filepath.Join(t.TempDir(), "nope")

	code := app.runImport(context.Background(), []string{"--issue", "42", sid, "--cwd", missing})
	if code != 1 {
		t.Fatalf("expected 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "does not exist") {
		t.Errorf("expected missing directory error, got: %s", stderr.String())
	}
	if sessions, _ := app.store().ListSessions("", "42"); len(sessions) != 0 {
		t.Errorf("nothing should be imported, got %d sessions", len(sessions))
	}
}

func TestRunImport_CwdFileIsAnError(t *testing.T) {
	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	app, stderr := importTestApp(t, sid)
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if code := app.runImport(context.Background(), []string{"--issue", "42", sid, "--cwd", file}); code != 1 {
		t.Fatalf("expected 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "not a directory") {
		t.Errorf("expected not a directory error, got: %s", stderr.String())
	}
}

func TestRunImport_WithoutCwdUsesWorkingDirectory(t *testing.T) {
	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	app, _ := importTestApp(t, sid)
	dir := t.TempDir()
	t.Chdir(dir)

	if code := app.runImport(context.Background(), []string{"--issue", "42", sid, "here"}); code != 0 {
		t.Fatalf("runImport returned %d", code)
	}
	meta, err := app.store().ReadSessionMeta("", "42", "here")
	if err != nil {
		t.Fatal(err)
	}
	if !sameDir(t, meta.Cwd, dir) {
		t.Errorf("Cwd=%q, want %q", meta.Cwd, dir)
	}
}
