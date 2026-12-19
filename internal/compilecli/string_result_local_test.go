package compilecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStringLocalResultOrdinaryCLI(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "string-result-local.bas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{{" A ", "A!"}, {"", "!"}, {"猫😀", "猫😀!"}} {
		file := filepath.Join(t.TempDir(), "Rows.bas")
		if err := os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal([]string{tc.input})
		want, _ := json.Marshal(tc.want)
		var stdout, stderr bytes.Buffer
		exit := Run([]string{"run", file, "--entry", "Main", "--args", string(args)}, &stdout, &stderr)
		if exit != 0 || stdout.String() != string(want)+"\n" || stderr.Len() != 0 {
			t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
		}
	}
	file := filepath.Join(t.TempDir(), "Grouped.bas")
	text := strings.Replace(string(raw), `Main & "!"`, `(Main) & "!"`, 1)
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := Run([]string{"run", file, "--entry", "Main", "--args", `["A"]`}, &stdout, &stderr)
	if exit != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") {
		t.Fatalf("grouped: %d %q %q", exit, stdout.String(), stderr.String())
	}
}
