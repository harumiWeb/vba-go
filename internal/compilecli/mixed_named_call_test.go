package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMixedNamedOrdinaryCLI(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "mixed-named-string-long.bas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		call, args, want, prefix string
		status                   int
	}{
		{"GapFor(QuOtA:=n, ToKeN:=row)", `["ABC",9]`, "6\n", "", 0},
		{"GapFor(row, quota:=n)", `["日本😀",9]`, "5\n", "", 0},
		{"GapFor(token:=row, quota:=n)", `["",9]`, "9\n", "", 0},
		{"GapFor(QuOtA:=n, ToKeN:=row)", `["A",-2147483648]`, "", "run.overflow: VBA runtime error 6:", 4},
		{"GapFor(token:=row, n)", `["ABC",9]`, "", "run.invalid:", 1},
		{"GapFor(token:=row)", `["ABC",9]`, "", "run.invalid:", 1},
		{"GapFor(row, quota:=n, ToKeN:=row)", `["ABC",9]`, "", "run.invalid:", 1},
		{"GapFor(token:=row, other:=n)", `["ABC",9]`, "", "run.invalid:", 1},
		{"GapFor(token:=row, quota:=1)", `["ABC",9]`, "", "run.unsupported:", 3},
	} {
		text := strings.Replace(string(raw), "GapFor(QuOtA:=n, ToKeN:=row)", tc.call, 1)
		path := filepath.Join(t.TempDir(), "Rows.bas")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		status := Run([]string{"run", path, "--entry", "RowGap", "--args", tc.args}, &stdout, &stderr)
		if status != tc.status || stdout.String() != tc.want || !strings.HasPrefix(stderr.String(), tc.prefix) || tc.status == 0 && stderr.Len() != 0 {
			t.Fatalf("%s: exit=%d out=%q err=%q", tc.call, status, stdout.String(), stderr.String())
		}
		if tc.status == 1 && strings.Contains(stderr.String(), "VBA runtime error") {
			t.Fatal("static invalid input acquired guest error number")
		}
		if tc.status == 4 && !strings.Contains(stderr.String(), "bytes [227,228)") {
			t.Fatalf("helper operator: %s", stderr.String())
		}
	}
}
