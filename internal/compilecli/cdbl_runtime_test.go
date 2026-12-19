package compilecli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunCDblNullUsesRuntimeErrorExit(t *testing.T) {
	const sourceText = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = Null\nvalue = CDbl(value)\nProbe = 0\nEnd Function\n"
	path := filepath.Join(t.TempDir(), "cdbl-null.bas")
	if err := os.WriteFile(path, []byte(sourceText), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Probe", "--args", "[0]"}, &stdout, &stderr)
	if status != 8 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("run.runtime_error: VBA runtime error 94: Invalid use of Null")) {
		t.Fatalf("runLong CDbl Null = status %d, stdout %q, stderr %q", status, stdout.String(), stderr.String())
	}
}

func TestRunCDblExponentStringFromItem229(t *testing.T) {
	const sourceText = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = \"1.25E+3\"\nvalue = CDbl(value)\nProbe = VarType(value)\nEnd Function\n"
	path := filepath.Join(t.TempDir(), "cdbl-exponent.bas")
	if err := os.WriteFile(path, []byte(sourceText), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Probe", "--args", "[0]"}, &stdout, &stderr)
	if status != 0 || stdout.String() != "5\n" || stderr.Len() != 0 {
		t.Fatalf("runLong CDbl exponent = status %d, stdout %q, stderr %q; want Long VARTYPE 5", status, stdout.String(), stderr.String())
	}
}

func TestRunCDblNonnumericStringsFromItem229UseTypeMismatch(t *testing.T) {
	for _, input := range []string{"", "abc"} {
		t.Run(input, func(t *testing.T) {
			sourceText := "Option Explicit\n' preceding 😀\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = " + `"` + input + `"` + "\nvalue = CDbl(value)\nProbe = 0\nEnd Function\n"
			path := filepath.Join(t.TempDir(), "cdbl-nonnumeric.bas")
			if err := os.WriteFile(path, []byte(sourceText), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Probe", "--args", "[0]"}, &stdout, &stderr)
			if status != 8 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("VBA runtime error 13: Type mismatch")) {
				t.Fatalf("runLong CDbl(%q) = status %d, stdout %q, stderr %q; want guest runtime error 13", input, status, stdout.String(), stderr.String())
			}
			wantStart := strings.Index(sourceText, "CDbl(value)")
			wantRange := fmt.Sprintf("%s bytes [%d,%d)", path, wantStart, wantStart+len("CDbl(value)"))
			if !bytes.Contains(stderr.Bytes(), []byte(wantRange)) {
				t.Fatalf("runLong CDbl(%q) stderr = %q; want original byte range %q", input, stderr.String(), wantRange)
			}
		})
	}
}
