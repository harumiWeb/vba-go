package compilecli

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestIssue65NormalCLIStringHelperAndInline(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue65-private-string-result.bas")
	for _, tc := range []struct{ args, want string }{
		{`[""]`, "\"\"\n"}, {`["   "]`, "\"\"\n"},
		{`["  TYO 42  "]`, "\"TYO 42\"\n"},
		{`[" \tA\t "]`, "\"\\tA\\t\"\n"},
		{`[" \u00a0A\u00a0 "]`, "\"\u00a0A\u00a0\"\n"},
		{`[" 日本語😀 "]`, "\"日本語😀\"\n"},
		{`[" \"x\"\\\n "]`, "\"\\\"x\\\"\\\\\\n\"\n"},
	} {
		for _, entry := range []string{"Main", "Inline", "Nested"} {
			var stdout, stderr bytes.Buffer
			code := Run([]string{"run", path, "--entry", entry, "--args", tc.args}, &stdout, &stderr)
			if code != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("%s(%s): code %d, out %q, err %q; want %q", entry, tc.args, code, stdout.String(), stderr.String(), tc.want)
			}
		}
	}
}
