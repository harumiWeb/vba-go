package compilecli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestIssue69ResultReadRun(t *testing.T) {
	const header = "Option Explicit\nPublic Function Tally(ByVal row As String) As Long\n"
	const tail = "\nEnd Function\n"
	for _, tc := range []struct {
		name, text, output, diagnostic string
		status                         int
	}{
		{"fixture", "", "1\n", "", 0},
		{"local", header + "Dim total As Long\nTally = total + 1" + tail, "1\n", "", 0},
		{"repeated", header + "Tally = 3\nTally = 10 - tAlLy\nTally = (Tally + Tally) * 2" + tail, "28\n", "", 0},
		{"inner", header + "Tally = Tally + (32767 + 1)" + tail, "", "run.overflow:", 4},
		{"copy", header + "Tally = Tally" + tail, "", "run.unsupported:", 3},
		{"collision", "Option Explicit\nPrivate Tally As Long\nPublic Function Tally(ByVal row As String) As Long\nTally = Tally + 1" + tail, "", "run.invalid:", 1},
		{"depth", header + "Tally = Tally(row) + Tally" + tail, "", "run.call_depth_limit:", 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join("..", "compile", "testdata", "issue69-long-result-read.bas")
			if tc.text != "" {
				path = issue68WriteSource(t, tc.text)
			}
			var stdout, stderr bytes.Buffer
			status := Run([]string{"run", path, "--entry", "Tally", "--args", "[\"x\"]"}, &stdout, &stderr)
			if status != tc.status || stdout.String() != tc.output || !strings.HasPrefix(stderr.String(), tc.diagnostic) ||
				tc.status == 0 && stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
			}
		})
	}
}
