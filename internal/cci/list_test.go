package cci

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// listFixture creates two issues in the root project and one in "proj":
//
//	42  "Issue 42"  sessions: worker (titled "UI rework"), base
//	7   "Issue 7"   sessions: solo
//	proj/99         sessions: other
//	proj2/5         sessions: p2
//
// --all walks project directories only, so it sees proj/99 and proj2/5.
func listFixture(t *testing.T, app *App) {
	t.Helper()
	store := app.store()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.EnsureIssueDir("", "42", "Issue 42"))
	must(store.WriteSessionMeta("", "42", "worker", SessionMeta{
		Title: "UI rework", TitlePinned: true, Summary: "first\nsecond",
		SessionID: "9c0d1e2f-0000-4000-8000-000000000001", CreatedAt: "2026-03-05T10:00:00Z",
		UpdatedAt: "2026-03-06T10:00:00Z", Cwd: "/work/ui",
		Git:    &GitInfo{Root: "/work", Branch: "feat/ui", Commit: "abc123"},
		Parent: &ParentInfo{SessionAlias: "base", SessionID: "11111111-0000-4000-8000-000000000002", ForkedAt: "2026-03-05T09:00:00Z"},
	}))
	must(store.WriteSessionMeta("", "42", "base", SessionMeta{
		Title: "base", SessionID: "11111111-0000-4000-8000-000000000002", CreatedAt: "2026-03-04T10:00:00Z",
	}))
	must(store.EnsureIssueDir("", "7", "Issue 7"))
	must(store.WriteSessionMeta("", "7", "solo", SessionMeta{
		Title: "solo", SessionID: "22222222-0000-4000-8000-000000000003", CreatedAt: "2026-03-01T10:00:00Z",
	}))
	must(store.EnsureIssueDir("proj", "99", ""))
	must(store.WriteSessionMeta("proj", "99", "other", SessionMeta{
		Title: "other", SessionID: "33333333-0000-4000-8000-000000000004", CreatedAt: "2026-03-07T10:00:00Z",
	}))
	must(store.EnsureIssueDir("proj2", "5", "Issue 5"))
	must(store.WriteSessionMeta("proj2", "5", "p2", SessionMeta{
		Title: "p2", SessionID: "44444444-0000-4000-8000-000000000005", CreatedAt: "2026-03-02T10:00:00Z",
	}))
}

func decodeList(t *testing.T, out string) []listIssueJSON {
	t.Helper()
	var got []listIssueJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	return got
}

func issueKeys(items []listIssueJSON) []string {
	var keys []string
	for _, it := range items {
		k := it.Issue
		if it.Project != "" {
			k = it.Project + "/" + k
		}
		keys = append(keys, k)
	}
	return keys
}

func TestRunList_JSON_Scopes(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"default project", []string{"--json"}, []string{"42", "7"}},
		{"issue", []string{"42", "--json"}, []string{"42"}},
		{"project flag", []string{"--json", "--project", "proj"}, []string{"proj/99"}},
		{"project/issue", []string{"--json", "proj/99"}, []string{"proj/99"}},
		{"limit", []string{"--json", "--limit", "1"}, []string{"42"}},
		{"all", []string{"--json", "--all"}, []string{"proj/99", "proj2/5"}},
		{"all with issue", []string{"--json", "--all", "5"}, []string{"proj2/5"}},
		{"all with limit", []string{"--json", "--all", "--limit", "1"}, []string{"proj/99"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, stdout, stderr := testApp(t)
			listFixture(t, app)
			if code := app.runList(context.Background(), tt.args); code != 0 {
				t.Fatalf("runList returned %d: %s", code, stderr.String())
			}
			got := issueKeys(decodeList(t, stdout.String()))
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("issues = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRunList_JSON_Fields(t *testing.T) {
	app, stdout, stderr := testApp(t)
	listFixture(t, app)
	if code := app.runList(context.Background(), []string{"42", "--json"}); code != 0 {
		t.Fatalf("runList returned %d: %s", code, stderr.String())
	}
	got := decodeList(t, stdout.String())
	if len(got) != 1 || got[0].Issue != "42" || got[0].IssueTitle != "Issue 42" || got[0].Project != "" {
		t.Fatalf("unexpected issue: %+v", got)
	}
	if len(got[0].Sessions) != 2 {
		t.Fatalf("want 2 sessions, got %+v", got[0].Sessions)
	}
	s := got[0].Sessions[0]
	if s.Alias != "worker" || s.SessionID != "9c0d1e2f-0000-4000-8000-000000000001" ||
		s.Title != "UI rework" || s.Summary != "first\nsecond" ||
		s.CreatedAt != "2026-03-05T10:00:00Z" || s.UpdatedAt != "2026-03-06T10:00:00Z" || s.Cwd != "/work/ui" {
		t.Errorf("unexpected session: %+v", s)
	}
	if s.Git == nil || s.Git.Branch != "feat/ui" {
		t.Errorf("git = %+v", s.Git)
	}
	if s.Parent == nil || s.Parent.SessionAlias != "base" {
		t.Errorf("parent = %+v", s.Parent)
	}
	if s.Agent != nil {
		t.Errorf("agent should be absent without --agents: %+v", s.Agent)
	}
	// Keys are always present so consumers need no existence checks.
	var raw []map[string]any
	json.Unmarshal(stdout.Bytes(), &raw)
	base := raw[0]["sessions"].([]any)[1].(map[string]any)
	for _, k := range []string{"alias", "session_id", "title", "summary", "created_at", "updated_at", "cwd", "git", "parent"} {
		if _, ok := base[k]; !ok {
			t.Errorf("key %q missing: %v", k, base)
		}
	}
	if _, ok := base["agent"]; ok {
		t.Errorf("agent key should be omitted: %v", base)
	}
}

func TestRunList_JSON_Empty(t *testing.T) {
	for _, args := range [][]string{{"--json"}, {"--json", "--all"}} {
		app, stdout, stderr := testApp(t)
		if code := app.runList(context.Background(), args); code != 0 {
			t.Fatalf("%v: runList returned %d: %s", args, code, stderr.String())
		}
		if strings.TrimSpace(stdout.String()) != "[]" {
			t.Errorf("%v: want [], got %q", args, stdout.String())
		}
	}
}

func TestRunList_JSON_IssueNotFound(t *testing.T) {
	for _, args := range [][]string{{"--json", "404"}, {"--json", "--all", "404"}} {
		app, stdout, stderr := testApp(t)
		listFixture(t, app)
		if code := app.runList(context.Background(), args); code != 1 {
			t.Errorf("%v: want exit 1, got %d", args, code)
		}
		if !strings.Contains(stderr.String(), "issue not found: 404") {
			t.Errorf("%v: stderr = %q", args, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Errorf("%v: stdout should be empty, got %q", args, stdout.String())
		}
	}
}

func TestRunList_ShowsTitleWhenDifferentFromAlias(t *testing.T) {
	app, stdout, _ := testApp(t)
	listFixture(t, app)
	if code := app.runList(context.Background(), nil); code != 0 {
		t.Fatalf("runList returned %d", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "  9c0d1e2f  worker  — UI rework\n") {
		t.Errorf("titled session should show its title:\n%s", out)
	}
	if !strings.Contains(out, "  11111111  base\n") {
		t.Errorf("session whose title equals its alias should show the alias only:\n%s", out)
	}
}

const agentsFixture = `[
  {"id":"9c0d1e2f","sessionId":"9c0d1e2f-0000-4000-8000-000000000001","name":"worker-ui","kind":"background","state":"working","status":"busy","cwd":"/path/to/worktree","pid":1,"startedAt":1},
  {"sessionId":"22222222-0000-4000-8000-000000000003","name":"solo-tty","kind":"interactive","status":"idle","cwd":"/tmp/solo"},
  {"sessionId":"ffffffff-0000-4000-8000-00000000000f","name":"unrelated","kind":"background","state":"done"}
]`

func TestRunList_Agents(t *testing.T) {
	app, stdout, stderr := testApp(t)
	listFixture(t, app)
	called := 0
	app.agentsFunc = func(context.Context) ([]byte, error) {
		called++
		return []byte(agentsFixture), nil
	}
	if code := app.runList(context.Background(), []string{"--agents"}); code != 0 {
		t.Fatalf("runList returned %d: %s", code, stderr.String())
	}
	if called != 1 {
		t.Errorf("agentsFunc called %d times", called)
	}
	out := stdout.String()
	for _, want := range []string{
		"  9c0d1e2f  worker  — UI rework  [bg working busy] /path/to/worktree\n",
		"  22222222  solo  [interactive idle] /tmp/solo\n",
		"  11111111  base\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "unrelated") {
		t.Errorf("agent without a cci session should not be listed:\n%s", out)
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %s", stderr.String())
	}
}

func TestRunList_AgentsNotRunWithoutFlag(t *testing.T) {
	app, _, _ := testApp(t)
	listFixture(t, app)
	app.agentsFunc = func(context.Context) ([]byte, error) {
		t.Error("agentsFunc should not be called without --agents")
		return nil, nil
	}
	app.runList(context.Background(), nil)
	app.runList(context.Background(), []string{"--json"})
}

func TestRunList_AgentsJSON(t *testing.T) {
	app, stdout, stderr := testApp(t)
	listFixture(t, app)
	app.agentsFunc = func(context.Context) ([]byte, error) { return []byte(agentsFixture), nil }
	if code := app.runList(context.Background(), []string{"--json", "--agents", "42"}); code != 0 {
		t.Fatalf("runList returned %d: %s", code, stderr.String())
	}
	got := decodeList(t, stdout.String())
	ss := got[0].Sessions
	if ss[0].Agent == nil {
		t.Fatalf("worker should carry its agent: %+v", ss[0])
	}
	want := listAgentJSON{Name: "worker-ui", Kind: "background", State: "working", Status: "busy", Cwd: "/path/to/worktree"}
	if *ss[0].Agent != want {
		t.Errorf("agent = %+v, want %+v", *ss[0].Agent, want)
	}
	if ss[1].Agent != nil {
		t.Errorf("base has no agent: %+v", ss[1].Agent)
	}
}

func TestRunList_AgentsFailureFallsBack(t *testing.T) {
	failures := map[string]func(context.Context) ([]byte, error){
		"exec error": func(context.Context) ([]byte, error) {
			return nil, errors.New(`exec: "claude": executable file not found in $PATH`)
		},
		"bad json": func(context.Context) ([]byte, error) { return []byte("not json"), nil },
	}
	for name, fn := range failures {
		t.Run(name, func(t *testing.T) {
			app, stdout, stderr := testApp(t)
			listFixture(t, app)
			app.agentsFunc = fn
			if code := app.runList(context.Background(), []string{"--agents"}); code != 0 {
				t.Fatalf("runList returned %d", code)
			}
			if !strings.Contains(stderr.String(), "WARNING: cannot list claude agents") {
				t.Errorf("want warning on stderr, got %q", stderr.String())
			}
			if !strings.Contains(stdout.String(), "  9c0d1e2f  worker  — UI rework\n") {
				t.Errorf("normal list should still print:\n%s", stdout.String())
			}

			stdout.Reset()
			stderr.Reset()
			if code := app.runList(context.Background(), []string{"--agents", "--json"}); code != 0 {
				t.Fatalf("runList --json returned %d", code)
			}
			for _, it := range decodeList(t, stdout.String()) {
				for _, s := range it.Sessions {
					if s.Agent != nil {
						t.Errorf("no agent expected on failure: %+v", s)
					}
				}
			}
			if stderr.Len() == 0 {
				t.Error("want warning on stderr with --json")
			}
		})
	}
}

func TestAgentLabel(t *testing.T) {
	tests := []struct {
		ag   AgentInfo
		want string
	}{
		{AgentInfo{Kind: "background", State: "working", Cwd: "/w"}, "[bg working] /w"},
		{AgentInfo{Kind: "background", State: "idle", Status: "idle"}, "[bg idle]"},
		{AgentInfo{Kind: "interactive", Status: "idle", Cwd: "/x"}, "[interactive idle] /x"},
	}
	for _, tt := range tests {
		if got := agentLabel(tt.ag); got != tt.want {
			t.Errorf("agentLabel(%+v) = %q, want %q", tt.ag, got, tt.want)
		}
	}
}
