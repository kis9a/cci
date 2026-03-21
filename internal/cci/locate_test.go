package cci

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionLogLocator_ScanFind(t *testing.T) {
	dir := t.TempDir()

	// Create test JSONL files
	targetSID := "target-session-id"
	otherSID := "other-session-id"

	writeTestJSONL(t, dir, "target.jsonl", []map[string]any{
		{"sessionId": targetSID, "uuid": "a"},
		{"sessionId": targetSID, "uuid": "b"},
	})
	writeTestJSONL(t, dir, "other.jsonl", []map[string]any{
		{"sessionId": otherSID, "uuid": "x"},
	})

	locator := &SessionLogLocator{
		Roots:         []string{dir},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
	}

	path, err := locator.FindBySessionID(targetSID)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "target.jsonl" {
		t.Errorf("found path=%s, want target.jsonl", path)
	}
}

func TestSessionLogLocator_NotFound(t *testing.T) {
	dir := t.TempDir()
	writeTestJSONL(t, dir, "some.jsonl", []map[string]any{
		{"sessionId": "other", "uuid": "a"},
	})

	locator := &SessionLogLocator{
		Roots:         []string{dir},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
	}

	_, err := locator.FindBySessionID("nonexistent")
	if err == nil {
		t.Error("expected error for not found session")
	}
}

func TestSessionLogLocator_IndexHit(t *testing.T) {
	dir := t.TempDir()
	jsonlPath := writeTestJSONL(t, dir, "cached.jsonl", []map[string]any{
		{"sessionId": "cached-sid", "uuid": "a"},
	})

	indexDir := filepath.Join(dir, ".index")
	os.MkdirAll(indexDir, 0o755)
	indexPath := filepath.Join(indexDir, "sessions.json")

	idx := SessionIndex{
		Version: 1,
		Entries: map[string]IndexEntry{
			"cached-sid": {Path: jsonlPath, Mtime: 123},
		},
	}
	data, _ := json.MarshalIndent(idx, "", "  ")
	os.WriteFile(indexPath, data, 0o644)

	locator := &SessionLogLocator{
		Roots:         []string{dir},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
		IndexPath:     indexPath,
	}

	path, err := locator.FindBySessionID("cached-sid")
	if err != nil {
		t.Fatal(err)
	}
	if path != jsonlPath {
		t.Errorf("path=%s, want %s", path, jsonlPath)
	}
}

func TestSessionLogLocator_RebuildIndex(t *testing.T) {
	dir := t.TempDir()
	writeTestJSONL(t, dir, "s1.jsonl", []map[string]any{
		{"sessionId": "sid-1", "uuid": "a"},
	})
	writeTestJSONL(t, dir, "s2.jsonl", []map[string]any{
		{"sessionId": "sid-2", "uuid": "b"},
	})

	indexPath := filepath.Join(dir, ".index", "sessions.json")
	locator := &SessionLogLocator{
		Roots:         []string{dir},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
		IndexPath:     indexPath,
	}

	if err := locator.RebuildIndex(); err != nil {
		t.Fatal(err)
	}

	// Verify index
	data, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var idx SessionIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx.Entries) != 2 {
		t.Errorf("index entries=%d, want 2", len(idx.Entries))
	}
	if _, ok := idx.Entries["sid-1"]; !ok {
		t.Error("sid-1 not in index")
	}
	if _, ok := idx.Entries["sid-2"]; !ok {
		t.Error("sid-2 not in index")
	}
}

func TestFindFullSessionID_ByFilename(t *testing.T) {
	dir := t.TempDir()
	sid := "53e380dd-1234-5678-abcd-ef0123456789"
	writeTestJSONL(t, dir, sid+".jsonl", []map[string]any{
		{"sessionId": sid, "uuid": "u1"},
	})

	locator := &SessionLogLocator{
		Roots:         []string{dir},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
	}

	fullID, path, err := locator.FindFullSessionID("53e380dd")
	if err != nil {
		t.Fatal(err)
	}
	if fullID != sid {
		t.Errorf("fullID=%s, want %s", fullID, sid)
	}
	if path == "" {
		t.Error("path should not be empty")
	}
}

func TestFindFullSessionID_ByContentScan(t *testing.T) {
	dir := t.TempDir()
	sid := "aabbccdd-1234-5678-abcd-ef0123456789"
	// Filename doesn't match session ID
	writeTestJSONL(t, dir, "random-name.jsonl", []map[string]any{
		{"sessionId": sid, "uuid": "u1"},
	})

	locator := &SessionLogLocator{
		Roots:         []string{dir},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
	}

	fullID, path, err := locator.FindFullSessionID("aabbccdd")
	if err != nil {
		t.Fatal(err)
	}
	if fullID != sid {
		t.Errorf("fullID=%s, want %s", fullID, sid)
	}
	if path == "" {
		t.Error("path should not be empty")
	}
}

func TestFindFullSessionID_NotFound(t *testing.T) {
	dir := t.TempDir()
	writeTestJSONL(t, dir, "other.jsonl", []map[string]any{
		{"sessionId": "other-id", "uuid": "u1"},
	})

	locator := &SessionLogLocator{
		Roots:         []string{dir},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
	}

	fullID, _, err := locator.FindFullSessionID("deadbeef")
	if err != nil {
		t.Fatal(err)
	}
	if fullID != "" {
		t.Errorf("expected empty fullID, got %s", fullID)
	}
}

func TestSessionLogLocator_MultipleRoots(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()

	writeTestJSONL(t, root1, "a.jsonl", []map[string]any{
		{"sessionId": "sid-a", "uuid": "x"},
	})
	writeTestJSONL(t, root2, "b.jsonl", []map[string]any{
		{"sessionId": "sid-b", "uuid": "y"},
	})

	locator := &SessionLogLocator{
		Roots:         []string{root1, root2},
		ScanHeadLines: 10,
		MaxLineSize:   1024 * 1024,
		SessionIDKey:  "sessionId",
	}

	path, err := locator.FindBySessionID("sid-b")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "b.jsonl" {
		t.Errorf("found=%s, want b.jsonl", path)
	}
}
