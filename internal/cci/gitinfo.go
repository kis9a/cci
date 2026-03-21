package cci

import (
	"context"
	"os/exec"
	"strings"
)

// DetectGitInfo gathers git context from the current working directory.
func DetectGitInfo(cwd string) *GitInfo {
	return DetectGitInfoContext(context.Background(), cwd)
}

// DetectGitInfoContext is like DetectGitInfo but accepts a context for cancellation.
func DetectGitInfoContext(ctx context.Context, cwd string) *GitInfo {
	root := gitCmdCtx(ctx, cwd, "rev-parse", "--show-toplevel")
	if root == "" {
		return nil
	}
	branch := gitCmdCtx(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	commit := gitCmdCtx(ctx, cwd, "rev-parse", "--short", "HEAD")
	return &GitInfo{
		Root:   root,
		Branch: branch,
		Commit: commit,
	}
}

func gitCmdCtx(ctx context.Context, cwd string, args ...string) string {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
