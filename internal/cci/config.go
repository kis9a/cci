package cci

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ProjectPathPolicy determines how project paths are resolved.
type ProjectPathPolicy string

const (
	PolicyBasename ProjectPathPolicy = "basename"
	PolicyNone     ProjectPathPolicy = "none"
	PolicyCustom   ProjectPathPolicy = "custom"
)

// CustomPathEntry maps a directory path to a custom path name.
type CustomPathEntry struct {
	DirectoryPath string `json:"directoryPath"`
	PathName      string `json:"pathName"`
}

// Config represents the CCI configuration.
type Config struct {
	ProjectPathPolicy ProjectPathPolicy `json:"projectPathPolicy"`
	ProjectPathCustom []CustomPathEntry `json:"projectPathCustomConfig,omitempty"`
	SessionLogRoots   []string          `json:"sessionLogRoots,omitempty"`
	SessionIDKey      string            `json:"sessionIdKey,omitempty"`
	ScanHeadLines     int               `json:"scanHeadLines,omitempty"`
	MaxLineSizeBytes  int               `json:"maxLineSizeBytes,omitempty"`
}

// DefaultConfig returns a config with sensible defaults.
func DefaultConfig() Config {
	return Config{
		ProjectPathPolicy: PolicyBasename,
		SessionIDKey:      "sessionId",
		ScanHeadLines:     50,
		MaxLineSizeBytes:  10 * 1024 * 1024, // 10MB
		SessionLogRoots:   defaultSessionLogRoots(),
	}
}

func defaultSessionLogRoots() []string {
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil
	}
	return []string{filepath.Join(home, ".claude", "projects")}
}

// LoadConfig loads the configuration from CCI_BASE/.config.
func LoadConfig(base string) (Config, error) {
	cfg := DefaultConfig()
	path := filepath.Join(base, ".config")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			applyEnvOverrides(&cfg)
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config: %w", err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	if cfg.SessionIDKey == "" {
		cfg.SessionIDKey = "sessionId"
	}
	if cfg.ScanHeadLines == 0 {
		cfg.ScanHeadLines = 50
	}
	if cfg.MaxLineSizeBytes == 0 {
		cfg.MaxLineSizeBytes = 10 * 1024 * 1024
	}
	if len(cfg.SessionLogRoots) == 0 {
		cfg.SessionLogRoots = defaultSessionLogRoots()
	}
	applyEnvOverrides(&cfg)
	return cfg, nil
}

// applyEnvOverrides overrides config fields from environment variables.
func applyEnvOverrides(cfg *Config) {
	if v := os.Getenv("CCI_SESSION_LOG_ROOTS"); v != "" {
		cfg.SessionLogRoots = strings.Split(v, ":")
	}
}

// ResolveCCIBase returns CCI_BASE from environment or default.
func ResolveCCIBase() string {
	if v := os.Getenv("CCI_BASE"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cci")
}

// ResolveProjectPath returns the project directory name based on policy.
func ResolveProjectPath(cfg Config, cwd string) (string, error) {
	switch cfg.ProjectPathPolicy {
	case PolicyBasename:
		return filepath.Base(cwd), nil
	case PolicyNone:
		return "", nil
	case PolicyCustom:
		cwdClean := filepath.Clean(cwd)
		sep := string(filepath.Separator)
		for _, entry := range cfg.ProjectPathCustom {
			dirClean := filepath.Clean(entry.DirectoryPath)
			if cwdClean == dirClean || strings.HasPrefix(cwdClean+sep, dirClean+sep) {
				return entry.PathName, nil
			}
		}
		return filepath.Base(cwd), nil
	default:
		return filepath.Base(cwd), nil
	}
}
