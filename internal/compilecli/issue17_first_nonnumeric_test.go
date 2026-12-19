package compilecli

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestRunFirstNonNumericFieldThroughNormalCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue17-first-nonnumeric.bas")
	for _, tc := range []struct {
		name, row, want string
	}{
		{"all-numeric-returns-after-loop", "10,20,30", "0\n"},
		{"first-field-is-nonnumeric", "bad,20,30", "1\n"},
		{"middle-field-reports-first-nonnumeric", "10,bad,also-bad", "2\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := []string{
				path,
				"--entry", "FirstNonNumericField",
				"--args", `[` + `"` + tc.row + `"` + `]`,
			}
			status := runLong(args, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("vba run row %q = status %d, stdout %q, stderr %q; want %q", tc.row, status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
}
