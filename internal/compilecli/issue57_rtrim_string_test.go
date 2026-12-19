package compilecli

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestIssue57RTrimStringThroughNormalCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue57-rtrim-fixed-width.bas")
	for _, tc := range []struct{ args, want string }{
		{`["  A  "]`, `"  A"` + "\n"},
		{`[""]`, `""` + "\n"},
		{`[" "]`, `""` + "\n"},
		{`["     "]`, `""` + "\n"},
		{`[" A B  "]`, `" A B"` + "\n"},
		{`["\t A\t "]`, `"\t A\t"` + "\n"},
		{"[\" A　 \"]", "\" A　\"\n"},
		{"[\"  😀 \"]", "\"  😀\"\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Main", "--args", tc.args}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("vba run Main args %s = status %d, stdout %q, stderr %q; want %q", tc.args, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}
