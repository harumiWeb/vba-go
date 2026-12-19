package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRunVariantVarTypeBooleanAndNull(t *testing.T) {
	for _, tc := range []struct {
		name, assignment, entry, want string
	}{
		{"boolean-true", "value = True", "Probe", "11\n"},
		{"boolean-false", "value = False", "Probe", "11\n"},
		{"null", "value = Null", "Probe", "1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\n" +
				"Dim value As Variant\n" + tc.assignment + "\n" +
				"Probe = VarType(value)\nEnd Function\n"
			path := filepath.Join(t.TempDir(), "module.bas")
			if err := os.WriteFile(path, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", tc.entry, "--args", "[0]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want exit 0 and %q", status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
}
