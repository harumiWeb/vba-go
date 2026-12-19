package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormalSelectorOrdinaryCLI(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "formal-string-selector.bas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ args, want string }{
		{`["A"]`, "3\n"}, {`["a"]`, "7\n"}, {`[""]`, "7\n"}, {`[" A "]`, "7\n"}, {`["Ａ"]`, "7\n"}, {`["😀"]`, "7\n"},
	} {
		path := filepath.Join(t.TempDir(), "Rows.bas")
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		var out, fail bytes.Buffer
		status := Run([]string{"run", path, "--entry", "RateRow", "--args", tc.args}, &out, &fail)
		if status != 0 || out.String() != tc.want || fail.Len() != 0 {
			t.Fatalf("normal CLI %s: %d %q %q", tc.args, status, out.String(), fail.String())
		}
	}
	for _, text := range []string{
		strings.Replace(string(raw), "ByVal row As String", "ByRef row As String", 1),
		"Option Explicit\nPublic Function Entry(ByVal text As String) As Long\nEntry = RateRow(text)\nEnd Function\n" + strings.TrimPrefix(string(raw), "Option Explicit\n"),
	} {
		path := filepath.Join(t.TempDir(), "Boundary.bas")
		if err = os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		entry := "RateRow"
		if strings.Contains(text, "Function Entry") {
			entry = "Entry"
		}
		var out, fail bytes.Buffer
		status := Run([]string{"run", path, "--entry", entry, "--args", `["A"]`}, &out, &fail)
		if status != 3 || out.Len() != 0 || !strings.HasPrefix(fail.String(), "run.unsupported:") {
			t.Fatalf("boundary CLI: %d %q %q", status, out.String(), fail.String())
		}
	}
}
