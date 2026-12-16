package cci

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

const summaryWarning = "warning: the first line of the summary is not in the form"

func TestWarnSummaryFormat(t *testing.T) {
	tests := []struct {
		summary string
		warn    bool
	}{
		{"", false},
		{"[working] porting the parser", false},
		{"[review]", false},
		{"  [done] merged upstream\nmore detail", false},
		{"[blocked waiting on API] x", false},
		{"porting the parser", true},
		{"[working porting the parser", true},
		{"note\n[working] second line does not count", true},
		{"\n[working] leading blank line", true},
	}
	for _, tt := range tests {
		app, _, stderr := testApp(t)
		app.warnSummaryFormat(tt.summary)
		if got := strings.Contains(stderr.String(), summaryWarning); got != tt.warn {
			t.Errorf("summary %q: warned=%v, want %v (stderr=%q)", tt.summary, got, tt.warn, stderr.String())
		}
	}
}

func TestRunSet_WarnsOnSummaryWithoutStatus(t *testing.T) {
	app, _, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "fmt-1", "Issue")
	store.WriteSessionMeta("", "fmt-1", "s", SessionMeta{Title: "s", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z"})

	code := app.runSet(context.Background(), []string{"s", "--issue", "fmt-1", "--summary", "no status here"})
	if code != 0 {
		t.Fatalf("set should still succeed, got %d", code)
	}
	if !strings.Contains(stderr.String(), summaryWarning) {
		t.Errorf("expected warning, got: %q", stderr.String())
	}
	if meta, _ := store.ReadSessionMeta("", "fmt-1", "s"); meta.Summary != "no status here" {
		t.Errorf("summary should be stored anyway, got %q", meta.Summary)
	}
}

func TestRunSet_NoWarningForStatusLineOrClear(t *testing.T) {
	for _, summary := range []string{"[working] repro of the flaky test", ""} {
		app, _, stderr := testApp(t)
		store := app.store()
		store.EnsureIssueDir("", "fmt-1", "Issue")
		store.WriteSessionMeta("", "fmt-1", "s", SessionMeta{Title: "s", Summary: "old", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z"})

		if code := app.runSet(context.Background(), []string{"s", "--issue", "fmt-1", "--summary", summary}); code != 0 {
			t.Fatalf("set returned %d", code)
		}
		if strings.Contains(stderr.String(), "warning") {
			t.Errorf("summary %q: unexpected warning: %q", summary, stderr.String())
		}
	}
}

func TestRunSet_TitleOnlyDoesNotWarn(t *testing.T) {
	app, _, stderr := testApp(t)
	store := app.store()
	store.EnsureIssueDir("", "fmt-1", "Issue")
	store.WriteSessionMeta("", "fmt-1", "s", SessionMeta{Title: "s", Summary: "legacy summary", SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z"})

	if code := app.runSet(context.Background(), []string{"s", "--issue", "fmt-1", "--title", "T"}); code != 0 {
		t.Fatalf("set returned %d", code)
	}
	if strings.Contains(stderr.String(), "warning") {
		t.Errorf("unexpected warning: %q", stderr.String())
	}
}

// --append judges the first line of the combined summary, not the new text.
func TestRunSet_AppendJudgesCombinedFirstLine(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		appended string
		warn     bool
	}{
		{"status line kept", "[working] step 1", "step 2 done", false},
		{"status only in appended text", "step 1", "[done] step 2", true},
		{"empty existing", "", "[review] ready", false},
		{"empty existing, no status", "", "ready", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, _, stderr := testApp(t)
			store := app.store()
			store.EnsureIssueDir("", "fmt-1", "Issue")
			store.WriteSessionMeta("", "fmt-1", "s", SessionMeta{Title: "s", Summary: tt.existing, SessionID: "sid", CreatedAt: "2026-03-05T10:00:00Z"})

			code := app.runSet(context.Background(), []string{"s", "--issue", "fmt-1", "--summary", tt.appended, "--append"})
			if code != 0 {
				t.Fatalf("set returned %d", code)
			}
			if got := strings.Contains(stderr.String(), summaryWarning); got != tt.warn {
				t.Errorf("warned=%v, want %v (stderr=%q)", got, tt.warn, stderr.String())
			}
		})
	}
}

func TestRunCreate_WarnsOnSummaryWithoutStatus(t *testing.T) {
	origExec := ExecCommandContext
	defer func() { ExecCommandContext = origExec }()
	ExecCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "true")
	}

	for _, tt := range []struct {
		summary string
		warn    bool
	}{
		{"port the parser", true},
		{"[working] port the parser", false},
	} {
		app, _, stderr := testApp(t)
		if code := app.Run(context.Background(), []string{"new", "fmt-1", "s", "--summary", tt.summary}); code != 0 {
			t.Fatalf("new returned %d", code)
		}
		if got := strings.Contains(stderr.String(), summaryWarning); got != tt.warn {
			t.Errorf("summary %q: warned=%v, want %v (stderr=%q)", tt.summary, got, tt.warn, stderr.String())
		}
	}
}

func TestRunImport_WarnsOnSummaryWithoutStatus(t *testing.T) {
	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	app, stderr := importTestApp(t, sid)

	if code := app.runImport(context.Background(), []string{"--issue", "fmt-1", sid, "--summary", "imported"}); code != 0 {
		t.Fatalf("runImport returned %d", code)
	}
	if !strings.Contains(stderr.String(), summaryWarning) {
		t.Errorf("expected warning, got: %q", stderr.String())
	}
}

func TestRunDuplicate_WarnsOnlyForGivenSummary(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		warn bool
	}{
		{"explicit summary without status", []string{"--summary", "fork"}, true},
		{"explicit status summary", []string{"--summary", "[working] fork"}, false},
		{"inherited summary is not checked", nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, _, stderr := testApp(t)
			store := setupDuplicate(t, app)
			store.UpdateSessionMeta("", "42", "base", SessionUpdate{Summary: ptr("legacy summary")})

			args := append([]string{"base", "fork", "--issue", "42"}, tt.args...)
			if code := app.runDuplicate(context.Background(), args); code != 0 {
				t.Fatalf("duplicate returned %d: %s", code, stderr.String())
			}
			if got := strings.Contains(stderr.String(), summaryWarning); got != tt.warn {
				t.Errorf("warned=%v, want %v (stderr=%q)", got, tt.warn, stderr.String())
			}
		})
	}
}

func ptr(s string) *string { return &s }
