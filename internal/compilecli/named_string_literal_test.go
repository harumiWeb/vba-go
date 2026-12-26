package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNamedStringLiteralOrdinaryCLI(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "named-string-literal.bas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		call, args, want, prefix string
		status                   int
	}{
		{`GapFor(quota:=n, token:="A")`, `["",9]`, "8\n", "", 0},
		{`GapFor(token:="A", quota:=n)`, `["",0]`, "-1\n", "", 0},
		{`GapFor(token:="猫😀", quota:=n)`, `["",9]`, "6\n", "", 0},
		{`GapFor(token:="", quota:=n)`, `["",9]`, "9\n", "", 0},
		{`GapFor(token:="A""B", quota:=n)`, `["",9]`, "6\n", "", 0},
		{`GapFor(quota:=n, token:="A")`, `["",-2147483648]`, "", "run.overflow: VBA runtime error 6:", 4},
		{`GapFor(token:="A")`, `["",9]`, "", "run.invalid:", 1},
		{`GapFor(token:="A", n)`, `["",9]`, "", "run.invalid:", 1},
		{`GapFor(quota:="A", token:=n)`, `["",9]`, "", "run.unsupported:", 3},
	} {
		text := strings.Replace(string(raw), `GapFor(quota:=n, token:="A")`, tc.call, 1)
		path := filepath.Join(t.TempDir(), "Literal.bas")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		status := Run([]string{"run", path, "--entry", "Main", "--args", tc.args}, &stdout, &stderr)
		if status != tc.status || stdout.String() != tc.want || !strings.HasPrefix(stderr.String(), tc.prefix) || tc.status == 0 && stderr.Len() != 0 {
			t.Fatalf("%s exit=%d stdout=%q stderr=%q", tc.call, status, stdout.String(), stderr.String())
		}
		if tc.status == 1 && strings.Contains(stderr.String(), "VBA runtime error") {
			t.Fatal("static violation acquired a guest number")
		}
		if tc.status == 4 && !strings.Contains(stderr.String(), "bytes [223,224)") {
			t.Fatalf("original helper operator %s", stderr.String())
		}
	}
}
