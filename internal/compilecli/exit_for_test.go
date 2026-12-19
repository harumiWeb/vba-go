package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRunExitForSentinelThroughNormalCLI(t *testing.T) {
	const source = `Option Explicit
Public Function Scan(ByVal limit As Long) As Long
Dim i As Long
Dim total As Long
For i = 1 To limit
If i = 3 Then
Exit For
End If
total = total + i
Next i
Scan = total
End Function
`
	path := filepath.Join(t.TempDir(), "exit-for.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ argument, want string }{
		{"5", "3\n"}, // Sentinel hit returns the partial sum after Next.
		{"1", "1\n"}, // No hit returns the complete sum after Next.
		{"0", "0\n"}, // Zero-iteration loop still reaches the following statement.
	} {
		t.Run(tc.argument, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Scan", "--args", "[" + tc.argument + "]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("run exit=%d stdout=%q stderr=%q; want %q", status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
}
