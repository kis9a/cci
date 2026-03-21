package cci

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// IssueMetadata represents .metadata.json in an issue directory.
type IssueMetadata struct {
	IssueNumber string `json:"issue_number"`
	Title       string `json:"title"`
	CreatedAt   string `json:"created_at"`
}

// GitInfo holds git context.
type GitInfo struct {
	Root   string `json:"root,omitempty"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// ParentInfo holds parent session reference for duplicated sessions.
type ParentInfo struct {
	SessionAlias string `json:"session_alias"`
	SessionID    string `json:"session_id"`
	ForkedAt     string `json:"forked_at"`
}

// SessionMeta represents a session metadata JSON file.
type SessionMeta struct {
	Title     string      `json:"title"`
	SessionID string      `json:"session_id"`
	CreatedAt string      `json:"created_at"`
	Cwd       string      `json:"cwd,omitempty"`
	Git       *GitInfo    `json:"git,omitempty"`
	Parent    *ParentInfo `json:"parent,omitempty"`
}

// MetadataStore handles reading/writing issue and session metadata.
type MetadataStore struct {
	BaseDir string
	Now     func() time.Time
}

// IssueDir returns the path to an issue directory.
func (s *MetadataStore) IssueDir(project, issueNumber string) string {
	if project == "" {
		return filepath.Join(s.BaseDir, issueNumber)
	}
	return filepath.Join(s.BaseDir, project, issueNumber)
}

// EnsureIssueDir creates issue directory and .metadata.json if not exists.
func (s *MetadataStore) EnsureIssueDir(project, issueNumber, title string) error {
	dir := s.IssueDir(project, issueNumber)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create issue dir: %w", err)
	}
	metaPath := filepath.Join(dir, ".metadata.json")
	if _, err := os.Stat(metaPath); err == nil {
		return nil // already exists
	}
	meta := IssueMetadata{
		IssueNumber: issueNumber,
		Title:       title,
		CreatedAt:   s.Now().Format(time.RFC3339),
	}
	return writeJSON(metaPath, meta)
}

// SessionMetaPath returns the path of a session meta file.
func (s *MetadataStore) SessionMetaPath(project, issueNumber, alias string) string {
	return filepath.Join(s.IssueDir(project, issueNumber), alias+".json")
}

// WriteSessionMeta writes a session metadata file atomically.
func (s *MetadataStore) WriteSessionMeta(project, issueNumber, alias string, meta SessionMeta) error {
	path := s.SessionMetaPath(project, issueNumber, alias)
	return writeJSONAtomic(path, meta)
}

// ReadSessionMeta reads a session metadata file.
func (s *MetadataStore) ReadSessionMeta(project, issueNumber, alias string) (SessionMeta, error) {
	path := s.SessionMetaPath(project, issueNumber, alias)
	return readSessionMeta(path)
}

// SessionExists checks if a session meta file exists.
func (s *MetadataStore) SessionExists(project, issueNumber, alias string) bool {
	path := s.SessionMetaPath(project, issueNumber, alias)
	_, err := os.Stat(path)
	return err == nil
}

// DeleteSession removes a session meta file.
func (s *MetadataStore) DeleteSession(project, issueNumber, alias string) error {
	path := s.SessionMetaPath(project, issueNumber, alias)
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("delete session %s: %w", alias, err)
	}
	return nil
}

// RenameSession renames a session meta file and updates its title.
// The new file is written atomically (temp + os.Rename). The old file is then removed.
// If the process crashes between these two steps, both old and new files may exist.
func (s *MetadataStore) RenameSession(project, issueNumber, oldAlias, newAlias string) error {
	oldPath := s.SessionMetaPath(project, issueNumber, oldAlias)
	newPath := s.SessionMetaPath(project, issueNumber, newAlias)
	meta, err := readSessionMeta(oldPath)
	if err != nil {
		return err
	}
	meta.Title = newAlias
	if err := writeJSONAtomic(newPath, meta); err != nil {
		return err
	}
	return os.Remove(oldPath)
}

// IssueEntry represents an issue for listing.
type IssueEntry struct {
	IssueNumber string
	Title       string
	CreatedAt   string
	Sessions    []SessionEntry // populated by ListAll
}

// IssueWithSessions represents an issue with its child sessions for unified listing.
// Sorted by the most recent session's CreatedAt descending.
type IssueWithSessions struct {
	IssueNumber    string
	Title          string
	LatestSession  string // most recent session CreatedAt (for sorting)
	Sessions       []SessionEntry
}

// ListIssues lists all issues under a project, sorted by created_at descending.
func (s *MetadataStore) ListIssues(project string) ([]IssueEntry, error) {
	var baseDir string
	if project == "" {
		baseDir = s.BaseDir
	} else {
		baseDir = filepath.Join(s.BaseDir, project)
	}
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list issues: %w", err)
	}
	var issues []IssueEntry
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		metaPath := filepath.Join(baseDir, e.Name(), ".metadata.json")
		data, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var meta IssueMetadata
		if err := json.Unmarshal(data, &meta); err != nil {
			continue
		}
		issues = append(issues, IssueEntry{
			IssueNumber: meta.IssueNumber,
			Title:       meta.Title,
			CreatedAt:   meta.CreatedAt,
		})
	}
	sort.Slice(issues, func(i, j int) bool {
		return issues[i].CreatedAt > issues[j].CreatedAt
	})
	return issues, nil
}

// SessionEntry represents a session for listing.
type SessionEntry struct {
	Alias     string
	SessionID string
	CreatedAt string
}

// ListSessions lists all sessions under an issue, sorted by created_at descending.
func (s *MetadataStore) ListSessions(project, issueNumber string) ([]SessionEntry, error) {
	dir := s.IssueDir(project, issueNumber)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	var sessions []SessionEntry
	for _, e := range entries {
		if e.IsDir() || e.Name() == ".metadata.json" || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		meta, err := readSessionMeta(path)
		if err != nil {
			continue
		}
		alias := strings.TrimSuffix(e.Name(), ".json")
		sessions = append(sessions, SessionEntry{
			Alias:     alias,
			SessionID: meta.SessionID,
			CreatedAt: meta.CreatedAt,
		})
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].CreatedAt > sessions[j].CreatedAt
	})
	return sessions, nil
}

// ListAll lists all issues with their child sessions, sorted by most recent session date descending.
func (s *MetadataStore) ListAll(project string) ([]IssueWithSessions, error) {
	var baseDir string
	if project == "" {
		baseDir = s.BaseDir
	} else {
		baseDir = filepath.Join(s.BaseDir, project)
	}
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list issues: %w", err)
	}

	var result []IssueWithSessions
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		metaPath := filepath.Join(baseDir, e.Name(), ".metadata.json")
		data, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var issueMeta IssueMetadata
		if err := json.Unmarshal(data, &issueMeta); err != nil {
			continue
		}

		sessions, err := s.ListSessions(project, e.Name())
		if err != nil {
			continue
		}

		latest := issueMeta.CreatedAt
		for _, sess := range sessions {
			if sess.CreatedAt > latest {
				latest = sess.CreatedAt
			}
		}

		result = append(result, IssueWithSessions{
			IssueNumber:   issueMeta.IssueNumber,
			Title:         issueMeta.Title,
			LatestSession: latest,
			Sessions:      sessions,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].LatestSession > result[j].LatestSession
	})
	return result, nil
}

// ListProjects returns all project directory names under BaseDir.
func (s *MetadataStore) ListProjects() ([]string, error) {
	entries, err := os.ReadDir(s.BaseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list projects: %w", err)
	}
	var projects []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		projects = append(projects, e.Name())
	}
	return projects, nil
}

// IssueWithSessionsProject extends IssueWithSessions with project info.
type IssueWithSessionsProject struct {
	Project string
	IssueWithSessions
}

// ListAllCrossProject lists all issues across all projects.
func (s *MetadataStore) ListAllCrossProject() ([]IssueWithSessionsProject, error) {
	projects, err := s.ListProjects()
	if err != nil {
		return nil, err
	}
	var result []IssueWithSessionsProject
	for _, proj := range projects {
		items, err := s.ListAll(proj)
		if err != nil {
			continue
		}
		for _, item := range items {
			result = append(result, IssueWithSessionsProject{
				Project:           proj,
				IssueWithSessions: item,
			})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].LatestSession > result[j].LatestSession
	})
	return result, nil
}

// SessionLocation holds the project, issue, and alias for a session found by UUID.
type SessionLocation struct {
	Project     string
	IssueNumber string
	Alias       string
	Meta        SessionMeta
}

// FindSessionByUUID searches all sessions under a project for a given session_id.
// Supports both full UUID and prefix matching (8+ hex chars).
// Returns the first match found.
func (s *MetadataStore) FindSessionByUUID(project, sessionID string) (*SessionLocation, error) {
	var baseDir string
	if project == "" {
		baseDir = s.BaseDir
	} else {
		baseDir = filepath.Join(s.BaseDir, project)
	}
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("find session by uuid: %w", err)
	}

	for _, issueDir := range entries {
		if !issueDir.IsDir() || strings.HasPrefix(issueDir.Name(), ".") {
			continue
		}
		issuePath := filepath.Join(baseDir, issueDir.Name())
		sessionFiles, err := os.ReadDir(issuePath)
		if err != nil {
			continue
		}
		for _, sf := range sessionFiles {
			if sf.IsDir() || sf.Name() == ".metadata.json" || !strings.HasSuffix(sf.Name(), ".json") {
				continue
			}
			path := filepath.Join(issuePath, sf.Name())
			meta, err := readSessionMeta(path)
			if err != nil {
				continue
			}
			if matchSessionID(meta.SessionID, sessionID) {
				alias := strings.TrimSuffix(sf.Name(), ".json")
				return &SessionLocation{
					Project:     project,
					IssueNumber: issueDir.Name(),
					Alias:       alias,
					Meta:        meta,
				}, nil
			}
		}
	}
	return nil, nil
}

// matchSessionID returns true if actual equals query, or if query is a prefix of
// actual with dashes removed (for short UUID matching).
func matchSessionID(actual, query string) bool {
	if actual == query {
		return true
	}
	// Strip dashes from actual for prefix comparison
	stripped := strings.ReplaceAll(actual, "-", "")
	return strings.HasPrefix(stripped, query)
}

// FindSessionByUUIDAnyProject searches all projects for a session by UUID.
func (s *MetadataStore) FindSessionByUUIDAnyProject(sessionID string) (*SessionLocation, error) {
	entries, err := os.ReadDir(s.BaseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("find session: %w", err)
	}

	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		// Try as project dir
		loc, err := s.FindSessionByUUID(e.Name(), sessionID)
		if err != nil {
			continue
		}
		if loc != nil {
			return loc, nil
		}
	}
	// Also try no-project (flat layout)
	loc, err := s.FindSessionByUUID("", sessionID)
	if err == nil && loc != nil {
		return loc, nil
	}
	return nil, nil
}

func readSessionMeta(path string) (SessionMeta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SessionMeta{}, fmt.Errorf("read session meta %s: %w", path, err)
	}
	var meta SessionMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return SessionMeta{}, fmt.Errorf("parse session meta %s: %w", path, err)
	}
	return meta, nil
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	return os.WriteFile(path, data, 0o644)
}

// writeJSONAtomic writes JSON to a temp file then renames it into place.
func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("rename temp to target: %w", err)
	}
	return nil
}
