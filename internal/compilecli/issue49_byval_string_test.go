package compilecli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
)

func TestIssue49ByValStringInternalFunctionCLIAndTypedAPI(t *testing.T) {
	for _, test := range []struct {
		module, entry, input string
		want                 int64
	}{
		{"pick.bas", "Pick", "BOX,EA,BOX", 13},
		{"pick.bas", "Pick", "BOX,,EA,box,X", 7},
		{"pick.bas", "Pick", "", 0},
		{"pick.bas", "Pick", "箱,EA", 1},
		{"weight.bas", "Weight", "OK", 2},
		{"weight.bas", "Weight", "", 0},
		{"weight.bas", "Weight", "日本語", 3},
	} {
		t.Run(test.entry+"/"+test.input, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", test.module))
			if err != nil {
				t.Fatal(err)
			}
			source := string(data)
			input := compile.Input{ProjectName: "Issue49", ModuleName: "Warehouse", Text: source, AttributesKnownEmpty: true}
			api, err := compile.ExecuteFunction(context.Background(), input, test.entry, []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentString, String: test.input}}, 1_000_000, compile.ExecutionCheckRuntime)
			if err != nil || api.Value.Type != "Long" || int64(api.Value.Long) != test.want {
				t.Fatalf("typed API = %+v, %v; want Long %d", api.Value, err, test.want)
			}

			path := filepath.Join(t.TempDir(), test.module)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			arguments, err := json.Marshal([]string{test.input})
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", test.entry, "--args", string(arguments)}, &stdout, &stderr)
			if status != 0 || stdout.String() != strconv.FormatInt(test.want, 10)+"\n" || stderr.Len() != 0 {
				t.Fatalf("CLI = status %d, stdout %q, stderr %q; want %d", status, stdout.String(), stderr.String(), test.want)
			}
		})
	}
}

func TestIssue49ByValStringRepeatedCallLeavesCallerParameterIntact(t *testing.T) {
	const source = "Option Explicit\n" +
		"Public Function Caller(ByVal row As String) As Long\n" +
		"    Dim total As Long\n" +
		"    total = Size(row)\n" +
		"    total = total + Len(row)\n" +
		"    Caller = total\n" +
		"End Function\n" +
		"Private Function Size(ByVal text As String) As Long\n" +
		"    Size = Len(text)\n" +
		"End Function\n"
	path := filepath.Join(t.TempDir(), "Preserve.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"typed", "cli"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "typed" {
				result, err := compile.ExecuteFunction(t.Context(), compile.Input{ProjectName: "Issue49", ModuleName: "CallerModule", Text: source, AttributesKnownEmpty: true}, "Caller", []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentString, String: "abc"}}, 100_000, compile.ExecutionCheckRuntime)
				if err != nil || result.Value.Type != "Long" || result.Value.Long != 6 {
					t.Fatalf("typed API = %+v, %v; want Long 6 after returning from nested call", result.Value, err)
				}
				return
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Caller", "--args", `["abc"]`}, &stdout, &stderr)
			if status != 0 || stdout.String() != "6\n" || stderr.Len() != 0 {
				t.Fatalf("CLI = status %d, stdout %q, stderr %q; want caller String length 3 after call", status, stdout.String(), stderr.String())
			}
		})
	}
}
