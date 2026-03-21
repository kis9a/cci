package cci

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfig_Default(t *testing.T) {
	dir := t.TempDir()
	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectPathPolicy != PolicyBasename {
		t.Errorf("policy=%s, want basename", cfg.ProjectPathPolicy)
	}
	if cfg.SessionIDKey != "sessionId" {
		t.Errorf("SessionIDKey=%s, want sessionId", cfg.SessionIDKey)
	}
	if cfg.ScanHeadLines != 50 {
		t.Errorf("ScanHeadLines=%d, want 50", cfg.ScanHeadLines)
	}
}

func TestLoadConfig_Custom(t *testing.T) {
	dir := t.TempDir()
	configJSON := `{
		"projectPathPolicy": "custom",
		"projectPathCustomConfig": [{"directoryPath": "/foo", "pathName": "bar"}],
		"sessionLogRoots": ["/custom/root"],
		"sessionIdKey": "session_id",
		"scanHeadLines": 100
	}`
	os.WriteFile(filepath.Join(dir, ".config"), []byte(configJSON), 0o644)

	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectPathPolicy != PolicyCustom {
		t.Errorf("policy=%s, want custom", cfg.ProjectPathPolicy)
	}
	if len(cfg.ProjectPathCustom) != 1 || cfg.ProjectPathCustom[0].PathName != "bar" {
		t.Error("custom config not loaded")
	}
	if len(cfg.SessionLogRoots) != 1 || cfg.SessionLogRoots[0] != "/custom/root" {
		t.Error("session log roots not loaded")
	}
	if cfg.SessionIDKey != "session_id" {
		t.Errorf("SessionIDKey=%s, want session_id", cfg.SessionIDKey)
	}
	if cfg.ScanHeadLines != 100 {
		t.Errorf("ScanHeadLines=%d, want 100", cfg.ScanHeadLines)
	}
}

func TestResolveProjectPath(t *testing.T) {
	tests := []struct {
		name   string
		policy ProjectPathPolicy
		custom []CustomPathEntry
		cwd    string
		want   string
	}{
		{"basename", PolicyBasename, nil, "/home/user/myproject", "myproject"},
		{"none", PolicyNone, nil, "/home/user/myproject", ""},
		{"custom exact", PolicyCustom, []CustomPathEntry{{"/foo", "bar"}}, "/foo", "bar"},
		{"custom subdir", PolicyCustom, []CustomPathEntry{{"/foo", "bar"}}, "/foo/sub/deep", "bar"},
		{"custom miss", PolicyCustom, []CustomPathEntry{{"/foo", "bar"}}, "/baz", "baz"},
		{"custom no partial", PolicyCustom, []CustomPathEntry{{"/foo", "bar"}}, "/foobar", "foobar"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{ProjectPathPolicy: tt.policy, ProjectPathCustom: tt.custom}
			got, err := ResolveProjectPath(cfg, tt.cwd)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got=%s, want=%s", got, tt.want)
			}
		})
	}
}
