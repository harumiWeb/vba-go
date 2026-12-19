package compilecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStringResultChainOrdinaryCLI(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "string-result-chain.bas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{{" A B ", "[A B]"}, {"", "[]"}, {" 日本😀 ", "[日本😀]"}} {
		file := filepath.Join(t.TempDir(), "Rows.bas")
		if err := os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal([]string{tc.input})
		want, _ := json.Marshal(tc.want)
		var stdout, stderr bytes.Buffer
		status := Run([]string{"run", file, "--entry", "TagRow", "--args", string(args)}, &stdout, &stderr)
		if status != 0 || stdout.String() != string(want)+"\n" || stderr.Len() != 0 {
			t.Fatalf("exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
		}
	}
	// Two result leaves remain outside the finite contract.
	text := strings.Replace(string(raw), "\"[\" & TagRow & \"]\"", "TagRow & TagRow", 1)
	file := filepath.Join(t.TempDir(), "Excluded.bas")
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := Run([]string{"run", file, "--entry", "TagRow", "--args", "[\"A\"]"}, &stdout, &stderr)
	if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") {
		t.Fatalf("excluded: %d %q %q", status, stdout.String(), stderr.String())
	}
}
