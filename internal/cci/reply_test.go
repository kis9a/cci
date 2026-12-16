package cci

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const replySID = "a1b2c3d4-e5f6-7890-abcd-ef1234567890"

// assistantLine builds a JSONL assistant record whose content holds the given blocks.
func assistantLine(blocks ...map[string]any) map[string]any {
	return map[string]any{
		"type":      "assistant",
		"sessionId": replySID,
		"message":   map[string]any{"role": "assistant", "content": blocks},
	}
}

func textBlock(s string) map[string]any { return map[string]any{"type": "text", "text": s} }

func toolBlock() map[string]any {
	return map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{}}
}

func userLine(s string) map[string]any {
	return map[string]any{
		"type":      "user",
		"sessionId": replySID,
		"message":   map[string]any{"role": "user", "content": s},
	}
}

// writeRawJSONL writes lines verbatim, so tests can include broken JSON.
func writeRawJSONL(t *testing.T, path string, lines []string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// replyApp sets up a session "worker" in issue 42 whose JSONL log has lines.
func replyApp(t *testing.T, lines []string) *App {
	t.Helper()
	app, _, _ := testApp(t)
	sessionDir := t.TempDir()
	app.Config.SessionLogRoots = []string{sessionDir}
	app.Config.SessionIDKey = "sessionId"
	app.Config.MaxLineSizeBytes = 1024

	store := app.store()
	if err := store.EnsureIssueDir("", "42", "Reply Test"); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteSessionMeta("", "42", "worker", SessionMeta{
		Title: "worker", SessionID: replySID, CreatedAt: "2026-03-06T12:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	writeRawJSONL(t, filepath.Join(sessionDir, replySID+".jsonl"), lines)
	return app
}

func TestRunReply(t *testing.T) {
	first := mustJSON(t, assistantLine(textBlock("Looking into it.")))
	tool := mustJSON(t, assistantLine(toolBlock()))
	final := mustJSON(t, assistantLine(textBlock("Done: "), toolBlock(), textBlock("all tests pass.")))
	thinkingOnly := mustJSON(t, assistantLine(map[string]any{"type": "thinking", "thinking": "hmm"}))
	blank := mustJSON(t, assistantLine(textBlock("  \n")))
	stringContent := mustJSON(t, map[string]any{"type": "assistant", "message": map[string]any{"content": "plain string"}})
	user := mustJSON(t, userLine("please fix it"))
	huge := mustJSON(t, assistantLine(textBlock(strings.Repeat("x", 4096))))

	tests := []struct {
		name       string
		lines      []string
		args       []string
		wantCode   int
		wantStdout string // exact, when wantJSON is nil
		wantJSON   *replyJSON
		wantStderr string
	}{
		{
			name:       "last reply by UUID",
			lines:      []string{user, first, tool, final, thinkingOnly, blank},
			args:       []string{"a1b2c3d4"},
			wantStdout: "Done: all tests pass.\n",
		},
		{
			name:       "last reply by alias with --issue",
			lines:      []string{user, first, final},
			args:       []string{"worker", "--issue", "42"},
			wantStdout: "Done: all tests pass.\n",
		},
		{
			name:       "--all prints every reply in order with separators",
			lines:      []string{first, user, tool, final},
			args:       []string{"worker", "--issue", "42", "--all"},
			wantStdout: "----- [1/2] -----\nLooking into it.\n\n----- [2/2] -----\nDone: all tests pass.\n",
		},
		{
			name:     "--json",
			lines:    []string{first, final},
			args:     []string{"--json", "a1b2c3d4"},
			wantJSON: &replyJSON{SessionID: replySID, Alias: "worker", Text: "Done: all tests pass."},
		},
		{
			name:  "--json --all includes every reply",
			lines: []string{first, final},
			args:  []string{"a1b2c3d4", "--json", "--all"},
			wantJSON: &replyJSON{SessionID: replySID, Alias: "worker", Text: "Done: all tests pass.",
				Texts: []string{"Looking into it.", "Done: all tests pass."}},
		},
		{
			name:       "broken and oversized lines are skipped",
			lines:      []string{first, `{"type":"assistant","message":`, "not json", huge, final, `{"type":`},
			args:       []string{"a1b2c3d4"},
			wantStdout: "Done: all tests pass.\n",
		},
		{
			name:       "no reply exits 1 with a hint",
			lines:      []string{user, tool, thinkingOnly, stringContent, "garbage"},
			args:       []string{"a1b2c3d4"},
			wantCode:   1,
			wantStderr: "no assistant reply found for worker",
		},
		{
			name:       "empty log exits 1",
			lines:      nil,
			args:       []string{"worker", "--issue", "42"},
			wantCode:   1,
			wantStderr: "no assistant reply found",
		},
		{
			name:       "alias without --issue is rejected",
			lines:      []string{final},
			args:       []string{"worker"},
			wantCode:   1,
			wantStderr: "--issue is required",
		},
		{
			name:       "unknown alias",
			lines:      []string{final},
			args:       []string{"nobody", "--issue", "42"},
			wantCode:   1,
			wantStderr: "session not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := replyApp(t, tt.lines)
			stdout, stderr := app.Stdout.(interface{ String() string }), app.Stderr.(interface{ String() string })

			code := app.Run(context.Background(), append([]string{"reply"}, tt.args...))
			if code != tt.wantCode {
				t.Fatalf("code=%d want %d (stderr: %s)", code, tt.wantCode, stderr.String())
			}
			if tt.wantStderr != "" && !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr=%q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
			if tt.wantCode != 0 {
				if stdout.String() != "" {
					t.Errorf("stdout should be empty on failure, got %q", stdout.String())
				}
				return
			}
			if tt.wantJSON != nil {
				var got replyJSON
				if err := json.Unmarshal([]byte(stdout.String()), &got); err != nil {
					t.Fatalf("invalid JSON %q: %v", stdout.String(), err)
				}
				if mustJSON(t, got) != mustJSON(t, *tt.wantJSON) {
					t.Errorf("json=%+v want %+v", got, *tt.wantJSON)
				}
				return
			}
			if stdout.String() != tt.wantStdout {
				t.Errorf("stdout=%q want %q", stdout.String(), tt.wantStdout)
			}
		})
	}
}

func TestExtractAssistantTexts_OversizedLineIsDrained(t *testing.T) {
	// A line far larger than both maxLineSize and the 64KB read buffer must be
	// skipped without disturbing the lines around it.
	huge := `{"type":"user","message":{"content":"` + strings.Repeat("y", 200*1024) + `"}}`
	input := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"before"}]}}`,
		huge,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"after"}]}}`,
	}, "\n") // no trailing newline: the last line ends at EOF

	texts, stats, err := ExtractAssistantTexts(strings.NewReader(input), 1024)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(texts, "|") != "before|after" {
		t.Errorf("texts=%q", texts)
	}
	if stats.Oversized != 1 || stats.ParseErrors != 0 {
		t.Errorf("stats=%+v", stats)
	}
}
