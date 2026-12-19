package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestIssue58LeaveCalculationCLIAndFailureOutput(t *testing.T) {
	writeSource := func(name, text string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const calculation = `Option Explicit
Public Function Main(ByVal actual As Long, ByVal expected As Long) As Long
    Main = Balance(actual, 12, expected)
End Function
Private Function Balance(ByVal brought As Long, ByVal earned As Long, ByVal used As Long) As Long
    Balance = brought + earned - used
End Function
`
	path := writeSource("inside.bas", calculation)
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Main", "--args", "[4,7]"}, &stdout, &stderr)
	if status != 0 || stdout.String() != "9\n" || stderr.Len() != 0 {
		t.Fatalf("leave CLI = status %d, stdout %q, stderr %q; want 9 and no error", status, stdout.String(), stderr.String())
	}

	overflow := `Option Explicit
Public Function Main(ByVal value As Long, ByVal unused As Long) As Long
    Main = Balance(value, 1, 0)
End Function
Private Function Balance(ByVal brought As Long, ByVal earned As Long, ByVal used As Long) As Long
    Balance = brought + earned - used
End Function
`
	path = writeSource("overflow.bas", overflow)
	stdout.Reset()
	stderr.Reset()
	status = runLong([]string{path, "--entry", "Main", "--args", "[2147483647,0]"}, &stdout, &stderr)
	if status == 0 || stdout.Len() != 0 {
		t.Fatalf("overflow CLI = status %d, stdout %q, stderr %q; want failure and empty stdout", status, stdout.String(), stderr.String())
	}

	publicThree := `Option Explicit
Public Function Main(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long
Main = a + b + c
End Function
`
	path = writeSource("public-three.bas", publicThree)
	stdout.Reset()
	stderr.Reset()
	status = runLong([]string{path, "--entry", "Main", "--args", "[1,2,3]"}, &stdout, &stderr)
	if status != 0 || stdout.String() != "6\n" || stderr.Len() != 0 {
		t.Fatalf("three-input CLI = status %d, stdout %q, stderr %q; want 6 and no error", status, stdout.String(), stderr.String())
	}
}
