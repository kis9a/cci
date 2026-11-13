package cci

import (
	"context"
	"os/exec"
	"strings"
)

// FetchIssueTitle uses gh CLI to get the title of a GitHub issue.
// Returns empty string if gh is not available or the command fails.
func FetchIssueTitle(issueNumber string) string {
	return FetchIssueTitleContext(context.Background(), issueNumber)
}

// FetchIssueTitleContext is like FetchIssueTitle but accepts a context for cancellation.
// Free-form issue keys (anything but digits) have no GitHub issue, so gh is not called.
func FetchIssueTitleContext(ctx context.Context, issueNumber string) string {
	if !isIssueNumber(issueNumber) {
		return ""
	}
	cmd := exec.CommandContext(ctx, "gh", "issue", "view", issueNumber, "--json", "title", "-q", ".title")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
