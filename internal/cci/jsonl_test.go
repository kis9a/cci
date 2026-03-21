package cci

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// helper: create a JSONL file from lines
func writeTestJSONL(t *testing.T, dir, name string, lines []map[string]any) string {
	t.Helper()
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, line := range lines {
		data, _ := json.Marshal(line)
		f.Write(data)
		f.WriteString("\n")
	}
	return path
}

// helper: read JSONL file into lines
func readTestJSONL(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var lines []map[string]any
	for _, raw := range splitJSONLLines(data) {
		if len(raw) == 0 {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			t.Fatalf("unmarshal: %v, raw=%s", err, raw)
		}
		lines = append(lines, obj)
	}
	return lines
}

func splitJSONLLines(data []byte) [][]byte {
	var lines [][]byte
	start := 0
	for i, b := range data {
		if b == '\n' {
			lines = append(lines, data[start:i])
			start = i + 1
		}
	}
	if start < len(data) {
		lines = append(lines, data[start:])
	}
	return lines
}

func TestCloneJSONL_LinearChain(t *testing.T) {
	// A -> B -> C linear chain
	dir := t.TempDir()
	input := writeTestJSONL(t, dir, "base.jsonl", []map[string]any{
		{"sessionId": "old-session", "uuid": "aaa", "type": "human", "message": "hello"},
		{"sessionId": "old-session", "uuid": "bbb", "parentUuid": "aaa", "type": "assistant", "message": "hi"},
		{"sessionId": "old-session", "uuid": "ccc", "parentUuid": "bbb", "type": "human", "message": "bye"},
	})

	outPath := filepath.Join(dir, "new.jsonl")
	newSID := "new-session-123"

	stats, err := CloneJSONL(input, outPath, newSID, CloneOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if stats.TotalLines != 3 {
		t.Errorf("TotalLines=%d, want 3", stats.TotalLines)
	}
	if stats.UUIDsRemapped != 3 {
		t.Errorf("UUIDsRemapped=%d, want 3", stats.UUIDsRemapped)
	}
	if stats.ParentsRemapped != 2 {
		t.Errorf("ParentsRemapped=%d, want 2", stats.ParentsRemapped)
	}
	if stats.UnresolvedParent != 0 {
		t.Errorf("UnresolvedParent=%d, want 0", stats.UnresolvedParent)
	}

	lines := readTestJSONL(t, outPath)
	if len(lines) != 3 {
		t.Fatalf("output lines=%d, want 3", len(lines))
	}

	// All sessionIds should be new
	for i, l := range lines {
		sid, _ := l["sessionId"].(string)
		if sid != newSID {
			t.Errorf("line %d: sessionId=%s, want %s", i, sid, newSID)
		}
	}

	// UUIDs should all be different from originals
	for i, l := range lines {
		uid, _ := l["uuid"].(string)
		if uid == "" {
			t.Errorf("line %d: uuid is empty", i)
		}
		for _, orig := range []string{"aaa", "bbb", "ccc"} {
			if uid == orig {
				t.Errorf("line %d: uuid not remapped, still %s", i, orig)
			}
		}
	}

	// parentUuid chain integrity
	uuid0, _ := lines[0]["uuid"].(string)
	uuid1, _ := lines[1]["uuid"].(string)
	parent1, _ := lines[1]["parentUuid"].(string)
	parent2, _ := lines[2]["parentUuid"].(string)

	if parent1 != uuid0 {
		t.Errorf("line 1 parentUuid=%s, want %s (uuid of line 0)", parent1, uuid0)
	}
	if parent2 != uuid1 {
		t.Errorf("line 2 parentUuid=%s, want %s (uuid of line 1)", parent2, uuid1)
	}

	// Unknown fields preserved
	msg0, _ := lines[0]["message"].(string)
	if msg0 != "hello" {
		t.Errorf("line 0 message=%q, want 'hello'", msg0)
	}
}

func TestCloneJSONL_DAGBranch(t *testing.T) {
	// A -> B, A -> C (DAG: two children share parent A)
	dir := t.TempDir()
	input := writeTestJSONL(t, dir, "base.jsonl", []map[string]any{
		{"sessionId": "s1", "uuid": "root"},
		{"sessionId": "s1", "uuid": "child1", "parentUuid": "root"},
		{"sessionId": "s1", "uuid": "child2", "parentUuid": "root"},
	})

	outPath := filepath.Join(dir, "new.jsonl")
	stats, err := CloneJSONL(input, outPath, "new-s", CloneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.ParentsRemapped != 2 {
		t.Errorf("ParentsRemapped=%d, want 2", stats.ParentsRemapped)
	}

	lines := readTestJSONL(t, outPath)
	rootUUID, _ := lines[0]["uuid"].(string)
	p1, _ := lines[1]["parentUuid"].(string)
	p2, _ := lines[2]["parentUuid"].(string)

	if p1 != rootUUID {
		t.Errorf("child1 parentUuid=%s, want %s", p1, rootUUID)
	}
	if p2 != rootUUID {
		t.Errorf("child2 parentUuid=%s, want %s", p2, rootUUID)
	}
}

func TestCloneJSONL_ParentBeforeChild(t *testing.T) {
	// parentUuid references a uuid that appears LATER in the file
	// 2-pass should handle this
	dir := t.TempDir()
	input := writeTestJSONL(t, dir, "base.jsonl", []map[string]any{
		{"sessionId": "s1", "uuid": "child", "parentUuid": "parent"},
		{"sessionId": "s1", "uuid": "parent"},
	})

	outPath := filepath.Join(dir, "new.jsonl")
	stats, err := CloneJSONL(input, outPath, "new-s", CloneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.ParentsRemapped != 1 {
		t.Errorf("ParentsRemapped=%d, want 1", stats.ParentsRemapped)
	}
	if stats.UnresolvedParent != 0 {
		t.Errorf("UnresolvedParent=%d, want 0", stats.UnresolvedParent)
	}

	lines := readTestJSONL(t, outPath)
	parentNewUUID, _ := lines[1]["uuid"].(string)
	childParent, _ := lines[0]["parentUuid"].(string)
	if childParent != parentNewUUID {
		t.Errorf("child parentUuid=%s, want %s", childParent, parentNewUUID)
	}
}

func TestCloneJSONL_UnresolvedParent(t *testing.T) {
	dir := t.TempDir()
	input := writeTestJSONL(t, dir, "base.jsonl", []map[string]any{
		{"sessionId": "s1", "uuid": "a", "parentUuid": "nonexistent"},
	})

	outPath := filepath.Join(dir, "new.jsonl")

	// Without sanitize: keep original
	stats, err := CloneJSONL(input, outPath, "new-s", CloneOptions{SanitizeParent: false})
	if err != nil {
		t.Fatal(err)
	}
	if stats.UnresolvedParent != 1 {
		t.Errorf("UnresolvedParent=%d, want 1", stats.UnresolvedParent)
	}
	lines := readTestJSONL(t, outPath)
	parent, _ := lines[0]["parentUuid"].(string)
	if parent != "nonexistent" {
		t.Errorf("parentUuid=%s, want 'nonexistent' (preserved)", parent)
	}

	// With sanitize: clear
	outPath2 := filepath.Join(dir, "new2.jsonl")
	stats2, err := CloneJSONL(input, outPath2, "new-s", CloneOptions{SanitizeParent: true})
	if err != nil {
		t.Fatal(err)
	}
	if stats2.UnresolvedParent != 1 {
		t.Errorf("UnresolvedParent=%d, want 1", stats2.UnresolvedParent)
	}
	lines2 := readTestJSONL(t, outPath2)
	parent2, _ := lines2[0]["parentUuid"].(string)
	if parent2 != "" {
		t.Errorf("parentUuid=%s, want '' (sanitized)", parent2)
	}
}

func TestCloneJSONL_PreservesUnknownFields(t *testing.T) {
	dir := t.TempDir()
	input := writeTestJSONL(t, dir, "base.jsonl", []map[string]any{
		{
			"sessionId": "s1",
			"uuid":      "a",
			"type":      "human",
			"message":   "hello",
			"timestamp": 1234567890,
			"metadata":  map[string]any{"key": "value"},
		},
	})

	outPath := filepath.Join(dir, "new.jsonl")
	_, err := CloneJSONL(input, outPath, "new-s", CloneOptions{})
	if err != nil {
		t.Fatal(err)
	}

	lines := readTestJSONL(t, outPath)
	if lines[0]["type"] != "human" {
		t.Error("type field not preserved")
	}
	if lines[0]["message"] != "hello" {
		t.Error("message field not preserved")
	}
	ts, _ := lines[0]["timestamp"].(float64)
	if ts != 1234567890 {
		t.Errorf("timestamp=%v, want 1234567890", ts)
	}
	meta, ok := lines[0]["metadata"].(map[string]any)
	if !ok || meta["key"] != "value" {
		t.Error("metadata field not preserved")
	}
}

func TestCloneJSONL_EmptyFile(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "empty.jsonl")
	os.WriteFile(input, []byte{}, 0o644)

	outPath := filepath.Join(dir, "new.jsonl")
	stats, err := CloneJSONL(input, outPath, "new-s", CloneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalLines != 0 {
		t.Errorf("TotalLines=%d, want 0", stats.TotalLines)
	}
}

func TestCloneJSONL_NoUUIDLine(t *testing.T) {
	// Lines without uuid field should still have sessionId replaced
	dir := t.TempDir()
	input := writeTestJSONL(t, dir, "base.jsonl", []map[string]any{
		{"sessionId": "s1", "type": "system", "message": "init"},
		{"sessionId": "s1", "uuid": "a", "type": "human", "message": "hi"},
	})

	outPath := filepath.Join(dir, "new.jsonl")
	stats, err := CloneJSONL(input, outPath, "new-s", CloneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.UUIDsRemapped != 1 {
		t.Errorf("UUIDsRemapped=%d, want 1", stats.UUIDsRemapped)
	}

	lines := readTestJSONL(t, outPath)
	// Both should have new sessionId
	for i, l := range lines {
		if l["sessionId"] != "new-s" {
			t.Errorf("line %d sessionId=%v, want new-s", i, l["sessionId"])
		}
	}
}

func TestCloneJSONL_CustomSessionIDKey(t *testing.T) {
	dir := t.TempDir()
	input := writeTestJSONL(t, dir, "base.jsonl", []map[string]any{
		{"session_id": "old", "uuid": "a"},
	})

	outPath := filepath.Join(dir, "new.jsonl")
	_, err := CloneJSONL(input, outPath, "new-s", CloneOptions{SessionIDKey: "session_id"})
	if err != nil {
		t.Fatal(err)
	}

	lines := readTestJSONL(t, outPath)
	if lines[0]["session_id"] != "new-s" {
		t.Errorf("session_id=%v, want new-s", lines[0]["session_id"])
	}
}

func TestCloneJSONL_ParseErrorDefaultErrors(t *testing.T) {
	// By default (Lossless=false), unparseable lines should cause an error
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.jsonl")
	os.WriteFile(path, []byte("{\"sessionId\":\"s1\",\"uuid\":\"a\"}\nNOT_JSON\n"), 0o644)

	outPath := filepath.Join(dir, "new.jsonl")
	_, err := CloneJSONL(path, outPath, "new-s", CloneOptions{})
	if err == nil {
		t.Error("expected error for unparseable line without Lossless mode")
	}
}

func TestCloneJSONL_ParseErrorLosslessCopiesRaw(t *testing.T) {
	// Lossless mode copies unparseable lines raw
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.jsonl")
	os.WriteFile(path, []byte("{\"sessionId\":\"s1\",\"uuid\":\"a\"}\nNOT_JSON\n"), 0o644)

	outPath := filepath.Join(dir, "new.jsonl")
	stats, err := CloneJSONL(path, outPath, "new-s", CloneOptions{Lossless: true})
	if err != nil {
		t.Fatal(err)
	}
	if stats.ParseErrors != 1 {
		t.Errorf("ParseErrors=%d, want 1", stats.ParseErrors)
	}
	if stats.TotalLines != 2 {
		t.Errorf("TotalLines=%d, want 2", stats.TotalLines)
	}
}

func TestCloneJSONL_MaxLineSizeEnforced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.jsonl")
	// Create a line that exceeds 100 bytes
	bigMsg := strings.Repeat("x", 200)
	line := fmt.Sprintf("{\"sessionId\":\"s1\",\"uuid\":\"a\",\"msg\":\"%s\"}\n", bigMsg)
	os.WriteFile(path, []byte(line), 0o644)

	outPath := filepath.Join(dir, "new.jsonl")
	_, err := CloneJSONL(path, outPath, "new-s", CloneOptions{MaxLineSize: 100})
	if err == nil {
		t.Error("expected error for line exceeding MaxLineSize")
	}
}

func TestCloneJSONL_MaxLineSizeWithBufferFull(t *testing.T) {
	// Create a line longer than the internal 64KB bufio buffer to trigger
	// ErrBufferFull in ReadSlice, ensuring readLine accumulates correctly.
	dir := t.TempDir()
	path := filepath.Join(dir, "huge.jsonl")

	// 80KB message in a single JSON line (exceeds 64KB buffer)
	bigMsg := strings.Repeat("a", 80*1024)
	line := fmt.Sprintf("{\"sessionId\":\"s1\",\"uuid\":\"u1\",\"msg\":\"%s\"}\n", bigMsg)
	os.WriteFile(path, []byte(line), 0o644)

	outPath := filepath.Join(dir, "new.jsonl")

	// MaxLineSize large enough to allow it
	stats, err := CloneJSONL(path, outPath, "new-s", CloneOptions{MaxLineSize: 200 * 1024})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stats.TotalLines != 1 {
		t.Errorf("TotalLines=%d, want 1", stats.TotalLines)
	}

	// Verify the output is valid
	lines := readTestJSONL(t, outPath)
	if len(lines) != 1 {
		t.Fatalf("output lines=%d, want 1", len(lines))
	}
	if lines[0]["sessionId"] != "new-s" {
		t.Errorf("sessionId=%v, want new-s", lines[0]["sessionId"])
	}
}

func TestCloneJSONL_NoTrailingNewline(t *testing.T) {
	// JSONL file where the last line has no trailing newline
	dir := t.TempDir()
	path := filepath.Join(dir, "no-newline.jsonl")
	content := "{\"sessionId\":\"s1\",\"uuid\":\"aaa\",\"type\":\"human\"}\n{\"sessionId\":\"s1\",\"uuid\":\"bbb\",\"parentUuid\":\"aaa\",\"type\":\"assistant\"}"
	os.WriteFile(path, []byte(content), 0o644)

	outPath := filepath.Join(dir, "new.jsonl")
	stats, err := CloneJSONL(path, outPath, "new-s", CloneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalLines != 2 {
		t.Errorf("TotalLines=%d, want 2", stats.TotalLines)
	}
	if stats.UUIDsRemapped != 2 {
		t.Errorf("UUIDsRemapped=%d, want 2", stats.UUIDsRemapped)
	}
	if stats.ParentsRemapped != 1 {
		t.Errorf("ParentsRemapped=%d, want 1", stats.ParentsRemapped)
	}

	lines := readTestJSONL(t, outPath)
	if len(lines) != 2 {
		t.Fatalf("output lines=%d, want 2", len(lines))
	}
	// sessionId replaced
	for i, l := range lines {
		if l["sessionId"] != "new-s" {
			t.Errorf("line %d sessionId=%v, want new-s", i, l["sessionId"])
		}
	}
	// Chain integrity
	uuid0, _ := lines[0]["uuid"].(string)
	parent1, _ := lines[1]["parentUuid"].(string)
	if parent1 != uuid0 {
		t.Errorf("line 1 parentUuid=%s, want %s", parent1, uuid0)
	}
}

func TestCloneJSONL_MaxLineSizeWithBufferFullExceeded(t *testing.T) {
	// Line exceeds both buffer and MaxLineSize
	dir := t.TempDir()
	path := filepath.Join(dir, "huge.jsonl")

	bigMsg := strings.Repeat("b", 80*1024)
	line := fmt.Sprintf("{\"sessionId\":\"s1\",\"uuid\":\"u1\",\"msg\":\"%s\"}\n", bigMsg)
	os.WriteFile(path, []byte(line), 0o644)

	outPath := filepath.Join(dir, "new.jsonl")
	_, err := CloneJSONL(path, outPath, "new-s", CloneOptions{MaxLineSize: 50 * 1024})
	if err == nil {
		t.Error("expected error for line exceeding MaxLineSize after buffer accumulation")
	}
}
