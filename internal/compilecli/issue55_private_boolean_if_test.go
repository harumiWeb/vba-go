package compilecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestIssue55PrivateBooleanHelperThroughNormalCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "shift.bas")
	for _, tc := range []struct{ argument, want string }{
		{"479", "0\n"}, {"480", "0\n"}, {"481", "2\n"}, {"510", "60\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "pAy", "--args", "[" + tc.argument + "]"}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Fatalf("run Pay(%s) = status %d stdout=%q stderr=%q; want %q", tc.argument, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestIssue55PrivateBooleanHelperOverflowHasNoCLIResult(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "shift.bas"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), "Extra = n > 480", "Extra = (n + 1) > 480", 1)
	path := filepath.Join(t.TempDir(), "overflow.bas")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Pay", "--args", "[2147483647]"}, &stdout, &stderr)
	operator := strings.Index(text, "n + 1") + 2
	wantSpan := path + " bytes [" + strconv.Itoa(operator) + "," + strconv.Itoa(operator+1) + ")"
	if status != 4 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.overflow: VBA runtime error 6: Long overflow") || !strings.Contains(stderr.String(), wantSpan) {
		t.Fatalf("overflow CLI = status %d stdout=%q stderr=%q; want guest Error 6 at %q and empty stdout", status, stdout.String(), stderr.String(), wantSpan)
	}
}

func TestIssue55OutOfScopeBooleanContextsAreRuntimeUnsupportedWithoutResult(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "shift.bas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, from, to, context string }{
		{"Do Until", "If Extra(minutes) Then", "Do Until Extra(minutes)\nExit Do\nLoop\nIf False Then", "Do Until Extra(minutes)\nExit Do\nLoop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(string(data), tc.from, tc.to, 1)
			path := filepath.Join(t.TempDir(), "unsupported.bas")
			if err := os.WriteFile(path, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Pay", "--args", "[510]"}, &stdout, &stderr)
			if status != 3 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.unsupported:") {
				t.Fatalf("%s CLI = status %d stdout=%q stderr=%q; want unsupported and empty stdout", tc.name, status, stdout.String(), stderr.String())
			}
			location := path + " bytes ["
			at := strings.Index(stderr.String(), location)
			if at < 0 {
				t.Fatalf("%s unsupported error has no original source location: %q", tc.name, stderr.String())
			}
			bounds := stderr.String()[at+len(location):]
			comma := strings.IndexByte(bounds, ',')
			close := strings.IndexByte(bounds, ')')
			if comma < 0 || close < comma {
				t.Fatalf("%s malformed source location: %q", tc.name, stderr.String())
			}
			start, parseErr := strconv.Atoi(bounds[:comma])
			if parseErr != nil {
				t.Fatalf("%s malformed source start: %q", tc.name, bounds)
			}
			end, parseErr := strconv.Atoi(bounds[comma+1 : close])
			if parseErr != nil || start < 0 || end <= start || end > len(text) {
				t.Fatalf("%s malformed source range: %q", tc.name, bounds[:close+1])
			}
			contextStart := strings.Index(text, tc.context)
			if contextStart < 0 || start < contextStart || end > contextStart+len(tc.context) || text[start:end] == "" {
				t.Fatalf("%s unsupported error span [%d,%d) = %q; want location within %q", tc.name, start, end, text[start:end], tc.context)
			}
		})
	}
}

func TestIssue66PrivateBooleanHelperOrThroughNormalCLI(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "shift.bas"))
	if err != nil {
		t.Fatal(err)
	}
	original := string(data)
	text := strings.Replace(original, "If Extra(minutes) Then", "If Extra(minutes) Or True Then", 1)
	if text == original {
		t.Fatal("Or fixture did not change")
	}
	path := filepath.Join(t.TempDir(), "or.bas")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ argument, want string }{
		{"510", "60\n"}, {"479", "-2\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Pay", "--args", "[" + tc.argument + "]"}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Fatalf("run Pay(%s) with Or = status %d stdout=%q stderr=%q; want %q", tc.argument, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestIssue55StringPrivateBooleanFormalAcceptsOnlyMatchingStringActual(t *testing.T) {
	for _, tc := range []struct {
		name, actual, want string
		status             int
	}{
		{"matching String actual", `"extra"`, "1\n", 0},
		{"Long actual", "minutes", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := `Option Explicit
Public Function Pay(ByVal minutes As Long) As Long
    If Extra(` + tc.actual + `) Then
        Pay = 1
    Else
        Pay = 0
    End If
End Function
Private Function Extra(ByVal n As String) As Boolean
    Extra = (n = "extra")
End Function
`
			path := filepath.Join(t.TempDir(), "string-helper.bas")
			if err := os.WriteFile(path, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Pay", "--args", "[510]"}, &stdout, &stderr)
			if status != tc.status || stdout.String() != tc.want || (tc.status == 0 && stderr.Len() != 0) || (tc.status != 0 && (stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.invalid: source has proved compile violations"))) {
				t.Fatalf("String formal CLI = status %d stdout=%q stderr=%q; want exit %d and stdout %q", status, stdout.String(), stderr.String(), tc.status, tc.want)
			}
		})
	}
}

func TestIssue55PublicBooleanLongFunctionEntryIsRuntimeUnsupportedWithoutResult(t *testing.T) {
	text := `Option Explicit
Public Function Extra(ByVal n As Long) As Boolean
    Extra = n > 480
End Function
`
	path := filepath.Join(t.TempDir(), "public-boolean.bas")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Extra", "--args", "[510]"}, &stdout, &stderr)
	want := "run.unsupported: Function result type is outside the selected entry or private helper signature"
	booleanStart := strings.Index(text, "Boolean")
	wantSpan := path + " bytes [" + strconv.Itoa(booleanStart) + "," + strconv.Itoa(booleanStart+len("Boolean")) + ")"
	if status != 3 || stdout.Len() != 0 || !strings.Contains(stderr.String(), want) || !strings.Contains(stderr.String(), wantSpan) {
		t.Fatalf("Public Boolean(Long) entry CLI = status %d stdout=%q stderr=%q; want exit 3, empty stdout, %q at %q", status, stdout.String(), stderr.String(), want, wantSpan)
	}
}
