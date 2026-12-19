package compilecli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
)

const issue61Source = `Option Explicit
Public Function Main(ByVal row As String) As Long
    If BlankField(row) Then
        Main = 1
    Else
        Main = 0
    End If
End Function
Private Function BlankField(ByVal token As String) As Boolean
    BlankField = Len(Trim$(token)) = 0
End Function
`

func TestIssue61PrivateStringBooleanIfThroughNormalCLI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blank.bas")
	if err := os.WriteFile(path, []byte(issue61Source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{{"", "1\n"}, {"   ", "1\n"}, {" A ", "0\n"}, {"0", "0\n"}, {"日本語", "0\n"}} {
		args, err := json.Marshal([]string{tc.input})
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Main", "--args", string(args)}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Fatalf("Main(%q) CLI = status %d stdout=%q stderr=%q; want %q", tc.input, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestIssue61FixedExternalBlankSourceThroughCLIAndTypedAPI(t *testing.T) {
	path := `C:\temp\vba-go-380-e1b6f80d\blank.bas`
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			t.Skip("fixed external task source is not present on this machine")
		}
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if text != issue61Source {
		t.Fatal("fixed external source differs from the Issue 61 fixture")
	}
	input := compile.Input{ProjectName: "Issue61", ModuleName: "BlankFieldModule", Text: string(data), AttributesKnownEmpty: true}
	for _, tc := range []struct {
		value, want string
		long        int32
	}{
		{"", "1\n", 1}, {"   ", "1\n", 1}, {" A ", "0\n", 0}, {"0", "0\n", 0}, {"日本語", "0\n", 0},
	} {
		api, apiErr := compile.ExecuteFunction(context.Background(), input, "Main", []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentString, String: tc.value}}, 10000, compile.ExecutionCheckRuntime)
		if apiErr != nil || api.Value.Type != "Long" || api.Value.Long != tc.long {
			t.Fatalf("fixed source typed Main(%q) = %+v, %v; want Long %d", tc.value, api.Value, apiErr, tc.long)
		}
		arguments, marshalErr := json.Marshal([]string{tc.value})
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Main", "--args", string(arguments)}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Fatalf("fixed source CLI Main(%q) = %d, %q, %q; want %q", tc.value, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestIssue61InvalidStringHelperCLIHasNoStdout(t *testing.T) {
	text := `Option Explicit
Public Function Main(ByVal count As Long) As Long
    If BlankField(count) Then
        Main = 1
    End If
End Function
Private Function BlankField(ByVal token As String) As Boolean
    BlankField = (token = "")
End Function
`
	path := filepath.Join(t.TempDir(), "wrong-type.bas")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Main", "--args", "[1]"}, &stdout, &stderr)
	if status != 1 || stdout.Len() != 0 || stderr.Len() == 0 {
		t.Fatalf("mismatched String helper CLI = status %d stdout=%q stderr=%q; want compile rejection and empty stdout", status, stdout.String(), stderr.String())
	}
}
