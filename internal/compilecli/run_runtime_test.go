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

func TestParseRunArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want int32
	}{
		{"flags-after-path", []string{"module.bas", "--entry", "SumTo", "--args", "[100]"}, 100},
		{"flags-before-path", []string{"--args=[-1]", "--entry=SumTo", "module.bas"}, -1},
		{"separator", []string{"--entry", "SumTo", "--args", "[0]", "--", "-module.bas"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, entry, got, err := parseRunArguments(tc.args)
			if err != nil || path == "" || entry != "SumTo" || got != tc.want {
				t.Fatalf("got (%q, %q, %d, %v)", path, entry, got, err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing-args", []string{"module.bas", "--entry", "SumTo"}},
		{"missing-entry", []string{"module.bas", "--args", "[1]"}},
		{"extra-positional", []string{"module.bas", "other.bas", "--entry", "SumTo", "--args", "[1]"}},
		{"unknown-flag", []string{"module.bas", "--entry", "SumTo", "--args", "[1]", "--other"}},
		{"empty-entry", []string{"module.bas", "--entry", "", "--args", "[1]"}},
		{"duplicate-flag", []string{"module.bas", "--entry", "SumTo", "--entry", "Other", "--args", "[1]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := parseRunArguments(tc.args); err == nil {
				t.Fatal("expected argument error")
			}
		})
	}
}

func TestParseJSONLongRejectsNonSingleIntegers(t *testing.T) {
	for _, text := range []string{
		"", "[]", "[1,2]", "[null]", "[\"1\"]", "[1.0]", "[1e0]", "[2147483648]", "[-2147483649]", "[1] {}", "[1] trailing",
	} {
		t.Run(text, func(t *testing.T) {
			if _, err := parseJSONLong(text); err == nil {
				t.Fatalf("accepted %q", text)
			}
		})
	}
	for _, tc := range []struct {
		text string
		want int32
	}{
		{"[2147483647]", 2147483647},
		{"[-2147483648]", -2147483648},
		{"[0]", 0},
	} {
		got, err := parseJSONLong(tc.text)
		if err != nil || got != tc.want {
			t.Fatalf("%q: got %d, %v; want %d", tc.text, got, err, tc.want)
		}
	}
}

func TestRunLongSumToTextOutput(t *testing.T) {
	const source = "Option Explicit\nPublic Function SumTo(ByVal n As Long) As Long\n" +
		"    Dim i As Long\n    Dim total As Long\n" +
		"    For i = 1 To n\n        total = total + i\n    Next i\n" +
		"    SumTo = total\nEnd Function\n"
	path := filepath.Join(t.TempDir(), "SumTo.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		argument string
		want     string
	}{
		{"100", "5050\n"},
		{"142", "10153\n"},
		{"0", "0\n"},
		{"-1", "0\n"},
	} {
		t.Run(tc.argument, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "SumTo", "--args", "[" + tc.argument + "]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunUnaryMinusTextOutputAndOverflowSpan(t *testing.T) {
	const source = `Option Explicit
Public Function Plan(ByVal amount As Long) As Long
Plan = -amount * 2 + 3
End Function
`
	path := filepath.Join(t.TempDir(), "Plan.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Plan", "--args", "[12]"}, &stdout, &stderr)
	if status != 0 || stdout.String() != "-21\n" || stderr.Len() != 0 {
		t.Fatalf("Plan(12): exit=%d stdout=%q stderr=%q; want -21", status, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	status = runLong([]string{path, "--entry", "Plan", "--args", "[-2147483648]"}, &stdout, &stderr)
	start := strings.Index(source, "-amount")
	wantSpan := fmt.Sprintf("%s bytes [%d,%d)", path, start, start+1)
	if status != 4 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.overflow: VBA runtime error 6: Long overflow") || !strings.Contains(stderr.String(), wantSpan) {
		t.Fatalf("Plan(Long minimum): exit=%d stdout=%q stderr=%q; want Error 6 at %s", status, stdout.String(), stderr.String(), wantSpan)
	}
}

func TestRunLongHelpListsSupportedArgumentForms(t *testing.T) {
	var stdout, stderr bytes.Buffer
	status := runLong([]string{"--help"}, &stdout, &stderr)
	const want = "usage: vba run <module.bas> --entry NAME --args '[]' | '[LONG]' | '[\"STRING\"]' | '[\"STRING\",\"STRING\"]' | '[\"STRING\", LONG]' | '[LONG,LONG]' | '[LONG,LONG,LONG]' | '[{\"type\":\"Double\",\"value\":80},{\"type\":\"Double\",\"value\":0.125}]' | '[{\"type\":\"Variant\",\"subtype\":\"Variant()\",\"lower\":-1,\"values\":[{\"type\":\"String\",\"value\":\"20\"}]},-1]' | '[{\"type\":\"Variant\",\"subtype\":\"Variant()\",\"lower\":0,\"values\":[{\"type\":\"Long\",\"value\":10}]},{\"type\":\"Double\",\"value\":0.1}]'\nTwo String inputs require one Public Function in a standard module with known empty attributes, two required explicit ByVal String parameters in declaration order, and a String result.\n"
	if status != 0 || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf("help: exit=%d stdout=%q stderr=%q; want %q", status, stdout.String(), stderr.String(), want)
	}
}

func TestRunTwoLongFunctionTextOutput(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "sum-two-long.bas")
	for _, tc := range []struct {
		name, entry, arguments, want string
	}{
		{name: "positive", entry: "Sum2", arguments: "[20,22]", want: "42\n"},
		{name: "negative", entry: "Sum2", arguments: "[-20,2]", want: "-18\n"},
		{name: "minimum boundary", entry: "Sum2", arguments: "[-2147483648,0]", want: "-2147483648\n"},
		{name: "maximum boundary", entry: "Sum2", arguments: "[0,2147483647]", want: "2147483647\n"},
		{name: "positional order", entry: "Weighted", arguments: "[7,35]", want: "735\n"},
		{name: "reversed positional order", entry: "Weighted", arguments: "[35,7]", want: "3507\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", tc.entry, "--args", tc.arguments}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want %q", status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}

	for _, tc := range []struct {
		name, arguments string
	}{
		{name: "wrong arity", arguments: "[20]"},
		{name: "unsupported argument order", arguments: "[20,\"22\"]"},
		{name: "wrong formal types", arguments: "[\"20\",22]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Sum2", "--args", tc.arguments}, &stdout, &stderr)
			if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want unsupported without output", status, stdout.String(), stderr.String())
			}
		})
	}

	unsupportedPath := filepath.Join(t.TempDir(), "sum-two-long-byref.bas")
	unsupportedSource := "Option Explicit\nPublic Function Sum2(ByRef a As Long, ByVal b As Long) As Long\nSum2 = a + b\nEnd Function\n"
	if err := os.WriteFile(unsupportedPath, []byte(unsupportedSource), 0600); err != nil {
		t.Fatal(err)
	}
	var unsupportedStdout, unsupportedStderr bytes.Buffer
	unsupportedStatus := runLong([]string{unsupportedPath, "--entry", "Sum2", "--args", "[20,22]"}, &unsupportedStdout, &unsupportedStderr)
	if unsupportedStatus != 3 || unsupportedStdout.Len() != 0 || !strings.HasPrefix(unsupportedStderr.String(), "run.unsupported:") {
		t.Fatalf("unsupported ByRef signature: exit=%d stdout=%q stderr=%q", unsupportedStatus, unsupportedStdout.String(), unsupportedStderr.String())
	}

	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Sum2", "--args", "[2147483647,1]"}, &stdout, &stderr)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(data, []byte("+"))
	wantSpan := fmt.Sprintf("%s bytes [%d,%d)", path, start, start+len("+"))
	if status != 4 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.overflow:") || !strings.Contains(stderr.String(), wantSpan) {
		t.Fatalf("overflow exit=%d stdout=%q stderr=%q; want overflow at %s", status, stdout.String(), stderr.String(), wantSpan)
	}
}

func TestRunParameterlessFunctionAndEntryErrors(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "answer-noarg.bas"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Answer.bas")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Answer", "--args", "[]"}, &stdout, &stderr)
	if status != 0 || stdout.String() != "42\n" || stderr.Len() != 0 {
		t.Fatalf("parameterless Answer: exit=%d stdout=%q stderr=%q; want Long 42", status, stdout.String(), stderr.String())
	}
	for _, tc := range []struct {
		name, entry, args string
	}{
		{"wrong arity", "Answer", "[1]"},
		{"unknown entry", "Missing", "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout.Reset()
			stderr.Reset()
			status := runLong([]string{path, "--entry", tc.entry, "--args", tc.args}, &stdout, &stderr)
			if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want unsupported entry", status, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunParameterlessBooleanFunctionOutputsJSONBooleans(t *testing.T) {
	for _, tc := range []struct {
		name, expression, want string
	}{{"true", "True", "true"}, {"false", "False", "false"}, {"comparison", "1 = 2", "false"}} {
		t.Run(tc.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Answer() As Boolean\nAnswer = " + tc.expression + "\nEnd Function\n"
			path := filepath.Join(t.TempDir(), "Answer.bas")
			if err := os.WriteFile(path, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Answer", "--args", "[]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want+"\n" || stderr.Len() != 0 {
				t.Fatalf("Boolean %s: exit=%d stdout=%q stderr=%q", tc.name, status, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunParameterizedBooleanFunctionRemainsUnsupported(t *testing.T) {
	const source = "Option Explicit\nPublic Function Echo(ByVal value As Long) As Boolean\nEcho = value = 1\nEnd Function\n"
	path := filepath.Join(t.TempDir(), "Echo.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Echo", "--args", "[1]"}, &stdout, &stderr)
	if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") {
		t.Fatalf("parameterized Boolean Function: exit=%d stdout=%q stderr=%q; want unsupported", status, stdout.String(), stderr.String())
	}
}

func TestRunParameterlessFunctionPreservesGuestErrorSpan(t *testing.T) {
	const source = `Option Explicit
Public Function Answer() As Long
Dim values(0 To 1) As Long
Answer = values(2)
End Function
`
	path := filepath.Join(t.TempDir(), "Answer.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Answer", "--args", "[]"}, &stdout, &stderr)
	start := strings.Index(source, "values(2)")
	wantSpan := fmt.Sprintf("%s bytes [%d,%d)", path, start, start+len("values(2)"))
	if status != 8 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.runtime_error: VBA runtime error 9: Subscript out of range") || !strings.Contains(stderr.String(), wantSpan) {
		t.Fatalf("exit=%d stdout=%q stderr=%q; want guest error at %q", status, stdout.String(), stderr.String(), wantSpan)
	}
}

func TestRunParameterlessSubEntryHasNoValueOutput(t *testing.T) {
	const source = `Option Explicit
Public Sub Main()
Dim value As Long
value = 42
End Sub
`
	path := filepath.Join(t.TempDir(), "Main.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Main", "--args", "[]"}, &stdout, &stderr)
	if status != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("Sub completion: exit=%d stdout=%q stderr=%q; want exit 0 and no output", status, stdout.String(), stderr.String())
	}
}

func TestRunParameterlessSubEntryExecutesBodyAndPreservesGuestErrorSpan(t *testing.T) {
	const source = `Option Explicit
Public Sub Main()
Dim values(0 To 1) As Long
values(2) = 1
End Sub
`
	path := filepath.Join(t.TempDir(), "Main.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Main", "--args", "[]"}, &stdout, &stderr)
	start := strings.Index(source, "values(2)")
	wantSpan := fmt.Sprintf("%s bytes [%d,%d)", path, start, start+len("values(2)"))
	if status != 8 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.runtime_error: VBA runtime error 9: Subscript out of range") || !strings.Contains(stderr.String(), wantSpan) {
		t.Fatalf("exit=%d stdout=%q stderr=%q; want guest error at %q", status, stdout.String(), stderr.String(), wantSpan)
	}
}

func TestRunParameterlessSubEntryRejectsUnknownPrivateArityAndArguments(t *testing.T) {
	for _, tc := range []struct {
		name, source, entry, args string
	}{
		{"unknown entry", "Public Sub Main()\nEnd Sub\n", "Missing", "[]"},
		{"private entry", "Private Sub Main()\nEnd Sub\n", "Main", "[]"},
		{"wrong arity", "Public Sub Main(ByRef value As Long)\nEnd Sub\n", "Main", "[]"},
		{"argument supplied", "Public Sub Main()\nEnd Sub\n", "Main", "[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "Main.bas")
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", tc.entry, "--args", tc.args}, &stdout, &stderr)
			if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want unsupported entry", status, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunLocalVariantVarTypeRuntimeSlice(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "variant-vartype.bas"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "variant-vartype.bas")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	input := compile.Input{
		ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule",
		Text: string(data), AttributesKnownEmpty: true,
	}
	for _, tc := range []struct{ mode, want int32 }{{0, 0}, {1, 8}, {2, 3}} {
		api, err := compile.ExecuteLongFunction(t.Context(), input, "Probe", tc.mode, 1000)
		if err != nil || api.Value.Type != "Long" || api.Value.Long != tc.want {
			t.Fatalf("API mode %d: got %+v, err %v; want Long %d", tc.mode, api, err, tc.want)
		}
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Probe", "--args", fmt.Sprintf("[%d]", tc.mode)}, &stdout, &stderr)
		if status != 0 || stdout.String() != fmt.Sprintf("%d\n", tc.want) || stderr.Len() != 0 {
			t.Fatalf("CLI mode %d: exit=%d stdout=%q stderr=%q; want %d", tc.mode, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestRunLocalVariantUnsupportedCasesStayUnsupported(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "variant-vartype.bas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, eol string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			// These are edited semantic inputs, not original-byte observations.
			source := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", tc.eol)
			runLocalVariantUnsupportedCases(t, source)
		})
	}
}

func runLocalVariantUnsupportedCases(t *testing.T, source string) {
	t.Helper()
	replaceFixture := func(old, replacement string) string {
		t.Helper()
		return testfixture.ReplaceOnce(t, source, old, replacement)
	}
	cases := []struct {
		name, source, entry string
		argument            int
	}{
		{"multiple-statements-on-line", replaceFixture("zeroValue = 0\nvalue = zeroValue", "zeroValue = 0: value = zeroValue"), "Probe", 0},
		{"variant-argument", "Option Explicit\nPublic Function Probe(ByVal mode As Variant) As Long\nProbe = 3\nEnd Function\n", "Probe", 0},
		{"shadowed-vartype", replaceFixture("Dim zeroValue As Long\n", "Dim zeroValue As Long\nDim VarType As Long\n"), "Probe", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "module.bas")
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			input := compile.Input{
				ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule",
				Text: tc.source, AttributesKnownEmpty: true,
			}
			if _, err := compile.ExecuteLongFunction(t.Context(), input, tc.entry, int32(tc.argument), 1000); err == nil {
				t.Fatal("API executed an unsupported case")
			} else if executionErr, ok := errors.AsType[*compile.ExecutionError](err); !ok || executionErr.Code != compile.ExecutionUnsupported {
				t.Fatalf("API error = %v; want unsupported execution", err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", tc.entry, "--args", fmt.Sprintf("[%d]", tc.argument)}, &stdout, &stderr)
			if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") {
				t.Fatalf("CLI exit=%d stdout=%q stderr=%q; want unsupported without output", status, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunStringArgumentCountFields(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "count-fields.bas"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "CountFields.bas")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{
		{`"a,b,c"`, "3\n"},
		{`"a,,c,"`, "4\n"},
		{`""`, "1\n"},
		{`"a😀,b"`, "2\n"},
	} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "CountFields", "--args", "[" + tc.input + "]"}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Fatalf("input=%s: exit=%d stdout=%q stderr=%q", tc.input, status, stdout.String(), stderr.String())
		}
	}
}

func TestRunStringResultFirstCSVField(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "first-csv-field.bas")
	for _, tc := range []struct{ input, want string }{
		{`"a,b",tail`, `"a,b"` + "\n"},
		{`"a""b",tail`, `"a\"b"` + "\n"},
		{"", `""` + "\n"},
		{",tail", `""` + "\n"},
		{`"",tail`, `""` + "\n"},
		{"plain,tail", `"plain"` + "\n"},
		{"BMP-あ,tail", `"BMP-あ"` + "\n"},
		{"😀,tail", `"😀"` + "\n"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			argument, err := json.Marshal([]string{tc.input})
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "FirstCSVField", "--args", string(argument)}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q want=%q", status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
}

func TestRunUnassignedStringResultAsEmptyJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "NoAssignment.bas")
	const source = "Option Explicit\nPublic Function NoAssignment(ByVal value As String) As String\nEnd Function\n"
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "NoAssignment", "--args", `["input"]`}, &stdout, &stderr)
	if status != 0 || stdout.String() != `""`+"\n" || stderr.Len() != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
	}
}

func TestRunStringResultRejectsUnpairedSurrogateWithoutStdout(t *testing.T) {
	const source = "Option Explicit\nPublic Function FirstUnit(ByVal value As String) As String\nFirstUnit = Mid$(value, 1, 1)\nEnd Function\n"
	path := filepath.Join(t.TempDir(), "FirstUnit.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "FirstUnit", "--args", `["😀"]`}, &stdout, &stderr)
	if status != 3 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("unpaired UTF-16 surrogate")) || !bytes.Contains(stderr.Bytes(), []byte(path)) {
		t.Fatalf("exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
	}
}

func TestRunStringArgumentCountCSVFields(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "count-csv-fields.bas"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "CountCSVFields.bas")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, input, want string
	}{
		{"unquoted fields", `a,b,c`, "3\n"},
		{"comma in quoted field", `"a,b",c`, "2\n"},
		{"escaped quote", `"a""b"`, "1\n"},
		{"empty input", ``, "1\n"},
		{"empty quoted field", `""`, "1\n"},
		{"trailing empty field", `a,`, "2\n"},
		{"unclosed quote", `"a`, "-1\n"},
		{"quote in unquoted field", `a"b`, "-1\n"},
		{"text after closing quote", `"a"x,b`, "-1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			argument, err := json.Marshal([]string{tc.input})
			if err != nil {
				t.Fatal(err)
			}
			status := runLong([]string{path, "--entry", "CountCSVFields", "--args", string(argument)}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("input=%s: exit=%d stdout=%q stderr=%q", tc.input, status, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunStringLongCSVColumnType(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "csv-column-type.bas")
	for _, tc := range []struct {
		name, row string
		column    int
		want      string
	}{
		{"plain", "a,b,123", 2, "8\n"},
		{"quoted comma", `a,"b,c",123`, 2, "8\n"},
		{"doubled quote", `a,"b""c",123`, 2, "8\n"},
		{"empty middle field", "a,,123", 2, "8\n"},
		{"trailing empty field", "a,", 2, "8\n"},
		{"empty record field", "", 1, "8\n"},
		{"long-looking text stays String", "a,123", 2, "8\n"},
		{"missing column remains Empty", "a,b", 3, "0\n"},
		{"zero column returns zero", "a,b", 0, "0\n"},
		{"negative column returns zero", "a,b", -1, "0\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argument, err := json.Marshal([]any{tc.row, tc.column})
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "CSVColumnType", "--args", string(argument)}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("row=%q column=%d: exit=%d stdout=%q stderr=%q; want %q", tc.row, tc.column, status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
	for _, tc := range []struct {
		name, source, args string
		status             int
	}{
		{"reversed JSON argument types", "", `[1,"a,b"]`, 3},
		{"two String arguments", "", `["a,b","2"]`, 3},
		{"two Long arguments", "", `[1,2]`, 3},
		{"wrong declared order", "Option Explicit\nPublic Function Wrong(ByVal column As Long, ByVal row As String) As Long\nWrong = 8\nEnd Function\n", `["a,b",2]`, 3},
		{"wrong return type", "Option Explicit\nPublic Function Wrong(ByVal row As String, ByVal column As Long) As String\nWrong = row\nEnd Function\n", `["a,b",2]`, 3},
		{"String in three-argument array", "", `["a,b",2,3]`, 2},
		{"too many arguments", "", `["a,b",2,3,4]`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module := path
			if tc.source != "" {
				module = filepath.Join(t.TempDir(), "module.bas")
				if err := os.WriteFile(module, []byte(tc.source), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var stdout, stderr bytes.Buffer
			entry := "CSVColumnType"
			if tc.source != "" {
				entry = "Wrong"
			}
			status := runLong([]string{module, "--entry", entry, "--args", tc.args}, &stdout, &stderr)
			if status != tc.status || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") && tc.status == 3 || !strings.HasPrefix(stderr.String(), "run.argument_error:") && tc.status == 2 {
				t.Fatalf("exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunStringIntrinsicsAndInvalidMidBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, source, entry, input, want string
		status                           int
	}{
		{"Len counts UTF-16 code units", "Option Explicit\nPublic Function Measure(ByVal value As String) As Long\nMeasure = Len(value)\nEnd Function\n", "Measure", `"😀"`, "2\n", 0},
		{"string literal quotes", "Option Explicit\nPublic Function Measure(ByVal value As String) As Long\nMeasure = Len(\"a\"\"b\")\nEnd Function\n", "Measure", `""`, "3\n", 0},
		{"Mid$ assignment", "Option Explicit\nPublic Function HasComma(ByVal row As String) As Long\nDim part As String\npart = Mid$(row, 2, 1)\nIf part = \",\" Then\nHasComma = 1\nEnd If\nEnd Function\n", "HasComma", `"a,b"`, "1\n", 0},
		{"Mid$ invalid start remains unsupported", "Option Explicit\nPublic Function InvalidMid(ByVal row As String) As Long\nInvalidMid = Len(Mid$(row, 0, 1))\nEnd Function\n", "InvalidMid", `"x"`, "", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "module.bas")
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", tc.entry, "--args", "[" + tc.input + "]"}, &stdout, &stderr)
			if status != tc.status || stdout.String() != tc.want {
				t.Fatalf("exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
			}
			if status == 0 && stderr.Len() != 0 || status == 3 && !bytes.Contains(stderr.Bytes(), []byte("run.unsupported:")) {
				t.Fatalf("unexpected stderr: %q", stderr.String())
			}
			if tc.status == 3 {
				start := bytes.Index([]byte(tc.source), []byte("Mid$(row, 0, 1)"))
				end := start + len("Mid$(row, 0, 1)")
				wantSpan := fmt.Sprintf("%s bytes [%d,%d)", path, start, end)
				if start < 0 || !bytes.Contains(stderr.Bytes(), []byte(wantSpan)) {
					t.Fatalf("missing original source span %q in %q", wantSpan, stderr.String())
				}
			}
		})
	}
}

func TestRunIssue47LeftRightReconciliationKey(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue47-left-right.bas")
	for _, tc := range []struct{ row, want string }{
		{"TYO-2026-0042", "TYO0042"},
		{"大阪駅-2026-0017", "大阪駅0017"},
		{"AB", "ABAB"},
	} {
		argument, err := json.Marshal([]string{tc.row})
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "Main", "--args", string(argument)}, &stdout, &stderr)
		want, _ := json.Marshal(tc.want)
		if status != 0 || stdout.String() != string(want)+"\n" || stderr.Len() != 0 {
			t.Errorf("Main(%q): exit=%d stdout=%q stderr=%q; want JSON String %q", tc.row, status, stdout.String(), stderr.String(), tc.want)
		}
	}
}

func TestRunIsNumericThroughLongProbe(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "variant-isnumeric.bas")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, assignment, want string
		originalFixture        bool
	}{
		{"Variant Empty", "", "1\n", false},
		{"Variant Null", "value = Null\n", "0\n", false},
		{"Empty String", "value = \"\"\n", "0\n", false},
		{"Boolean True", "value = True\n", "1\n", false},
		{"Boolean False", "value = False\n", "1\n", false},
		{"ASCII decimal", "", "1\n", true},
		{"simple nonnumeric", "value = \"word\"\n", "0\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module := filepath.Join(t.TempDir(), "module.bas")
			source := string(base)
			if !tc.originalFixture {
				source = testfixture.ReplaceOnce(t, source, "value = \"1.25\"\n", tc.assignment)
			}
			if err := os.WriteFile(module, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{module, "--entry", "Probe", "--args", "[0]"}, &stdout, &stderr)
			if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want %q", status, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
	localeModule := filepath.Join(t.TempDir(), "module.bas")
	localeSource := testfixture.ReplaceOnce(t, string(base), "value = \"1.25\"\n", "value = \"1,25\"\n")
	if err := os.WriteFile(localeModule, []byte(localeSource), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{localeModule, "--entry", "Probe", "--args", "[0]"}, &stdout, &stderr)
	if status != 3 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "run.unsupported:") || !strings.Contains(stderr.String(), "IsNumeric") {
		t.Fatalf("locale-sensitive String was not explicitly unsupported: exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
	}
}

func TestRunIsNumericNamedArgumentsFailUnsupportedAtOriginalCallSpan(t *testing.T) {
	for _, tc := range []struct {
		name, actual string
	}{
		{"unknown label", "NotAParameter:=value"},
		{"correct formal label", "Arg:=value"},
		{"named actual after positional", "value, NotAParameter:=value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\nDim value As Variant\nvalue = \"1.25\"\nIf IsNumeric(" + tc.actual + ") Then\nProbe = 1\nElse\nProbe = 0\nEnd If\nEnd Function\n"
			// Keep the runtime error number in the path to catch diagnostic/path mixups.
			module := filepath.Join(t.TempDir(), "module-448.bas")
			if err := os.WriteFile(module, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{module, "--entry", "Probe", "--args", "[0]"}, &stdout, &stderr)
			callText := "IsNumeric(" + tc.actual + ")"
			callStart := strings.Index(source, callText)
			if callStart < 0 {
				t.Fatal("test call not found in source")
			}
			wantSpan := fmt.Sprintf("%s bytes [%d,%d)", module, callStart, callStart+len(callText))
			// Check the message separately so digits in the source path are not errors.
			diagnostic, hasSpan := strings.CutSuffix(stderr.String(), " ("+wantSpan+")\n")
			if status != 3 || stdout.Len() != 0 || !hasSpan || !strings.HasPrefix(diagnostic, "run.unsupported:") || strings.Contains(diagnostic, "448") || strings.Contains(diagnostic, "Named argument not found") {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want unsupported at original call span %q", status, stdout.String(), stderr.String(), wantSpan)
			}
		})
	}
	module := filepath.Join(t.TempDir(), "module.bas")
	source := "Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\nDim value As Variant\nvalue = \"1.25\"\nIf IsNumeric(value) Then\nProbe = 1\nElse\nProbe = 0\nEnd If\nEnd Function\n"
	if err := os.WriteFile(module, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if status := runLong([]string{module, "--entry", "Probe", "--args", "[0]"}, &stdout, &stderr); status != 0 || stdout.String() != "1\n" || stderr.Len() != 0 {
		t.Fatalf("positional IsNumeric argument exit=%d stdout=%q stderr=%q; want successful Long 1", status, stdout.String(), stderr.String())
	}
}

func TestParseJSONRunArgumentPreservesType(t *testing.T) {
	for _, tc := range []struct {
		text string
		want runArgument
	}{
		{`["a,b,c"]`, runArgument{text: "a,b,c", isString: true}},
		{`[142]`, runArgument{integer: 142}},
	} {
		got, err := parseJSONRunArgument(tc.text)
		if err != nil || got != tc.want {
			t.Fatalf("%s: got %+v, %v; want %+v", tc.text, got, err, tc.want)
		}
	}
	for _, text := range []string{`[]`, `["x", "y"]`, `[true]`, `[null]`, `["x"] trailing`} {
		if _, err := parseJSONRunArgument(text); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}

func TestParseJSONRunArgumentsAllowsEmptyArrayAndRejectsNull(t *testing.T) {
	arguments, err := parseJSONRunArguments(`[]`)
	if err != nil || len(arguments) != 0 {
		t.Fatalf("empty array: got %v, %v; want no arguments", arguments, err)
	}
	for _, text := range []string{`null`, `{} `, `[] trailing`} {
		if _, err := parseJSONRunArguments(text); err == nil {
			t.Errorf("accepted %q; want JSON array validation failure", text)
		}
	}
}

func TestRunBubbleSortArrayByRefElements(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "bubble-sort.bas"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "BubbleSort.bas")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ mode, want string }{{"0", "12345\n"}, {"1", "12345\n"}, {"2", "11233\n"}} {
		var stdout, stderr bytes.Buffer
		status := runLong([]string{path, "--entry", "BubbleSort", "--args", "[" + tc.mode + "]"}, &stdout, &stderr)
		if status != 0 || stdout.String() != tc.want || stderr.Len() != 0 {
			t.Fatalf("BubbleSort(%s): exit=%d stdout=%q stderr=%q", tc.mode, status, stdout.String(), stderr.String())
		}
	}
}

func TestRunLongSeparatesInvalidUnsupportedAndInputErrors(t *testing.T) {
	for _, tc := range []struct {
		name, source, diagnostic string
		status                   int
	}{
		{"invalid-source", "Public Function SumTo(ByVal n As Long) As Long\n Dim x As Long\n Dim x As Long\n SumTo = n\nEnd Function\n", "run.invalid:", 1},
		{"unsupported-entry", "Public Function SumTo(ByRef n As Long) As Long\n SumTo = n\nEnd Function\n", "run.unsupported:", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "module.bas")
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "SumTo", "--args", "[1]"}, &stdout, &stderr)
			if status != tc.status || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte(tc.diagnostic)) {
				t.Fatalf("exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
			}
		})
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{"missing.bas", "--entry", "SumTo", "--args", "[1]"}, &stdout, &stderr)
	if status != 2 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("run.input_error:")) {
		t.Fatalf("input: exit=%d stdout=%q stderr=%q", status, stdout.String(), stderr.String())
	}
}

func TestExecutionFailureExitMapping(t *testing.T) {
	for _, tc := range []struct {
		code    compile.ExecutionErrorCode
		kind    string
		status  int
		message string
	}{
		{compile.ExecutionInvalidInput, "invalid", 1, "detail"},
		{compile.ExecutionUnsupported, "unsupported", 3, "detail"},
		{compile.ExecutionOverflow, "overflow", 4, "detail"},
		{compile.ExecutionCancelled, "cancelled", 5, "detail"},
		{compile.ExecutionBudget, "budget_exceeded", 6, "detail"},
		{compile.ExecutionCallDepthLimit, "call_depth_limit", 6, "detail"},
		{compile.ExecutionSubscriptOutOfRange, "runtime_error", 8, "detail"},
		{compile.ExecutionEngineFailure, "internal_failure", 7, "engine_failure: detail"},
	} {
		kind, status, message := classifyExecutionFailure(&compile.ExecutionError{Code: tc.code, Err: errors.New("detail")})
		if kind != tc.kind || status != tc.status || message != tc.message {
			t.Fatalf("%s: got %s/%d %q, want %s/%d %q", tc.code, kind, status, message, tc.kind, tc.status, tc.message)
		}
	}
	kind, status, _ := classifyExecutionFailure(errors.New("engine failure"))
	if kind != "internal_failure" || status != 7 {
		t.Fatalf("engine error: got %s/%d", kind, status)
	}
}

func TestRunLongSubscriptErrorShowsOriginalByteSpan(t *testing.T) {
	const source = "Option Explicit\nPublic Function Probe(ByVal i As Long) As Long\n" +
		"Dim data(0 To 1) As Long\ndata(i + 1) = 2\nProbe = data(i)\nEnd Function\n"
	path := filepath.Join(t.TempDir(), "module.bas")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runLong([]string{path, "--entry", "Probe", "--args", "[1]"}, &stdout, &stderr)
	start := bytes.Index([]byte(source), []byte("data(i + 1)"))
	end := start + len("data(i + 1)")
	want := fmt.Sprintf("%s bytes [%d,%d)", path, start, end)
	if status != 8 || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("run.runtime_error: VBA runtime error 9: Subscript out of range")) || !bytes.Contains(stderr.Bytes(), []byte(want)) {
		t.Fatalf("exit=%d stdout=%q stderr=%q; want original access position %q", status, stdout.String(), stderr.String(), want)
	}
}

func TestRunModuleVariableWriteIsUnsupportedAtOriginalTarget(t *testing.T) {
	for _, tc := range []struct {
		name, source, wantOutput string
		wantUnsupported          bool
	}{
		{
			name:       "positive local storage",
			source:     "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim localValue As Long\nlocalValue = 42\nProbe = localValue\nEnd Function\n",
			wantOutput: "42\n",
		},
		{
			name:            "module storage is unsupported",
			source:          "Option Explicit\nPrivate g As Long\nPublic Function Probe(ByVal n As Long) As Long\nProbe = 1\ng = 42\nEnd Function\n",
			wantUnsupported: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "module.bas")
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := runLong([]string{path, "--entry", "Probe", "--args", "[0]"}, &stdout, &stderr)
			if !tc.wantUnsupported {
				if status != 0 || stdout.String() != tc.wantOutput || stderr.Len() != 0 {
					t.Fatalf("exit=%d stdout=%q stderr=%q; want output %q", status, stdout.String(), stderr.String(), tc.wantOutput)
				}
				return
			}
			start := strings.Index(tc.source, "g = 42")
			wantSpan := fmt.Sprintf("%s bytes [%d,%d)", path, start, start+1)
			diagnostic, hasSpan := strings.CutSuffix(stderr.String(), " ("+wantSpan+")\n")
			if status != 3 || stdout.Len() != 0 || !hasSpan || !strings.HasPrefix(diagnostic, "run.unsupported:") {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want unsupported at target span %q", status, stdout.String(), stderr.String(), wantSpan)
			}
		})
	}
}
