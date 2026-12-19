// Package testfixture builds edited semantic test inputs from fixed fixtures.
// Do not use it for tests of original bytes, source hashes, or source positions.
package testfixture

import (
	"fmt"
	"strings"
	"testing"
)

// ReplaceOnce normalizes CRLF to LF and requires one effective source edit.
// The original fixture is unchanged; old and replacement are LF snippets.
func ReplaceOnce(t testing.TB, source, old, replacement string) string {
	t.Helper()
	changed, err := replaceOnce(source, old, replacement)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func replaceOnce(source, old, replacement string) (string, error) {
	fixed := strings.ReplaceAll(source, "\r\n", "\n")
	if old == "" {
		return "", fmt.Errorf("fixture edit target must not be empty")
	}
	if count := strings.Count(fixed, old); count != 1 {
		return "", fmt.Errorf("fixture edit target occurs %d times, want exactly once: %q", count, old)
	}
	changed := strings.Replace(fixed, old, replacement, 1)
	if changed == fixed {
		return "", fmt.Errorf("fixture edit did not change source: %q", old)
	}
	return changed, nil
}
