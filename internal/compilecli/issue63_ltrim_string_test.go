package compilecli

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestIssue63LTrimStringThroughNormalCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue63-ltrim-fixed-width.bas")
	for _, tc := range []struct{ args, want string }{
		{`["  TEXT  "]`, `"TEXT  "` + "\n"},
		{`["  A B"]`, `"A B"` + "\n"},
		{`[""]`, `""` + "\n"},
		{`["   "]`, `""` + "\n"},
		{`["X  "]`, `"X  "` + "\n"},
		{`["  \tY "]`, `"\tY "` + "\n"},
		{"[\"  \u00a0Z \"]", "\"\u00a0Z \"\n"},
		{"[\"  字幕😀  \"]", "\"字幕😀  \"\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Main", "--args", tc.args}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("vba run Main args %s = status %d, stdout %q, stderr %q; want %q", tc.args, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}
