package testfixture

import (
	"strings"
	"testing"
)

func TestReplaceOnceLineEndings(t *testing.T) {
	for _, newline := range []struct{ name, eol string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		t.Run(newline.name, func(t *testing.T) {
			source := "' 日本語😀" + newline.eol + "first" + newline.eol + "second" + newline.eol
			got := ReplaceOnce(t, source, "first\nsecond", "first: second")
			if want := "' 日本語😀\nfirst: second\n"; got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func TestReplaceOnceRejectsInvalidEdits(t *testing.T) {
	for _, newline := range []struct{ name, eol string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		for _, tc := range []struct{ name, source, old, replacement, message string }{
			{"missing", "first\nsecond\n", "absent", "changed", "occurs 0 times"},
			{"duplicate", "first\nfirst\n", "first\n", "changed\n", "occurs 2 times"},
			{"no-op", "first\nsecond\n", "first\n", "first\n", "did not change source"},
			{"empty", "first\n", "", "changed", "must not be empty"},
		} {
			t.Run(newline.name+"/"+tc.name, func(t *testing.T) {
				got, err := replaceOnce(strings.ReplaceAll(tc.source, "\n", newline.eol), tc.old, tc.replacement)
				if err == nil || !strings.Contains(err.Error(), tc.message) || got != "" {
					t.Fatalf("got (%q, %v), want explicit failure containing %q", got, err, tc.message)
				}
			})
		}
	}
}
