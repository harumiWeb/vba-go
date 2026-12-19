package compilecli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRunLongCompoundBooleanConditions(t *testing.T) {
	for _, tc := range []struct {
		expression string
		want       int
	}{
		{"False And True", 0}, {"True And True", 1},
		{"False Or False", 0}, {"False Or True", 1},
		{"Not True Or False And True", 0},
		{"1 < 2 And 3 < 4 Or False", 1},
		{"True Or 1 = 2", 1},
		{"True Or False And 1 = 2", 1},
		{"(True Or False) And False", 0},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\nIf " + tc.expression + " Then\nProbe = 1\nElse\nProbe = 0\nEnd If\nEnd Function\n"
			path := filepath.Join(t.TempDir(), "logical.bas")
			if err := os.WriteFile(path, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Probe", "--args", "[0]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != fmt.Sprintf("%d\n", tc.want) || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want %d", status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
}
