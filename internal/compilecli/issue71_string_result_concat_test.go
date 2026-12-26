package compilecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/testfixture"
)

func TestIssue71OrdinaryCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue71-string-result-concat.bas")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	original := string(data)
	const body = "Normalize = Trim$(row)\nNormalize = Normalize & \"!\""
	const initial = "Normalize = Normalize & row"
	const frame = "Normalize = Decorate(row) & Decorate(\"\")\nEnd Function\n" +
		"Private Function Decorate(ByVal part As String) As String\nIf Len(part) > 0 Then\n" +
		"Decorate = Trim$(part)\nEnd If\nDecorate = Decorate & \"!\""
	for _, tc := range []struct {
		body, row, want string
		start, end      int
	}{
		{body, " A ", "A!", 0, 0},
		{body, "", "!", 0, 0},
		{body, " x y ", "x y!", 0, 0},
		{initial, "AB", "AB", 0, 0},
		{initial, "", "", 0, 0},
		{"Normalize = Trim$(row)\nNormalize = \"!\" & nOrMaLiZe", " A ", "!A", 0, 0},
		{initial + "\nNormalize = Normalize & \"!\"", "日本😀", "日本😀!", 0, 0},
		{frame, "AB", "AB!!", 0, 0},
		{"Dim Normalize As String\n" + initial, "AB", "", 97, 124},
		{"If row = \"AB\" Then\nNormalize = Normalize(\"Z\") & \"!\"\nElse\nNormalize = row\nEnd If", "AB", "", 92, 124},
		{"Normalize = (Normalize & row)", "AB", "", 73, 102},
	} {
		file, text := path, original
		if tc.body != body {
			text = testfixture.ReplaceOnce(t, original, body, tc.body)
			file = filepath.Join(t.TempDir(), "Results.bas")
			if err := os.WriteFile(file, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
		}
		input := compile.Input{ProjectName: "Issue71", ModuleName: "ExecutionModule", AttributesKnownEmpty: true, Text: text}
		args := []compile.ExecutionArgument{{Kind: compile.ExecutionArgumentString, String: tc.row}}
		for _, mode := range []compile.ExecutionCheckMode{compile.ExecutionCheckBasic, compile.ExecutionCheckRuntime} {
			got, err := compile.ExecuteFunction(t.Context(), input, "Normalize", args, 1000000, mode)
			if tc.end == 0 {
				if err != nil || got.Value != (compile.ExecutionValue{Type: "String", String: tc.want}) || got.Instructions == 0 {
					t.Fatalf("mode %d: %+v, %v, want %q", mode, got, err, tc.want)
				}
				continue
			}
			failure, ok := errors.AsType[*compile.ExecutionError](err)
			if !ok || failure.Code != compile.ExecutionUnsupported || got != (compile.ExecutionResult{}) {
				t.Fatalf("mode %d: %+v, %v", mode, got, err)
			}
			if lo, hi := failure.Span.Bounds(); lo != tc.start || hi != tc.end || failure.Span.Source().Text() != text {
				t.Fatalf("mode %d: wrong span %v", mode, failure.Span)
			}
		}
		encoded, err := json.Marshal([]string{tc.row})
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		status := Run([]string{"run", file, "--entry", "Normalize", "--args", string(encoded)}, &stdout, &stderr)
		if tc.end == 0 {
			want, err := json.Marshal(tc.want)
			if err != nil || status != 0 || stdout.String() != string(want)+"\n" || stderr.Len() != 0 {
				t.Fatalf("run %q: exit=%d stdout=%q stderr=%q", tc.body, status, stdout.String(), stderr.String())
			}
			continue
		}
		suffix := fmt.Sprintf(" (%s bytes [%d,%d))\n", file, tc.start, tc.end)
		if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") ||
			!strings.HasSuffix(stderr.String(), suffix) || strings.Contains(stderr.String(), "VBA runtime error") {
			t.Fatalf("run %q: exit=%d stdout=%q stderr=%q", tc.body, status, stdout.String(), stderr.String())
		}
	}

	var stdout, stderr bytes.Buffer
	status := Run([]string{"compile", "--project", "Issue71", "--module", "Results=" + path, "--attributes-known-empty", "--json"}, &stdout, &stderr)
	var result envelope
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || status != 3 || stderr.Len() != 0 ||
		result.SchemaVersion != 1 || result.Processing != "completed" || result.Verdict == nil || *result.Verdict != "indeterminate" {
		t.Fatalf("compile: exit=%d stdout=%q stderr=%q, %v", status, stdout.String(), stderr.String(), err)
	}
}
