package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRunExitDoThroughNormalCLI(t *testing.T) {
	const source = `Option Explicit
Public Function StopAtSentinel(ByVal limit As Long) As Long
Dim i As Long
Do While i < limit
If i = 2 Then
Exit Do
End If
i = i + 1
Loop
StopAtSentinel = i
End Function
`
	path := filepath.Join(t.TempDir(), "exit-do.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ argument, want string }{
		{"0", "0\n"}, // The precondition is false before the body.
		{"1", "1\n"}, // Exit is untaken; condition is reevaluated normally.
		{"5", "2\n"}, // Exit resumes after Loop and skips the body tail.
	} {
		t.Run(tc.argument, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "StopAtSentinel", "--args", "[" + tc.argument + "]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("run exit=%d stdout=%q stderr=%q; want %q", status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
}

func TestRunDoUntilThroughNormalCLI(t *testing.T) {
	const source = `Option Explicit
Public Function CountUntil(ByVal limit As Long) As Long
Dim i As Long
Do Until i >= limit
i = i + 1
Loop
CountUntil = i
End Function
`
	path := filepath.Join(t.TempDir(), "do-until.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ argument, want string }{{"0", "0\n"}, {"1", "1\n"}, {"4", "4\n"}} {
		t.Run(tc.argument, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "CountUntil", "--args", "[" + tc.argument + "]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("run exit=%d stdout=%q stderr=%q; want %q", status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
}
