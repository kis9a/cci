package cci

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// SessionIndex is a cached mapping of sessionId -> JSONL file path.
type SessionIndex struct {
	Version int                   `json:"version"`
	Entries map[string]IndexEntry `json:"entries"`
}

// IndexEntry stores the cached path and mtime for a session.
type IndexEntry struct {
	Path  string `json:"path"`
	Mtime int64  `json:"mtime"`
}

// SessionLogLocator finds JSONL files by sessionId.
type SessionLogLocator struct {
	Roots         []string
	ScanHeadLines int
	MaxLineSize   int
	SessionIDKey  string
	IndexPath     string // path to sessions.json index
}

// FindBySessionID locates the JSONL file for a given sessionId.
// It checks: 1) index, 2) filename match (<sessionId>.jsonl), 3) content scan.
func (l *SessionLogLocator) FindBySessionID(sessionID string) (string, error) {
	// Try index first
	if l.IndexPath != "" {
		if path, err := l.findInIndex(sessionID); err == nil && path != "" {
			if _, statErr := os.Stat(path); statErr == nil {
				slog.Debug("session found in index", "sessionId", sessionID, "path", path)
				return path, nil
			}
		}
	}

	// Try filename match: <root>/**/<sessionId>.jsonl
	if path := l.findByFilename(sessionID); path != "" {
		slog.Debug("session found by filename", "sessionId", sessionID, "path", path)
		if l.IndexPath != "" {
			l.updateIndex(sessionID, path)
		}
		return path, nil
	}

	// Fallback to content scanning
	slog.Debug("scanning for session", "sessionId", sessionID, "roots", l.Roots)
	path, err := l.scanForSession(sessionID)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", fmt.Errorf("session JSONL not found for sessionId %s\nhint: make sure you have used the session in claude at least once", sessionID)
	}

	// Update index
	if l.IndexPath != "" {
		l.updateIndex(sessionID, path)
	}

	return path, nil
}

// FindFullSessionID locates a session by ID prefix and returns the full session ID and JSONL path.
// It first tries filename match (<prefix>*.jsonl), then falls back to content scanning.
func (l *SessionLogLocator) FindFullSessionID(sessionIDPrefix string) (fullID string, jsonlPath string, err error) {
	// Try index first
	if l.IndexPath != "" {
		data, readErr := os.ReadFile(l.IndexPath)
		if readErr == nil {
			var idx SessionIndex
			if json.Unmarshal(data, &idx) == nil {
				for sid, entry := range idx.Entries {
					if matchSessionID(sid, sessionIDPrefix) {
						if _, statErr := os.Stat(entry.Path); statErr == nil {
							return sid, entry.Path, nil
						}
					}
				}
			}
		}
	}

	// Try filename match with prefix
	for _, root := range l.Roots {
		if _, statErr := os.Stat(root); statErr != nil {
			continue
		}
		filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
				return nil
			}
			name := strings.TrimSuffix(d.Name(), ".jsonl")
			if matchSessionID(name, sessionIDPrefix) {
				fullID = name
				jsonlPath = path
				return &foundError{path: path}
			}
			return nil
		})
		if fullID != "" {
			if l.IndexPath != "" {
				l.updateIndex(fullID, jsonlPath)
			}
			return fullID, jsonlPath, nil
		}
	}

	// Fallback: content scan
	key := l.SessionIDKey
	if key == "" {
		key = "sessionId"
	}
	headLines := l.ScanHeadLines
	if headLines == 0 {
		headLines = 50
	}
	maxLine := l.MaxLineSize
	if maxLine == 0 {
		maxLine = 10 * 1024 * 1024
	}

	for _, root := range l.Roots {
		if _, statErr := os.Stat(root); statErr != nil {
			continue
		}
		filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
				return nil
			}
			sid := l.extractSessionID(path, key, maxLine)
			if sid != "" && matchSessionID(sid, sessionIDPrefix) {
				fullID = sid
				jsonlPath = path
				return &foundError{path: path}
			}
			return nil
		})
		if fullID != "" {
			if l.IndexPath != "" {
				l.updateIndex(fullID, jsonlPath)
			}
			return fullID, jsonlPath, nil
		}
	}

	return "", "", nil
}

// findByFilename walks roots looking for a file named <sessionId>.jsonl.
func (l *SessionLogLocator) findByFilename(sessionID string) string {
	target := sessionID + ".jsonl"
	for _, root := range l.Roots {
		if _, err := os.Stat(root); err != nil {
			continue
		}
		var found string
		filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if d.Name() == target {
				found = path
				return &foundError{path: path}
			}
			return nil
		})
		if found != "" {
			return found
		}
	}
	return ""
}

func (l *SessionLogLocator) findInIndex(sessionID string) (string, error) {
	data, err := os.ReadFile(l.IndexPath)
	if err != nil {
		return "", err
	}
	var idx SessionIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return "", err
	}
	if entry, ok := idx.Entries[sessionID]; ok {
		return entry.Path, nil
	}
	return "", nil
}

func (l *SessionLogLocator) updateIndex(sessionID, path string) {
	var idx SessionIndex
	data, err := os.ReadFile(l.IndexPath)
	if err == nil {
		if jsonErr := json.Unmarshal(data, &idx); jsonErr != nil {
			slog.Warn("failed to parse session index, rebuilding", "path", l.IndexPath, "error", jsonErr)
		}
	}
	if idx.Entries == nil {
		idx.Version = 1
		idx.Entries = make(map[string]IndexEntry)
	}
	info, _ := os.Stat(path)
	var mtime int64
	if info != nil {
		mtime = info.ModTime().Unix()
	}
	idx.Entries[sessionID] = IndexEntry{Path: path, Mtime: mtime}
	if dir := filepath.Dir(l.IndexPath); dir != "" {
		os.MkdirAll(dir, 0o755)
	}
	out, marshalErr := json.MarshalIndent(idx, "", "  ")
	if marshalErr != nil {
		slog.Warn("failed to marshal session index", "error", marshalErr)
		return
	}
	if writeErr := os.WriteFile(l.IndexPath, out, 0o644); writeErr != nil {
		slog.Warn("failed to write session index", "path", l.IndexPath, "error", writeErr)
	}
}

// scanForSession walks all roots looking for a JSONL that contains the given sessionId.
func (l *SessionLogLocator) scanForSession(sessionID string) (string, error) {
	key := l.SessionIDKey
	if key == "" {
		key = "sessionId"
	}
	headLines := l.ScanHeadLines
	if headLines == 0 {
		headLines = 50
	}
	maxLine := l.MaxLineSize
	if maxLine == 0 {
		maxLine = 10 * 1024 * 1024
	}

	for _, root := range l.Roots {
		if _, err := os.Stat(root); err != nil {
			slog.Debug("scan: root does not exist", "root", root)
			continue
		}
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil // skip inaccessible
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".jsonl") {
				return nil
			}
			matched, checkErr := l.checkFile(path, sessionID, key, headLines, maxLine)
			if checkErr != nil {
				slog.Debug("scan: error checking file", "path", path, "error", checkErr)
				return nil
			}
			if matched {
				return &foundError{path: path}
			}
			return nil
		})
		if fe, ok := err.(*foundError); ok {
			return fe.path, nil
		}
		if err != nil {
			slog.Debug("scan: walk error", "root", root, "error", err)
		}
	}
	return "", nil
}

type foundError struct {
	path string
}

func (e *foundError) Error() string {
	return "found: " + e.path
}

func (l *SessionLogLocator) checkFile(path, sessionID, key string, headLines, maxLine int) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 64*1024)
	for i := 0; i < headLines; i++ {
		line, err := readLine(reader, maxLine)
		if len(line) > 0 {
			var obj map[string]any
			if jsonErr := json.Unmarshal(line, &obj); jsonErr == nil {
				if sid, ok := obj[key].(string); ok && sid == sessionID {
					return true, nil
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return false, err
		}
	}
	return false, nil
}

// RebuildIndex scans all roots and builds a complete session index.
func (l *SessionLogLocator) RebuildIndex() error {
	idx := SessionIndex{
		Version: 1,
		Entries: make(map[string]IndexEntry),
	}
	key := l.SessionIDKey
	if key == "" {
		key = "sessionId"
	}
	maxLine := l.MaxLineSize
	if maxLine == 0 {
		maxLine = 10 * 1024 * 1024
	}

	for _, root := range l.Roots {
		filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
				return nil
			}
			info, infoErr := d.Info()
			if infoErr != nil {
				return nil
			}
			sid := l.extractSessionID(path, key, maxLine)
			if sid != "" {
				idx.Entries[sid] = IndexEntry{
					Path:  path,
					Mtime: info.ModTime().Unix(),
				}
			}
			return nil
		})
	}

	if dir := filepath.Dir(l.IndexPath); dir != "" {
		os.MkdirAll(dir, 0o755)
	}
	out, _ := json.MarshalIndent(idx, "", "  ")
	return os.WriteFile(l.IndexPath, out, 0o644)
}

func (l *SessionLogLocator) extractSessionID(path, key string, maxLine int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 64*1024)
	line, err := readLine(reader, maxLine)
	if len(line) > 0 {
		var obj map[string]any
		if jsonErr := json.Unmarshal(line, &obj); jsonErr == nil {
			if sid, ok := obj[key].(string); ok {
				return sid
			}
		}
	}
	_ = err
	return ""
}
