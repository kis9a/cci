package cci

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// agentsTimeout bounds "claude agents --json", so a hung claude cannot stall
// cci list.
const agentsTimeout = 10 * time.Second

// AgentInfo is one entry of "claude agents --json": a running (interactive or
// background) Claude Code session.
type AgentInfo struct {
	ID        string `json:"id,omitempty"`
	SessionID string `json:"sessionId"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind,omitempty"`
	State     string `json:"state,omitempty"`
	Status    string `json:"status,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	PID       int    `json:"pid,omitempty"`
	StartedAt int64  `json:"startedAt,omitempty"`
}

// listAgentJSON is the "agent" object attached to a session in cci list --json.
type listAgentJSON struct {
	Name   string `json:"name,omitempty"`
	Kind   string `json:"kind,omitempty"`
	State  string `json:"state,omitempty"`
	Status string `json:"status,omitempty"`
	Cwd    string `json:"cwd,omitempty"`
}

func (ag AgentInfo) toJSON() *listAgentJSON {
	return &listAgentJSON{Name: ag.Name, Kind: ag.Kind, State: ag.State, Status: ag.Status, Cwd: ag.Cwd}
}

// runClaudeAgents runs "claude agents --json" and returns its stdout.
func runClaudeAgents(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, agentsTimeout)
	defer cancel()
	cmd := ExecCommandContext(ctx, "claude", "agents", "--json")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("claude agents --json: %w: %s", err, firstLine(msg))
		}
		return nil, fmt.Errorf("claude agents --json: %w", err)
	}
	return out, nil
}

// loadAgents returns the running agents keyed by session ID.
func (a *App) loadAgents(ctx context.Context) (map[string]AgentInfo, error) {
	run := a.agentsFunc
	if run == nil {
		run = runClaudeAgents
	}
	out, err := run(ctx)
	if err != nil {
		return nil, err
	}
	var agents []AgentInfo
	if err := json.Unmarshal(out, &agents); err != nil {
		return nil, fmt.Errorf("parse claude agents --json: %w", err)
	}
	bySession := make(map[string]AgentInfo, len(agents))
	for _, ag := range agents {
		if ag.SessionID != "" {
			bySession[ag.SessionID] = ag
		}
	}
	return bySession, nil
}

// agentLabel renders an agent for the human list, e.g. "[bg working] /path".
func agentLabel(ag AgentInfo) string {
	var tags []string
	switch ag.Kind {
	case "background":
		tags = append(tags, "bg")
	case "":
	default:
		tags = append(tags, ag.Kind)
	}
	if ag.State != "" {
		tags = append(tags, ag.State)
	}
	if ag.Status != "" && ag.Status != ag.State {
		tags = append(tags, ag.Status)
	}
	label := "[" + strings.Join(tags, " ") + "]"
	if ag.Cwd != "" {
		label += " " + ag.Cwd
	}
	return label
}
