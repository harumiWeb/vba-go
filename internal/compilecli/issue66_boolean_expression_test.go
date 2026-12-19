package compilecli

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestIssue66OrdinaryCLIBooleanHelpers(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue66-boolean-expression.bas")
	run := func(entry, args, want string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := Run([]string{"run", path, "--entry", entry, "--args", args}, &stdout, &stderr)
		if code != 0 || stdout.String() != want || stderr.Len() != 0 {
			t.Fatalf("%s(%s): code %d, out %q, err %q; want %q", entry, args, code, stdout.String(), stderr.String(), want)
		}
	}
	for _, entry := range []string{"Main", "InlineCheck", "DirectCheck"} {
		run(entry, "[-1]", "0\n")
		run(entry, "[0]", "1\n")
		run(entry, "[1]", "1\n")
	}
	run("BooleanResult", "[]", "true\n")
	run("StringCheck", `[""]`, "0\n")
	run("StringCheck", `["   "]`, "0\n")
	run("StringCheck", `["日本語"]`, "1\n")
}
