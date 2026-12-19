package compilecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrimActualOrdinaryCLI(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "trim-actual.bas"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "Rows.bas")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		arg  string
		want string
	}{{" A ", "1\n"}, {"", "0\n"}, {"猫😀", "3\n"}} {
		args, _ := json.Marshal([]string{tc.arg})
		var stdout, stderr bytes.Buffer
		exit := Run([]string{"run", file, "--entry", "Main", "--args", string(args)}, &stdout, &stderr)
		if exit != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
		}
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(raw), "Trim$(row)", "Len(row)", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := Run([]string{"run", file, "--entry", "Main", "--args", `["A"]`}, &stdout, &stderr)
	if exit != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") {
		t.Fatalf("Len exclusion: %d %q %q", exit, stdout.String(), stderr.String())
	}
}
