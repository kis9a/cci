package cci

import (
	"errors"
	"fmt"
	"regexp"
)

// ErrInvalidIssueKey is returned for an issue key that cannot be used as a
// directory name under CCI_BASE.
var ErrInvalidIssueKey = errors.New("invalid issue key")

// An issue key is either a GitHub issue number ("123") or any free-form label
// for work without an issue ("refactor-auth", "spike_2026.11"). It becomes a
// directory name, so it must start with a letter or digit (ruling out ".",
// ".." and hidden names) and contain no path separators.
var issueKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

var issueNumberPattern = regexp.MustCompile(`^[0-9]+$`)

// ValidateIssueKey reports whether key is usable as an issue key.
func ValidateIssueKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w: empty", ErrInvalidIssueKey)
	}
	if !issueKeyPattern.MatchString(key) {
		return fmt.Errorf("%w: %q (use letters, digits, '.', '_' or '-', starting with a letter or digit, max 128 chars)", ErrInvalidIssueKey, key)
	}
	return nil
}

// isIssueNumber reports whether key refers to a GitHub issue number.
func isIssueNumber(key string) bool {
	return issueNumberPattern.MatchString(key)
}
