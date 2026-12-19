package compilecli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestIssue48TrimStringThroughNormalCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue48-trim-string.bas")
	for _, tc := range []struct{ entry, args, want string }{
		{"TrimField", `["  TYO 42  "]`, `"TYO 42"` + "\n"},
		{"TrimField", `["TYO 42"]`, `"TYO 42"` + "\n"},
		{"TrimField", `[""]`, `""` + "\n"},
		{"TrimField", `["   "]`, `""` + "\n"},
		{"TrimField", `[" \tTYO 42\t "]`, `"\tTYO 42\t"` + "\n"},
		{"SecondTrimmedField", `["A,TYO 42,C"]`, `"TYO 42"` + "\n"},
		{"SecondTrimmedField", `["A,  TYO 42  ,C"]`, `"TYO 42"` + "\n"},
		{"SecondTrimmedField", `["A,,C"]`, `""` + "\n"},
		{"ExistingLeft", `["abc"]`, `"ab"` + "\n"},
		{"ExistingRight", `["abc"]`, `"bc"` + "\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", tc.entry, "--args", tc.args}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("vba run %s args %s = status %d, stdout %q, stderr %q; want %q", tc.entry, tc.args, status, stdout.String(), stderr.String(), tc.want)
		}
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "MissingTrimmedField", "--args", `["A"]`}, &stdout, &stderr)
	if status != 8 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.runtime_error: VBA runtime error 9: Subscript out of range") {
		t.Fatalf("missing field CLI = status %d, stdout %q, stderr %q; want indexed guest Error 9", status, stdout.String(), stderr.String())
	}
}
