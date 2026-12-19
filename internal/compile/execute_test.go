package compile

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/testfixture"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const sumToSource = `Option Explicit
Public Function SumTo(ByVal n As Long) As Long
Dim i As Long
Dim total As Long
For i = 1 To n
total = total + i
Next i
SumTo = total
End Function
`

func runSumTo(t *testing.T, text, name string, n int32, budget uint64) (ExecutionResult, error) {
	t.Helper()
	return ExecuteLongFunction(context.Background(), Input{
		ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule",
		Text: text, AttributesKnownEmpty: true,
	}, name, n, budget)
}

func TestStringIntrinsicTypeAndExpressionBoundaries(t *testing.T) {
	for _, test := range []struct {
		name, source, diagnosticCode, diagnosticText string
	}{
		{
			name: "Len rejects numeric argument",
			source: `Option Explicit
Public Function Measure(ByVal row As String) As Long
Measure = Len(1)
End Function
`,
			diagnosticCode: "compile.intrinsic-argument-type", diagnosticText: "1",
		},
		{
			name: "String arithmetic remains unsupported",
			source: `Option Explicit
Public Function Measure(ByVal row As String) As Long
Measure = Len(row + 1)
End Function
`,
		},
		{
			name: "String concatenation does not coerce a numeric operand",
			source: `Option Explicit
Public Function JoinText(ByVal row As String) As String
JoinText = row & 1
End Function
`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: test.source, AttributesKnownEmpty: true}
			checked, err := Check(input)
			if err != nil || checked.ir == nil || checked.ir.coverage.complete() || len(checked.Gaps) == 0 {
				t.Fatalf("unsupported String call was treated as complete: gaps=%v err=%v", checked.Gaps, err)
			}
			found := false
			for _, gap := range checked.Gaps {
				if !gap.Span.HasLocation() || gap.Span.Source().Text() != test.source {
					t.Fatalf("diagnostic lost original source position: %+v", gap)
				}
				start, end := gap.Span.Bounds()
				if string(gap.Code) == test.diagnosticCode && test.source[start:end] == test.diagnosticText {
					found = true
				}
			}
			if test.diagnosticCode != "" && !found {
				t.Fatalf("missing %s at %q: %+v", test.diagnosticCode, test.diagnosticText, checked.Gaps)
			}
			_, err = ExecuteStringLongFunction(context.Background(), input, "Measure", "a,b", 100)
			executionErr, ok := errors.AsType[*ExecutionError](err)
			if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != test.source {
				t.Fatalf("unsupported String call reached execution or lost its location: %v", err)
			}
		})
	}
}

func TestIntrinsicRegistryKeepsCaseInsensitiveBoundCalls(t *testing.T) {
	const stringsSource = `Option Explicit
Public Function Measure(ByVal value As String) As Long
Measure = lEn(mId$(value, 2, 2))
End Function
`
	got, err := ExecuteStringLongFunction(context.Background(), Input{ProjectName: "P", ModuleName: "M", Text: stringsSource, AttributesKnownEmpty: true}, "Measure", "A😀B", 100)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 2 {
		t.Fatalf("mixed-case Len/Mid$ call = %+v, %v; want Long 2", got, err)
	}
	const variantSource = `Option Explicit
Public Function Measure(ByVal mode As Long) As Long
Dim value As Variant
If mode = 0 Then
Measure = vArTyPe(value)
Else
value = ""
Measure = vArTyPe(value)
End If
End Function
`
	for _, tc := range []struct{ mode, want int32 }{{0, 0}, {1, 8}} {
		got, err := ExecuteLongFunction(context.Background(), Input{ProjectName: "P", ModuleName: "M", Text: variantSource, AttributesKnownEmpty: true}, "Measure", tc.mode, 100)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Errorf("mixed-case VarType(%d) = %+v, %v; want Long %d", tc.mode, got, err, tc.want)
		}
	}
}

func TestExecuteIssue47LeftRightReconciliationKey(t *testing.T) {
	data, err := os.ReadFile("testdata/issue47-left-right.bas")
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "P", ModuleName: "M", Text: string(data), AttributesKnownEmpty: true}
	for _, tc := range []struct{ row, want string }{
		{"TYO-2026-0042", "TYO0042"},
		{"大阪駅-2026-0017", "大阪駅0017"},
		{"AB", "ABAB"},
	} {
		got, runErr := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.row}}, 10_000, ExecutionCheckRuntime)
		if runErr != nil || got.Value.Type != "String" || got.Value.String != tc.want {
			t.Errorf("Main(%q) = %+v, %v; want String %q", tc.row, got.Value, runErr, tc.want)
		}
	}
	const mixedCase = `Option Explicit
Public Function Mixed(ByVal row As String) As String
Mixed = lEfT$(row, 3) & rIgHt$(row, 4)
End Function
`
	got, err := ExecuteFunction(t.Context(), Input{ProjectName: "P", ModuleName: "M", Text: mixedCase, AttributesKnownEmpty: true}, "Mixed", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "TYO-2026-0042"}}, 10_000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "String" || got.Value.String != "TYO0042" {
		t.Fatalf("mixed-case intrinsic names returned %+v, %v; want TYO0042", got.Value, err)
	}

	const boundarySource = `Option Explicit
Public Function Boundary(ByVal row As String) As String
Dim width As Long
width = 4
Boundary = Left$(row, 0) & Right$(row, width)
End Function
Public Function SameWidth(ByVal row As String) As String
Dim width As Long
width = Len(row)
SameWidth = Left$(row, width) & Right$(row, width + 1)
End Function
`
	boundaryInput := Input{ProjectName: "P", ModuleName: "M", Text: boundarySource, AttributesKnownEmpty: true}
	for _, tc := range []struct{ entry, row, want string }{
		{"Boundary", "", ""},
		{"Boundary", "A", "A"},
		{"Boundary", "AB", "AB"},
		{"SameWidth", "AB", "ABAB"},
		{"SameWidth", "ABCD", "ABCDABCD"},
	} {
		got, runErr := ExecuteFunction(t.Context(), boundaryInput, tc.entry, []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.row}}, 10_000, ExecutionCheckRuntime)
		if runErr != nil || got.Value.Type != "String" || got.Value.String != tc.want {
			t.Errorf("%s(%q) = %+v, %v; want String %q", tc.entry, tc.row, got.Value, runErr, tc.want)
		}
	}

	const controlSource = `Option Explicit
Public Function LeftRight(ByVal row As String) As String
LeftRight = Left$(row, 3) & Right$(row, 4)
End Function
Public Function MidControl(ByVal row As String) As String
MidControl = Mid$(row, 1, 3) & Mid$(row, Len(row) - 3, 4)
End Function
`
	controlInput := Input{ProjectName: "P", ModuleName: "M", Text: controlSource, AttributesKnownEmpty: true}
	for _, entry := range []string{"LeftRight", "MidControl"} {
		got, runErr := ExecuteFunction(t.Context(), controlInput, entry, []ExecutionArgument{{Kind: ExecutionArgumentString, String: "TYO-2026-0042"}}, 10_000, ExecutionCheckRuntime)
		if runErr != nil || got.Value.Type != "String" || got.Value.String != "TYO0042" {
			t.Errorf("%s returned %+v, %v; want Mid$ control String TYO0042", entry, got.Value, runErr)
		}
	}
}

func TestLeftRightRejectsUnsupportedShapesAtSource(t *testing.T) {
	for _, tc := range []struct {
		name, call, wantCode, wantText string
	}{
		{"wrong source type", "Left$(1, 3)", "compile.intrinsic-argument-type", "1"},
		{"missing length", "Right$(row)", "compile.intrinsic-arguments-unverified", "Right$(row)"},
		{"extra argument", "Left$(row, 1, 2)", "compile.intrinsic-arguments-unverified", "Left$(row, 1, 2)"},
		{"named arguments", "Left$(text:=row, length:=3)", "compile.intrinsic-named-arguments-unverified", "text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Probe(ByVal row As String) As String\nProbe = " + tc.call + "\nEnd Function\n"
			checked, err := Check(Input{ProjectName: "P", ModuleName: "M", Text: source, AttributesKnownEmpty: true})
			if err != nil || checked.ir == nil || checked.ir.coverage.complete() {
				t.Fatalf("unsupported call passed compile checks: coverage=%+v err=%v", checked.ir, err)
			}
			wantStart := strings.Index(source, tc.wantText)
			found := false
			for _, gap := range checked.Gaps {
				start, end := gap.Span.Bounds()
				if string(gap.Code) == tc.wantCode && gap.Span.HasLocation() && gap.Span.Source().Text() == source && start == wantStart && end == wantStart+len(tc.wantText) {
					found = true
				}
			}
			if wantStart < 0 || !found {
				t.Fatalf("missing %s at source text %q: %+v", tc.wantCode, tc.wantText, checked.Gaps)
			}
			_, runErr := ExecuteStringRuntimeFunction(t.Context(), Input{ProjectName: "P", ModuleName: "M", Text: source, AttributesKnownEmpty: true}, "Probe", "AB", 10_000)
			executionErr, ok := errors.AsType[*ExecutionError](runErr)
			if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != source {
				t.Fatalf("unsupported call execution = %v; want source-located unsupported", runErr)
			}
		})
	}

	const negative = `Option Explicit
Public Function NegativeLength(ByVal row As String) As String
NegativeLength = Right$(row, 0 - 1)
End Function
`
	_, err := ExecuteStringRuntimeFunction(t.Context(), Input{ProjectName: "P", ModuleName: "M", Text: negative, AttributesKnownEmpty: true}, "NegativeLength", "AB", 10_000)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != negative {
		t.Fatalf("negative length = %v; want source-located unsupported", err)
	}
	start, end := executionErr.Span.Bounds()
	if got, want := negative[start:end], "Right$(row, 0 - 1)"; got != want {
		t.Fatalf("negative length span = %q; want %q", got, want)
	}
}

func TestLeftRightPreservesUTF16StringBoundary(t *testing.T) {
	for _, call := range []string{"Left$(value, 1)", "Right$(value, 1)"} {
		source := "Option Explicit\nPublic Function FirstUnit(ByVal value As String) As String\nFirstUnit = " + call + "\nEnd Function\n"
		_, err := ExecuteStringRuntimeFunction(t.Context(), Input{ProjectName: "P", ModuleName: "M", Text: source, AttributesKnownEmpty: true}, "FirstUnit", "😀", 10_000)
		executionErr, ok := errors.AsType[*ExecutionError](err)
		if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != source {
			t.Fatalf("%s returned %v; want unsupported UTF-16 output boundary", call, err)
		}
		start, end := executionErr.Span.Bounds()
		if got := source[start:end]; got != call {
			t.Fatalf("%s output boundary span = %q; want the executed call", call, got)
		}
	}
}

func TestIsNumericVariantIfRuntimeSlice(t *testing.T) {
	data, err := os.ReadFile("testdata/variant-isnumeric.bas")
	if err != nil {
		t.Fatal(err)
	}
	base := string(data)
	for _, tc := range []struct {
		name, assignment string
		want             int32
		originalFixture  bool
	}{
		{"Variant Empty", "", 1, false},
		{"Variant Null", "value = Null\n", 0, false},
		{"Empty String", "value = \"\"\n", 0, false},
		{"Boolean True", "value = True\n", 1, false},
		{"Boolean False", "value = False\n", 1, false},
		{"ASCII decimal-dot input", "", 1, true},
		{"Simple nonnumeric ASCII", "value = \"word\"\n", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := base
			if !tc.originalFixture {
				text = testfixture.ReplaceOnce(t, base, "value = \"1.25\"\n", tc.assignment)
			}
			input := Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: text, AttributesKnownEmpty: true}
			got, runErr := ExecuteLongFunction(t.Context(), input, "Probe", 0, 10_000)
			if runErr != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
				t.Fatalf("Probe = %+v, %v; want Long %d", got, runErr, tc.want)
			}
		})
	}
	for _, form := range []string{"1,25", "1e3"} {
		text := testfixture.ReplaceOnce(t, base, "value = \"1.25\"\n", "value = \""+form+"\"\n")
		input := Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: text, AttributesKnownEmpty: true}
		_, err = ExecuteLongFunction(t.Context(), input, "Probe", 0, 10_000)
		executionErr, ok := errors.AsType[*ExecutionError](err)
		if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != text {
			t.Fatalf("out-of-profile String form %q was guessed instead of rejected with source span: %v", form, err)
		}
	}
}

func TestIsNumericNamedArgumentsAreUnsupportedAtLabel(t *testing.T) {
	for _, tc := range []struct {
		name, actual, label string
	}{
		{"unknown label", "NotAParameter:=value", "NotAParameter"},
		{"correct formal label", "Arg:=value", "Arg"},
		{"named actual after positional", "value, NotAParameter:=value", "NotAParameter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\nDim value As Variant\nvalue = \"1.25\"\nIf IsNumeric(" + tc.actual + ") Then\nProbe = 1\nElse\nProbe = 0\nEnd If\nEnd Function\n"
			result, err := checkRuntime(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true})
			if err != nil || result.ir == nil || result.ir.coverage.complete() {
				t.Fatalf("named IsNumeric argument was treated as executable: coverage=%+v err=%v", result.ir, err)
			}
			callText := "IsNumeric(" + tc.actual + ")"
			callStart := strings.Index(source, callText)
			labelInCall := strings.Index(tc.actual, tc.label)
			if callStart < 0 || labelInCall < 0 {
				t.Fatal("test call or argument label not found in source")
			}
			labelStart := callStart + len("IsNumeric(") + labelInCall
			found := false
			for _, gap := range result.Gaps {
				start, end := gap.Span.Bounds()
				if string(gap.Code) == "compile.intrinsic-named-arguments-unverified" && gap.Reason == diagnostic.Unsupported && gap.Span.HasLocation() && gap.Span.Source().Text() == source && start == labelStart && end == labelStart+len(tc.label) {
					found = true
				}
			}
			if !found {
				t.Fatalf("named argument was not explicitly unsupported at its original label span: %+v", result.Gaps)
			}
			_, err = ExecuteLongFunction(t.Context(), Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true}, "Probe", 0, 10_000)
			executionErr, ok := errors.AsType[*ExecutionError](err)
			if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != source {
				t.Fatalf("named IsNumeric argument did not remain an unsupported execution with source: %v", err)
			}
			start, end := executionErr.Span.Bounds()
			if start != callStart || end != callStart+len(callText) {
				t.Fatalf("unsupported runtime span = [%d,%d), want original call [%d,%d)", start, end, callStart, callStart+len(callText))
			}
		})
	}
}

func TestIsNumericBindingRemainsNarrow(t *testing.T) {
	for _, source := range []string{
		"Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\nDim value As Variant\nDim IsNumeric As Long\nIf IsNumeric(value) Then\nProbe = 1\nElse\nProbe = 0\nEnd If\nEnd Function\n",
		"Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\nDim value As String\nIf IsNumeric(value) Then\nProbe = 1\nElse\nProbe = 0\nEnd If\nEnd Function\n",
		"Option Explicit\nPublic Function Probe(ByVal unused As Long) As Long\nDim value As Variant\nIf IsNumeric() Then\nProbe = 1\nElse\nProbe = 0\nEnd If\nEnd Function\n",
	} {
		result, err := checkRuntime(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true})
		if err != nil || result.ir == nil || result.ir.coverage.complete() || len(result.Gaps) == 0 {
			t.Fatalf("unsupported IsNumeric binding was accepted: result=%+v err=%v", result, err)
		}
		located := false
		for _, gap := range result.Gaps {
			if gap.Span.HasLocation() && gap.Span.Source().Text() == source {
				located = true
			}
		}
		if !located {
			t.Fatalf("incomplete IsNumeric binding lost source span: %+v", result.Gaps)
		}
	}
}

func TestStringConcatenationUsesExecutionBudgetAndSourceSpan(t *testing.T) {
	const text = `Option Explicit
Public Function JoinText(ByVal value As String) As String
JoinText = value & "x"
End Function
`
	_, err := ExecuteStringLongFunction(context.Background(), Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true}, "JoinText", "a", 4)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionBudget || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != text {
		t.Fatalf("String concatenation did not fail through the budget path with its source span: %v", err)
	}
}

func TestFirstCSVFieldStringResultAndConcatenation(t *testing.T) {
	data, err := os.ReadFile("testdata/first-csv-field.bas")
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: string(data), AttributesKnownEmpty: true}
	checked, checkErr := Check(input)
	if checkErr != nil || !checked.ir.coverage.complete() {
		t.Fatalf("FirstCSVField is not completely checked: gaps=%+v holes=%+v err=%v", checked.Gaps, checked.ir.coverage.holes, checkErr)
	}
	for _, tc := range []struct{ input, want string }{
		{`"a,b",tail`, "a,b"},
		{`"a""b",tail`, `a"b`},
		{"", ""},
		{",tail", ""},
		{`"",tail`, ""},
		{"hello,b", "hello"},
		{"BMP-あ,tail", "BMP-あ"},
		{"😀,tail", "😀"},
	} {
		got, err := ExecuteStringLongFunction(context.Background(), input, "FirstCSVField", tc.input, 10000)
		if err != nil || got.Value.Type != "String" || got.Value.String != tc.want {
			t.Fatalf("input=%q: result=%+v err=%v want=%q", tc.input, got, err, tc.want)
		}
	}
}

func TestUnassignedStringFunctionResultDefaultsEmpty(t *testing.T) {
	const text = "Option Explicit\nPublic Function NoAssignment(ByVal value As String) As String\nEnd Function\n"
	result, err := ExecuteStringLongFunction(context.Background(), Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true}, "NoAssignment", "input", 100)
	if err != nil || result.Value.Type != "String" || result.Value.String != "" {
		t.Fatalf("unassigned String result did not retain the empty default: result=%+v err=%v", result, err)
	}
}

func TestStringIntrinsicUserDeclarationsBlockNameOnlyBinding(t *testing.T) {
	for _, test := range []struct{ name, source string }{
		{
			"local variable",
			"Option Explicit\nPublic Function Measure(ByVal value As String) As Long\nDim Len As Long\nMeasure = Len(value)\nEnd Function\n",
		},
		{
			"same-module procedure",
			"Option Explicit\nPublic Function Measure(ByVal value As String) As Long\nMeasure = Len(value)\nEnd Function\nPrivate Function Len(ByVal value As Long) As Long\nLen = value\nEnd Function\n",
		},
		{
			"parameter name",
			"Option Explicit\nPublic Function Measure(ByVal Len As String) As Long\nMeasure = Len(\"x\")\nEnd Function\n",
		},
		{
			"Left$ local name",
			"Option Explicit\nPublic Function Measure(ByVal value As String) As String\nDim Left$ As String\nMeasure = Left$(value, 1)\nEnd Function\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := test.source
			input := Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true}
			checked, err := Check(input)
			if err != nil || checked.ir == nil || checked.ir.coverage.complete() {
				t.Fatalf("shadowed intrinsic was treated as a complete built-in binding: gaps=%v err=%v", checked.Gaps, err)
			}
			foundLocatedSource := false
			for _, gap := range checked.Gaps {
				if gap.Span.HasLocation() && gap.Span.Source().Text() == source {
					foundLocatedSource = true
				}
			}
			if !foundLocatedSource {
				t.Fatalf("missing source-local name conflict diagnostic: %+v", checked.Gaps)
			}
			_, err = ExecuteStringLongFunction(context.Background(), input, "Measure", "a,b", 100)
			executionErr, ok := errors.AsType[*ExecutionError](err)
			if !ok || executionErr.Code != ExecutionUnsupported {
				t.Fatalf("ambiguous intrinsic name reached VM execution: %v", err)
			}
		})
	}
}

func TestLongFunctionProfileDoesNotPromoteStringRuntime(t *testing.T) {
	for _, source := range []string{
		"Option Explicit\nPublic Function CountFields(ByVal row As String) As Long\nCountFields = Len(row)\nEnd Function\n",
		"Option Explicit\nPublic Function Measure(ByVal value As Long) As Long\nMeasure = Len(\"x\")\nEnd Function\n",
		"Option Explicit\nPublic Function Echo(ByVal value As String) As String\nEcho = value\nEnd Function\n",
	} {
		project, err := NewProject("ExecutionExperiment", []ModuleInput{{Name: "ExecutionModule", Text: source, AttributesKnownEmpty: true}})
		if err != nil {
			t.Fatal(err)
		}
		inspection, err := CheckLongFunctionFeaturesProfile(project)
		if err != nil || inspection.Verdict() == "valid" {
			t.Fatalf("Long-only static profile accepted String runtime facts: verdict=%s gaps=%v err=%v", inspection.Verdict(), inspection.Gaps, err)
		}
		lowering, runtime := LongFunctionExecutionSupport(inspection)
		if lowering == "supported" || runtime == "supported" {
			t.Fatalf("Long-only profile promoted String runtime support: lowering=%s runtime=%s", lowering, runtime)
		}
	}
}

func TestStringResultRejectsUnpairedUTF16Surrogate(t *testing.T) {
	const text = "Option Explicit\nPublic Function FirstUnit(ByVal value As String) As String\nFirstUnit = Mid$(value, 1, 1)\nEnd Function\n"
	result, err := ExecuteStringLongFunction(context.Background(), Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true}, "FirstUnit", "😀", 100)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != text || result.Value.Type != "" {
		t.Fatalf("unpaired UTF-16 surrogate was silently replaced or returned: result=%+v err=%v", result, err)
	}
	if got := mustSpanText(t, executionErr.Span); got != "Mid$(value, 1, 1)" {
		t.Fatalf("surrogate failure span = %q; want the RHS expression", got)
	}
}

func TestStringResultSpanTracksExecutedAssignment(t *testing.T) {
	const text = `Option Explicit
Public Function Bad(ByVal value As String) As String
Bad = ""
Bad = Mid$(value, 1, 1)
End Function
`
	_, err := ExecuteStringLongFunction(context.Background(), Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true}, "Bad", "😀", 100)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionUnsupported || mustSpanText(t, executionErr.Span) != "Mid$(value, 1, 1)" {
		t.Fatalf("last executed RHS span: %v", err)
	}
}

func TestStringResultSpanFollowsExecutedBranchAndLoop(t *testing.T) {
	for _, test := range []struct{ name, source string }{
		{
			name: "unexecuted earlier branch",
			source: `Option Explicit
Public Function Pick(ByVal value As String) As String
If Len(value) = 0 Then
Pick = ""
Else
Pick = Mid$(value, 1, 1)
End If
End Function
`,
		},
		{
			name: "last loop iteration",
			source: `Option Explicit
Public Function Pick(ByVal value As String) As String
Dim i As Long
For i = 1 To 2
Pick = Mid$(value, i, 1)
Next i
End Function
`,
		},
		{
			name: "Exit Function",
			source: `Option Explicit
Public Function Pick(ByVal value As String) As String
Pick = ""
Pick = Mid$(value, 1, 1)
Exit Function
Pick = "unreachable"
End Function
`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := ExecuteStringLongFunction(context.Background(), Input{ProjectName: "P", ModuleName: "M", Text: test.source, AttributesKnownEmpty: true}, "Pick", "😀", 100)
			executionErr, ok := errors.AsType[*ExecutionError](err)
			if !ok || executionErr.Code != ExecutionUnsupported || mustSpanText(t, executionErr.Span) != "Mid$(value, 1, 1)" && mustSpanText(t, executionErr.Span) != "Mid$(value, i, 1)" {
				t.Fatalf("surrogate result did not retain the executed assignment span: %v", err)
			}
		})
	}
}

func TestStringResultMayOverwriteIntermediateUnpairedSurrogate(t *testing.T) {
	const text = `Option Explicit
Public Function Repair(ByVal value As String) As String
Repair = Mid$(value, 1, 1)
Repair = value
End Function
`
	result, err := ExecuteStringLongFunction(context.Background(), Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true}, "Repair", "😀", 100)
	if err != nil || result.Value.Type != "String" || result.Value.String != "😀" {
		t.Fatalf("valid overwrite after intermediate UTF-16 unit failed: result=%+v err=%v", result, err)
	}
}

func TestStringResultMayRecombineIntermediateUTF16Units(t *testing.T) {
	const text = `Option Explicit
Public Function Repair(ByVal value As String) As String
Repair = Mid$(value, 1, 1) & Mid$(value, 2, 1)
End Function
`
	result, err := ExecuteStringLongFunction(context.Background(), Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true}, "Repair", "😀", 100)
	if err != nil || result.Value.Type != "String" || result.Value.String != "😀" {
		t.Fatalf("valid UTF-16 re-concatenation failed: result=%+v err=%v", result, err)
	}
}

func TestExecuteLongFunctionSumTo(t *testing.T) {
	for _, test := range []struct {
		name    string
		n, want int32
	}{
		{"standard sample", 100, 5050},
		{"different bound", 142, 10153},
		{"zero iterations", 0, 0},
		{"negative bound", -10, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := runSumTo(t, sumToSource, "SumTo", test.n, 100_000)
			if err != nil {
				t.Fatal(err)
			}
			if result.Value != (ExecutionValue{Type: "Long", Long: test.want}) || result.Instructions == 0 {
				t.Fatalf("got %+v", result)
			}
		})
	}
}

func TestExecuteFixedLongArrayValueAndBounds(t *testing.T) {
	const source = `Option Explicit
Public Function ReadWrite(ByVal i As Long) As Long
Dim a(0 To 4) As Long
Dim b(0 To 4) As Long
Dim temp As Long
a(i) = 41
a(i + 1) = 41
a(i) = a(i + 1)
temp = a(i)
b(i) = temp + 1
ReadWrite = b(i)
End Function
`
	result, err := runSumTo(t, source, "ReadWrite", 3, 100)
	if err != nil || result.Value.Long != 42 {
		t.Fatalf("ReadWrite: %+v, %v", result, err)
	}
	_, err = runSumTo(t, source, "ReadWrite", 5, 100)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionSubscriptOutOfRange || mustSpanText(t, executionErr.Span) != "a(i)" {
		t.Fatalf("out of range: %v", err)
	}
}

func TestFixedLongArrayFramesAreIndependent(t *testing.T) {
	const source = `Option Explicit
Public Function Main(ByVal ignored As Long) As Long
Main = Cell(1) + Cell(0)
End Function
Private Function Cell(ByVal flag As Long) As Long
Dim a(0 To 0) As Long
If flag = 1 Then
a(0) = 9
End If
Cell = a(0)
End Function
`
	result, err := runSumTo(t, source, "Main", 0, 1000)
	if err != nil || result.Value.Long != 9 {
		t.Fatalf("frame isolation: %+v, %v", result, err)
	}
}

func TestFixedArrayArithmeticReads(t *testing.T) {
	const source = `Option Explicit
Public Function Probe(ByVal i As Long) As Long
Dim data(0 To 4) As Long
data(i) = 40
data(i + 1) = 2
Probe = data(i) + data(i + 1)
End Function
`
	checked, err := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true})
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("array arithmetic binding gaps=%v err=%v", checked.Gaps, err)
	}
	result, err := runSumTo(t, source, "Probe", 2, 100)
	if err != nil || result.Value.Long != 42 {
		t.Fatalf("Probe: %+v %v", result, err)
	}
}

func TestFixedArrayOperationsInsideExistingFor(t *testing.T) {
	const source = `Option Explicit
Public Function ArrayTotal(ByVal unused As Long) As Long
Dim data(0 To 4) As Long
Dim i As Long
Dim total As Long
For i = 0 To 4
data(i) = i
total = total + data(i)
Next i
ArrayTotal = total
End Function
`
	result, err := runSumTo(t, source, "ArrayTotal", 0, 1000)
	if err != nil || result.Value.Long != 10 {
		t.Fatalf("ArrayTotal: %+v %v", result, err)
	}
}

func TestFixedArrayBubbleSortThroughByRefSwap(t *testing.T) {
	data, err := os.ReadFile("testdata/bubble-sort.bas")
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	checked, err := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true})
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("BubbleSort static coverage: err=%v gaps=%v violations=%v", err, checked.Gaps, checked.Violations)
	}
	operations := checked.ir.procedures[0].operations
	var outer *boundFor
	for _, operation := range operations {
		if operation.loop != nil {
			outer = operation.loop
			break
		}
	}
	if outer == nil || len(outer.body) != 1 || outer.body[0].loop == nil {
		t.Fatalf("separate nested loops were not preserved: %+v", operations)
	}
	inner := outer.body[0].loop
	if len(inner.body) != 1 || inner.body[0].branch == nil || len(inner.body[0].branch.then) != 1 {
		t.Fatalf("comparison If structure was not retained: %+v", inner.body)
	}
	call := inner.body[0].branch.then[0].call
	if call == nil || len(call.arguments) != 2 || call.arguments[0].value.array == nil || call.arguments[1].value.array == nil || call.arguments[0].value.declaration != call.arguments[1].value.declaration || call.arguments[0].value.array.index.declaration != inner.counter.id || call.arguments[1].value.array.index.declaration != outer.counter.id || call.arguments[0].formalIndex != 1 || call.arguments[1].formalIndex != 0 {
		t.Fatalf("ByRef element binding lost source order, array identity, or index IDs: %+v", call)
	}
	for i, argument := range call.arguments {
		access := argument.value.array
		if access.span.Source() != checked.ir.source || mustSpanText(t, access.span) != []string{"values(j)", "values(i)"}[i] {
			t.Fatalf("ByRef element source span %d: %+v", i, access)
		}
	}
	for _, test := range []struct{ input, want int32 }{{0, 12345}, {1, 12345}, {2, 11233}} {
		result, runErr := runSumTo(t, source, "BubbleSort", test.input, 100_000)
		if runErr != nil || result.Value.Long != test.want {
			t.Fatalf("BubbleSort(%d) = %+v, %v; want %d", test.input, result.Value, runErr, test.want)
		}
	}
}

func TestFixedArrayByRefAliasCellsAndErrorLocation(t *testing.T) {
	const aliases = `Option Explicit
Public Function AliasCells(ByVal unused As Long) As Long
Dim values(0 To 1) As Long
Call Bump(values(0), values(0))
Call Bump(values(0), values(1))
values(1) = Increment(values(1))
AliasCells = values(0) * 100 + values(1)
End Function
Private Sub Bump(ByRef first As Long, ByRef second As Long)
first = first + 1
second = second + 1
End Sub
Private Function Increment(ByVal value As Long) As Long
Increment = value + 1
End Function
`
	result, err := runSumTo(t, aliases, "AliasCells", 0, 1_000)
	if err != nil || result.Value.Long != 302 {
		t.Fatalf("same-element alias, distinct-element identity, ByVal copy: %+v, %v; want 302", result, err)
	}

	const outOfBounds = `Option Explicit
Public Function BadIndex(ByVal i As Long) As Long
Dim values(0 To 1) As Long
Call Touch(values(i), values(0))
BadIndex = values(0)
End Function
Private Sub Touch(ByRef first As Long, ByRef second As Long)
first = 1
second = 2
End Sub
`
	_, err = runSumTo(t, outOfBounds, "BadIndex", 2, 1_000)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionSubscriptOutOfRange || mustSpanText(t, executionErr.Span) != "values(i)" {
		t.Fatalf("ByRef array bounds must report error 9 at the actual element: %v", err)
	}
	const sourceOrder = `Option Explicit
Public Function FirstFailure(ByVal unused As Long) As Long
Dim values(0 To 1) As Long
Call Touch(values(2), values(32767 + 1))
FirstFailure = values(0)
End Function
Private Sub Touch(ByRef first As Long, ByRef second As Long)
End Sub
`
	_, err = runSumTo(t, sourceOrder, "FirstFailure", 0, 1_000)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionSubscriptOutOfRange || mustSpanText(t, executionErr.Span) != "values(2)" {
		t.Fatalf("ByRef indices must be evaluated in actual source order: %v", err)
	}
}

func TestFixedArrayByRefNamedArgumentsResolveInFormalOrder(t *testing.T) {
	for _, test := range []struct {
		name string
		call string
	}{
		{"actuals-reversed", "Call Touch(second:=values(9), first:=values(8))"},
		{"actuals-in-formal-order", "Call Touch(first:=values(8), second:=values(9))"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := "Option Explicit\nPublic Function FirstFailure(ByVal unused As Long) As Long\n" +
				"Dim values(0 To 1) As Long\n" + test.call + "\nFirstFailure = values(0)\nEnd Function\n" +
				"Private Sub Touch(ByRef first As Long, ByRef second As Long)\nEnd Sub\n"
			_, err := runSumTo(t, source, "FirstFailure", 0, 1_000)
			executionErr, ok := errors.AsType[*ExecutionError](err)
			if !ok || executionErr.Code != ExecutionSubscriptOutOfRange || mustSpanText(t, executionErr.Span) != "values(8)" {
				t.Fatalf("named ByRef array indices must resolve once in formal order: %v", err)
			}
		})
	}
}

func TestFixedLongArrayExplicitNonzeroLowerBound(t *testing.T) {
	const source = `Option Explicit
Public Function NonZero(ByVal unused As Long) As Long
Dim a(1 To 2) As Long
a(1) = 13
NonZero = a(1)
End Function
`
	result, err := runSumTo(t, source, "NonZero", 0, 100)
	if err != nil || result.Value.Long != 13 {
		t.Fatalf("nonzero lower bound: %+v %v", result, err)
	}
}

func TestFixedArrayUnsupportedShapesStayIncomplete(t *testing.T) {
	for _, decl := range []string{"Dim a() As Long", "Dim a(0 To 1, 0 To 1) As Long", "Dim a(0 To 1) As Integer", "Dim a(0 To 2147483647) As Long"} {
		t.Run(decl, func(t *testing.T) {
			text := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\n" + decl + "\nProbe = n\nEnd Function\n"
			checked, err := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: text, AttributesKnownEmpty: true})
			if err != nil || checked.ir == nil || checked.ir.coverage.complete() || len(checked.Gaps) == 0 {
				t.Fatalf("unsupported array shape was treated as complete: gaps=%v err=%v", checked.Gaps, err)
			}
		})
	}
	text := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim a(2 To 1) As Long\nProbe = n\nEnd Function\n"
	invalid, err := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: text, AttributesKnownEmpty: true})
	if err != nil || len(invalid.Violations) != 1 || invalid.Violations[0].Code != "compile.array-bounds" {
		t.Fatalf("reversed bounds must be a definite violation: violations=%v gaps=%v err=%v", invalid.Violations, invalid.Gaps, err)
	}
}

func TestFixedArrayInitializationHonorsBudgetAndCancellation(t *testing.T) {
	const source = `Option Explicit
Public Function Probe(ByVal unused As Long) As Long
Dim a(0 To 100) As Long
Probe = a(0)
End Function
`
	input := Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true}
	_, err := ExecuteLongFunction(context.Background(), input, "Probe", 0, 1)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionBudget || mustSpanText(t, executionErr.Span) != "a" {
		t.Fatalf("array allocation budget: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ExecuteLongFunction(ctx, input, "Probe", 0, 1000)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionCancelled || mustSpanText(t, executionErr.Span) != "a" {
		t.Fatalf("array initialization cancellation: %v", err)
	}
}

func TestExecuteLongFunctionComparisonIfAndExitFunction(t *testing.T) {
	const source = `Option Explicit
Public Function BaseCase(ByVal n As Long) As Long
If n <= 1 Then
BaseCase = n
Exit Function
Else
BaseCase = 200
End If
BaseCase = 300
End Function
`
	input := Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true}
	checked, err := Check(input)
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("static bound: ir=%v err=%v gaps=%v violations=%v", checked.ir, err, checked.Gaps, checked.Violations)
	}
	proc := checked.ir.procedures[0]
	if len(proc.operations) != 2 || proc.operations[0].branch == nil || len(proc.operations[0].branch.then) != 2 || len(proc.operations[0].branch.otherwise) != 1 || proc.operations[1].assignment == nil {
		t.Fatalf("If branches and following assignment not retained separately in Bound IR: %+v", proc.operations)
	}
	program, _, _, err := prepareLongFunction(checked.ir, "BaseCase")
	if err != nil || len(program) != 2 || program[0].Op != vm.If || program[1].Op != vm.AssignLong || len(program[0].Condition) != 5 || program[0].Condition[4].Op != vm.Compare || program[0].Then[1].Op != vm.ExitFunction || program[0].Else[0].Op != vm.AssignLong {
		t.Fatalf("Bound to VM lowering: program=%+v err=%v", program, err)
	}
	if got := mustSpanText(t, program[0].Condition[4].Span); got != "<=" {
		t.Fatalf("comparison instruction span = %q, want operator text", got)
	}
	if got := mustSpanText(t, program[0].Then[1].Span); got != "Exit Function" {
		t.Fatalf("Exit Function instruction span = %q, want statement text", got)
	}
	for _, test := range []struct{ n, want int32 }{{0, 0}, {1, 1}, {2, 300}, {7, 300}} {
		result, err := runSumTo(t, source, "BaseCase", test.n, 100)
		if err != nil || result.Value != (ExecutionValue{Type: "Long", Long: test.want}) {
			t.Fatalf("BaseCase(%d) = %+v, %v; want Long %d", test.n, result.Value, err, test.want)
		}
	}
}

func TestExecuteRecursiveLongFunctionCalls(t *testing.T) {
	const fibonacci = `Option Explicit
Public Function Fibonacci(ByVal n As Long) As Long
If n <= 1 Then
Fibonacci = n
Exit Function
End If
Fibonacci = Fibonacci(n - 1) + Fibonacci(n - 2)
End Function
`
	for _, test := range []struct {
		entry   string
		n, want int32
	}{
		{"Fibonacci", 10, 55}, {"fibonacci", 0, 0}, {"FIBONACCI", 1, 1},
	} {
		result, err := runSumTo(t, fibonacci, test.entry, test.n, 1_000_000)
		if err != nil || result.Value != (ExecutionValue{Type: "Long", Long: test.want}) {
			t.Fatalf("%s(%d) = %+v, %v; want Long %d", test.entry, test.n, result.Value, err, test.want)
		}
	}
	checked, err := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: fibonacci, AttributesKnownEmpty: true})
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("Fibonacci static coverage: err=%v gaps=%v violations=%v", err, checked.Gaps, checked.Violations)
	}
	proc := checked.ir.procedures[0]
	if len(checked.Calls) != 2 || len(proc.operations) != 2 || proc.operations[1].assignment == nil || proc.operations[1].assignment.value.binary == nil {
		t.Fatalf("recursive call binding was not retained: calls=%+v operations=%+v", checked.Calls, proc.operations)
	}
	for _, call := range checked.Calls {
		if call.Declaration.Span != proc.id.declaration || call.ReturnType.Text != "Long" || !call.ArgumentsChecked || len(call.Arguments) != 1 || call.Arguments[0].Parameter.Text != "n" || call.Arguments[0].SourceType != "Long" {
			t.Fatalf("call lost declaration/formal/actual evidence: %+v", call)
		}
	}

	const helper = `Option Explicit
Public Function Entry(ByVal n As Long) As Long
Entry = Helper(value:=n - 2) + 0
End Function
Public Function IntegerActual(ByVal n As Long) As Long
IntegerActual = Helper(10)
End Function
Private Function Helper(ByVal value As Long) As Long
Helper = value + 5
End Function
`
	result, err := runSumTo(t, helper, "Entry", 10, 1_000)
	if err != nil || result.Value.Long != 13 {
		t.Fatalf("different same-module Function call: %+v, %v; want 13", result, err)
	}
	result, err = runSumTo(t, helper, "IntegerActual", 0, 1_000)
	if err != nil || result.Value.Long != 15 {
		t.Fatalf("Integer actual to required Long formal: %+v, %v; want 15", result, err)
	}
	const reorderedArguments = `Option Explicit
Public Function Entry(ByVal seed As Long) As Long
Entry = Combine(second:=seed - 2, first:=seed + 1)
End Function
Private Function Combine(ByVal first As Long, ByVal second As Long) As Long
Combine = first * 100 + second
End Function
`
	reorderedChecked, checkErr := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: reorderedArguments, AttributesKnownEmpty: true})
	if checkErr != nil || reorderedChecked.ir == nil || !reorderedChecked.ir.coverage.complete() {
		t.Fatalf("reordered multi-argument call coverage: err=%v gaps=%v violations=%v", checkErr, reorderedChecked.Gaps, reorderedChecked.Violations)
	}
	programs, entry, checkErr := prepareCallableModule(reorderedChecked.ir, "Entry")
	if checkErr != nil {
		t.Fatalf("reordered multi-argument lowering: %v", checkErr)
	}
	var call *vm.Instruction
	for i := range programs[entry].Code {
		for j := range programs[entry].Code[i].Value {
			if programs[entry].Code[i].Value[j].Op == vm.CallFunction {
				call = &programs[entry].Code[i].Value[j]
			}
		}
	}
	if call == nil || len(call.ArgumentParameters) != 2 || call.ArgumentParameters[0] != 1 || call.ArgumentParameters[1] != 0 {
		t.Fatalf("source-order actuals must map to declared formal ordinals: %+v", call)
	}
	result, err = runSumTo(t, reorderedArguments, "Entry", 10, 1_000)
	if err != nil || result.Value.Long != 1_108 {
		t.Fatalf("reordered required ByVal Long arguments: %+v, %v; want 1108", result, err)
	}
	const mutual = `Option Explicit
Public Function A(ByVal n As Long) As Long
Dim held As Long
If n <= 0 Then
A = 0
Exit Function
End If
held = B(n - 1)
A = held + 1
End Function
Private Function B(ByVal n As Long) As Long
Dim held As Long
If n <= 0 Then
B = 0
Exit Function
End If
held = A(n - 1)
B = held + 1
End Function
`
	mutualChecked, checkErr := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: mutual, AttributesKnownEmpty: true})
	if checkErr != nil || mutualChecked.ir == nil || !mutualChecked.ir.coverage.complete() {
		t.Fatalf("mutual recursion static coverage: err=%v gaps=%v violations=%v", checkErr, mutualChecked.Gaps, mutualChecked.Violations)
	}
	result, err = runSumTo(t, mutual, "A", 6, 10_000)
	if err != nil || result.Value.Long != 6 {
		t.Fatalf("mutual recursion and local frame slots: %+v, %v; want 6", result, err)
	}
	_, err = runSumTo(t, fibonacci, "Fibonacci", 10, 1)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionBudget || !executionErr.Span.HasLocation() {
		t.Fatalf("recursive calls must share the entry instruction budget: %v", err)
	}
}

func TestRecursiveCallsRespectDepthOverflowAndUnsupportedBinding(t *testing.T) {
	const deep = `Option Explicit
Public Function Deep(ByVal n As Long) As Long
Deep = Deep(n)
End Function
`
	_, err := runSumTo(t, deep, "Deep", 0, 10_000)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	spanText := ""
	if ok && executionErr.Span.HasLocation() {
		start, end := executionErr.Span.Bounds()
		spanText = executionErr.Span.Source().Text()[start:end]
	}
	if !ok || executionErr.Code != ExecutionCallDepthLimit || spanText != "Deep(n)" {
		t.Fatalf("recursive depth limit must fail at the call site: %v", err)
	}

	const overflow = `Option Explicit
Public Function OverflowValue(ByVal n As Long) As Long
OverflowValue = n + n
End Function
`
	_, err = runSumTo(t, overflow, "OverflowValue", 2_147_483_647, 1_000)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionOverflow || !executionErr.Span.HasLocation() {
		t.Fatalf("Long overflow in called expressions: %v", err)
	}

	const byref = `Option Explicit
Public Function Entry(ByVal n As Long) As Long
Entry = Other(n)
End Function
Private Function Other(ByRef value As Long) As Long
Other = value
End Function
`
	_, err = runSumTo(t, byref, "Entry", 2, 1_000)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != byref {
		t.Fatalf("reachable ByRef Function must stay unsupported: %v", err)
	}
}

func TestExecuteByRefSwapThroughStandardModuleProcedure(t *testing.T) {
	const source = `Option Explicit
Public Function Exchange(ByVal n As Long) As Long
Dim leftValue As Long
Dim rightValue As Long
leftValue = n
rightValue = 9
Call Swap(second:=rightValue, first:=leftValue)
Exchange = leftValue * 100 + rightValue
End Function
Private Sub Swap(ByRef first As Long, ByRef second As Long)
Dim temporary As Long
temporary = first
first = second
second = temporary
End Sub
`
	checked, err := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true})
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("static facts: err=%v gaps=%v violations=%v", err, checked.Gaps, checked.Violations)
	}
	var call *boundCall
	for _, operation := range checked.ir.procedures[0].operations {
		if operation.call != nil {
			call = operation.call
		}
	}
	if call == nil || len(call.arguments) != 2 || call.arguments[0].formalIndex != 1 || call.arguments[1].formalIndex != 0 || call.arguments[0].value.declaration == call.arguments[1].value.declaration {
		t.Fatalf("named source order lost actual/formal declaration identity: %+v", call)
	}
	result, err := runSumTo(t, source, "Exchange", 3, 1_000)
	if err != nil || result.Value.Long != 903 {
		t.Fatalf("Exchange(3) = %+v, %v; want 903", result, err)
	}
}

func TestExecuteByRefAliasingUsesOneCallerCell(t *testing.T) {
	const source = `Option Explicit
Public Function AliasCheck(ByVal n As Long) As Long
Dim value As Long
value = n
Call IncrementTwice(value, value)
AliasCheck = value
End Function
Private Sub IncrementTwice(ByRef first As Long, ByRef second As Long)
first = first + 1
second = second + 1
End Sub
`
	result, err := runSumTo(t, source, "AliasCheck", 3, 1_000)
	if err != nil || result.Value.Long != 5 {
		t.Fatalf("same-cell alias result = %+v, %v; want 5", result, err)
	}
}

func TestExecuteByRefSubKeepsByValEntryCopy(t *testing.T) {
	const source = `Option Explicit
Public Function CopyCheck(ByVal n As Long) As Long
Dim localValue As Long
localValue = n
Call Increment(localValue)
CopyCheck = n * 100 + localValue
End Function
Private Sub Increment(ByRef target As Long)
target = target + 1
End Sub
`
	result, err := runSumTo(t, source, "CopyCheck", 3, 1_000)
	if err != nil || result.Value.Long != 304 {
		t.Fatalf("ByVal entry copy = %+v, %v; want 304", result, err)
	}
}

func TestExecuteByRefSubUnsupportedShapesFailBeforeExecution(t *testing.T) {
	for _, test := range []struct{ name, source string }{
		{"parenthesized", `Option Explicit
Public Function Entry(ByVal n As Long) As Long
Dim value As Long
value = n
Call Increment((value))
Entry = value
End Function
Private Sub Increment(ByRef target As Long)
target = target + 1
End Sub
`},
		{"forwarded-parameter", `Option Explicit
Public Function Entry(ByVal n As Long) As Long
Dim value As Long
value = n
Call Forward(value)
Entry = value
End Function
Private Sub Forward(ByRef target As Long)
Call Increment(target)
End Sub
Private Sub Increment(ByRef target As Long)
target = target + 1
End Sub
`},
		{"unknown-target", `Option Explicit
Public Function Entry(ByVal n As Long) As Long
Dim value As Long
value = n
Call MissingProcedure(value)
Entry = value
End Function
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := runSumTo(t, test.source, "Entry", 3, 1_000)
			executionErr, ok := errors.AsType[*ExecutionError](err)
			if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != test.source {
				t.Fatalf("unsupported ByRef shape must fail before execution with original source span: %v", err)
			}
		})
	}
}

func TestExecuteByRefSubPreservesStaticTypeViolation(t *testing.T) {
	const source = `Option Explicit
Public Function Entry(ByVal n As Long) As Long
Dim textValue As String
Call Increment(textValue)
Entry = n
End Function
Private Sub Increment(ByRef target As Long)
target = target + 1
End Sub
`
	checked, err := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true})
	if err != nil || !slices.Contains(codes(checked), "compile.argument-type") {
		t.Fatalf("other-type ByRef input lost static mismatch: err=%v violations=%v", err, codes(checked))
	}
	_, err = runSumTo(t, source, "Entry", 3, 1_000)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionInvalidInput {
		t.Fatalf("known type violation reached execution: %v", err)
	}
}

func TestExecuteByRefSubSharesCallDepthLimitAndSourceSpan(t *testing.T) {
	const source = `Option Explicit
Public Function Entry(ByVal n As Long) As Long
Dim value As Long
value = n
Call Looping(value)
Entry = value
End Function
Private Sub Looping(ByRef current As Long)
Dim nextValue As Long
nextValue = current
Call Looping(nextValue)
End Sub
`
	_, err := runSumTo(t, source, "Entry", 1, 10_000)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionCallDepthLimit || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != source {
		t.Fatalf("recursive Sub must use bounded frames and original call span: %v", err)
	}
	start, end := executionErr.Span.Bounds()
	if got := source[start:end]; got != "Call Looping(nextValue)" {
		t.Fatalf("depth failure span = %q", got)
	}
}

func TestExecuteLongFunctionAllCheckedNumericComparisons(t *testing.T) {
	const template = `Option Explicit
Public Function CompareValue(ByVal n As Long) As Long
If n OP 1 Then
CompareValue = 1
Else
CompareValue = 0
End If
End Function
`
	for _, test := range []struct {
		op   string
		want int32
	}{{"=", 0}, {"<>", 1}, {"<", 0}, {">", 1}, {"<=", 0}, {">=", 1}} {
		t.Run(test.op, func(t *testing.T) {
			source := strings.Replace(template, "OP", test.op, 1)
			result, err := runSumTo(t, source, "CompareValue", 2, 100)
			if err != nil || result.Value != (ExecutionValue{Type: "Long", Long: test.want}) {
				t.Fatalf("Long/Integer comparison %s: got %+v, %v; want %d", test.op, result.Value, err, test.want)
			}
		})
	}
}

func TestExecuteBooleanNotLiteralsAndComparisonPrecedence(t *testing.T) {
	issue12Source, err := os.ReadFile("testdata/issue12-not.bas")
	if err != nil {
		t.Fatal(err)
	}
	checked, err := checkRuntime(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: string(issue12Source), AttributesKnownEmpty: true})
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("Issue 12 bound facts: err=%v gaps=%v violations=%v", err, checked.Gaps, checked.Violations)
	}
	program, _, _, err := prepareLongFunction(checked.ir, "HasNonNumeric")
	if err != nil {
		t.Fatal(err)
	}
	var condition []vm.Instruction
	for _, operation := range program {
		if operation.Op == vm.For {
			for _, nested := range operation.Body {
				if nested.Op == vm.If {
					condition = nested.Condition
				}
			}
		}
	}
	counts := map[vm.Op]int{}
	for _, instruction := range condition {
		counts[instruction.Op]++
	}
	if counts[vm.LoadArrayValueString] != 1 || counts[vm.CallIntrinsic] != 1 || counts[vm.NotBoolean] != 1 {
		t.Fatalf("Not IsNumeric array operand must be lowered once: %v", condition)
	}

	const literalSource = `Option Explicit
Public Function LiteralNot(ByVal n As Long) As Long
Dim result As Long
If Not True Then
result = 1
Else
result = 0
End If
If Not False Then
result = result + 2
End If
LiteralNot = result
End Function
`
	const comparisonSource = `Option Explicit
Public Function ComparisonNot(ByVal n As Long) As Long
If Not (n = 1) Then
ComparisonNot = 1
End If
End Function
`
	for _, test := range []struct {
		entry  string
		input  int32
		want   int32
		source string
	}{{"LiteralNot", 0, 2, literalSource}, {"ComparisonNot", 1, 0, comparisonSource}, {"ComparisonNot", 2, 1, comparisonSource}} {
		result, err := runSumTo(t, test.source, test.entry, test.input, 1_000)
		if err != nil || result.Value.Long != test.want {
			t.Fatalf("%s(%d) = %+v, %v; want %d", test.entry, test.input, result.Value, err, test.want)
		}
	}
}

func TestNotRejectsNumericOperandAndPreservesBudgetCancellation(t *testing.T) {
	const numeric = `Option Explicit
Public Function InvalidNot(ByVal n As Long) As Long
If Not n Then
InvalidNot = 1
End If
End Function
`
	const variant = `Option Explicit
Public Function InvalidNot(ByVal n As Long) As Long
Dim value As Variant
value = Split("1", ",")
If Not value Then
InvalidNot = 1
End If
End Function
`
	for _, unsupportedSource := range []string{numeric, variant} {
		_, err := runSumTo(t, unsupportedSource, "InvalidNot", 0, 1_000)
		unsupportedErr, ok := errors.AsType[*ExecutionError](err)
		if !ok || unsupportedErr.Code != ExecutionUnsupported {
			t.Fatalf("numeric or Variant Not must remain unsupported: %v", err)
		}
	}

	_, err := runSumTo(t, "Option Explicit\nPublic Function LiteralNot(ByVal n As Long) As Long\nIf Not True Then\nLiteralNot = 1\nEnd If\nEnd Function\n", "LiteralNot", 0, 1)
	budgetErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || budgetErr.Code != ExecutionBudget || !budgetErr.Span.HasLocation() {
		t.Fatalf("Not must share the expression budget and source location: %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ExecuteLongFunction(canceled, Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: "Option Explicit\nPublic Function LiteralNot(ByVal n As Long) As Long\nIf Not True Then\nLiteralNot = 1\nEnd If\nEnd Function\n", AttributesKnownEmpty: true}, "LiteralNot", 0, 100)
	cancelErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || cancelErr.Code != ExecutionCancelled {
		t.Fatalf("Not must preserve cancellation: %v", err)
	}
}

func TestExecuteLongFunctionTypeNamesAreCaseInsensitive(t *testing.T) {
	for _, test := range []struct {
		name, source string
	}{
		{"parameter", strings.Replace(sumToSource, "n As Long", "n As long", 1)},
		{"result", strings.Replace(sumToSource, ") As Long", ") As lOnG", 1)},
		{"local", strings.Replace(sumToSource, "i As Long", "i As lOnG", 1)},
		{"other local", strings.Replace(sumToSource, "total As Long", "total As LONG", 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := runSumTo(t, test.source, "SumTo", 100, 100_000)
			if err != nil {
				t.Fatal(err)
			}
			if result.Value != (ExecutionValue{Type: "Long", Long: 5050}) {
				t.Fatalf("got %+v", result.Value)
			}
		})
	}
}

func TestExecuteLongFunctionStillRejectsUnknownTypes(t *testing.T) {
	for _, source := range []string{
		strings.Replace(sumToSource, "n As Long", "n As Widget", 1),
		strings.Replace(sumToSource, "total As Long", "total As Widget", 1),
	} {
		_, err := runSumTo(t, source, "SumTo", 100, 100_000)
		executionErr, ok := errors.AsType[*ExecutionError](err)
		if !ok || executionErr.Code != ExecutionUnsupported {
			t.Fatalf("unknown type should remain unsupported: %v", err)
		}
	}
}

func TestExecuteLongFunctionUsesBindingsAndRejectsUnsupported(t *testing.T) {
	text := `Option Explicit
Public Function Accumulate(ByVal limit As Long) As Long
Dim cursor As Long
Dim subtotal As Long
For cursor = 1 To limit
subtotal = subtotal + cursor
Next cursor
Accumulate = subtotal
End Function
`
	result, err := runSumTo(t, text, "aCCUMULATE", 100, 100_000)
	if err != nil || result.Value.Long != 5050 {
		t.Fatalf("renamed identifiers: %+v %v", result, err)
	}
	for _, source := range []string{
		strings.Replace(sumToSource, "total = total + i", "total = total + 2147483647", 1),
		"Option Explicit\nPrivate Function SumTo(ByVal n As Long) As Long\nSumTo = n\nEnd Function\n",
		strings.Replace(sumToSource, "n As Long", "n As Widget", 1),
		strings.Replace(sumToSource, "i As Long", "i As Widget", 1),
	} {
		if _, err := runSumTo(t, source, "SumTo", 100, 100_000); err == nil {
			t.Fatalf("unsupported or invalid program executed: %s", source)
		}
	}
}

func TestExecuteForCounterStateAndZeroStepBudget(t *testing.T) {
	text := `Option Explicit
Public Function AfterLoop(ByVal limit As Long) As Long
Dim cursor As Long
For cursor = 1 To limit
Next cursor
AfterLoop = cursor
End Function
`
	for _, test := range []struct{ n, want int32 }{{3, 4}, {0, 1}} {
		result, err := runSumTo(t, text, "AfterLoop", test.n, 100)
		if err != nil || result.Value.Long != test.want {
			t.Fatalf("counter after loop n=%d: %+v %v", test.n, result, err)
		}
	}
	zeroStep := strings.Replace(sumToSource, "For i = 1 To n", "For i = 1 To n Step 0", 1)
	_, err := runSumTo(t, zeroStep, "SumTo", 100, 100)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("zero-step loop must remain bounded by budget: %v", err)
	}
}

func TestExecuteForReadsCounterSlotAfterBody(t *testing.T) {
	const source = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\n" +
		"Dim i As Long\nFor i = 1 To n\ni = i + 1\nNext i\nProbe = i\nEnd Function\n"
	input := Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: source, AttributesKnownEmpty: true}
	checked, err := Check(input)
	if err != nil || checked.ir == nil || len(checked.ir.procedures) != 1 {
		t.Fatalf("Probe binding: ir=%+v err=%v", checked.ir, err)
	}
	proc := &checked.ir.procedures[0]
	if len(proc.operations) != 2 || proc.operations[0].loop == nil || len(proc.operations[0].loop.body) != 1 {
		t.Fatalf("Probe For body was not retained in bound loop IR: %+v", proc.operations)
	}
	loop := proc.operations[0].loop
	counter := loop.counter.id
	assignment := loop.body[0].assignment
	if assignment == nil || assignment.target.id != counter || assignment.value.binary == nil || assignment.value.binary.left.declaration != counter {
		t.Fatalf("Probe body does not read and write the For counter declaration: loop=%+v assignment=%+v", loop, assignment)
	}
	program, _, slots, err := prepareLongFunction(checked.ir, "Probe")
	if err != nil || len(program) != 2 || program[0].Op != vm.For || len(program[0].Body) != 1 {
		t.Fatalf("Probe bytecode lowering: program=%+v err=%v", program, err)
	}
	body := program[0].Body[0]
	location, hasLocation := slots[counter]
	if body.Op != vm.AssignLong || body.Location != location || !hasLocation {
		t.Fatalf("Probe bytecode does not write the shared counter slot: body=%+v slots=%v", body, slots)
	}
	loadsCounter := false
	for _, instruction := range body.Value {
		loadsCounter = loadsCounter || instruction.Op == vm.LoadLong && instruction.Location == location
	}
	if !loadsCounter {
		t.Fatalf("Probe body bytecode does not read the counter slot: %v", body.Value)
	}
	result, err := executeBoundLongFunction(context.Background(), checked.ir, "Probe", 5, 100)
	if err != nil || result.Value.Long != 7 {
		t.Fatalf("Probe(5) = %#v, %v; want Long 7", result, err)
	}
}

func TestExecuteForCounterMutationAndOverflow(t *testing.T) {
	const negativeStep = `Option Explicit
Public Function CountDown(ByVal unused As Long) As Long
Dim i As Long
For i = 5 To 1 Step 0 - 1
i = i - 1
Next i
CountDown = i
End Function
`
	result, err := runSumTo(t, negativeStep, "CountDown", 0, 100)
	if err != nil || result.Value.Long != -1 {
		t.Fatalf("negative Step with body counter mutation: %+v %v; want Long -1", result, err)
	}
	const overflow = `Option Explicit
Public Function OverflowNext(ByVal unused As Long) As Long
Dim i As Long
For i = 1 To 2
i = unused
Next i
OverflowNext = i
End Function
`
	_, err = runSumTo(t, overflow, "OverflowNext", int32(2147483647), 100)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionOverflow {
		t.Fatalf("Next overflow after body mutation: got %v", err)
	}
}

func TestExecuteLongFunctionSeparatesRuntimeFailures(t *testing.T) {
	_, err := runSumTo(t, sumToSource, "SumTo", 65_536, 1_000_000)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionOverflow {
		t.Fatalf("overflow: got %v", err)
	}
	_, err = runSumTo(t, sumToSource, "SumTo", 100, 1)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("budget: got %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ExecuteLongFunction(canceled, Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: sumToSource, AttributesKnownEmpty: true}, "SumTo", 100, 100)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionCancelled {
		t.Fatalf("cancellation: got %v", err)
	}
	if _, err := runSumTo(t, sumToSource, "SumTo", 100, 0); err == nil {
		t.Fatal("zero budget should be invalid input")
	} else if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionInvalidInput {
		t.Fatalf("invalid input: got %v", err)
	}
}

func TestExecutionFailuresRetainCurrentInstructionSource(t *testing.T) {
	checked, err := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: sumToSource, AttributesKnownEmpty: true})
	if err != nil || checked.ir == nil {
		t.Fatalf("check source: ir=%v err=%v", checked.ir, err)
	}
	for _, test := range []struct {
		name   string
		arg    int32
		budget uint64
		code   ExecutionErrorCode
		text   string
	}{
		{name: "arithmetic overflow", arg: 65_536, budget: 1_000_000, code: ExecutionOverflow, text: "+"},
		{name: "budget", arg: 100, budget: 1, code: ExecutionBudget, text: "1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := executeBoundLongFunction(context.Background(), checked.ir, "SumTo", test.arg, test.budget)
			executionErr, ok := errors.AsType[*ExecutionError](err)
			if !ok || executionErr.Code != test.code || !executionErr.Span.HasLocation() {
				t.Fatalf("failure did not retain source span: %v", err)
			}
			if executionErr.Span.Source() != checked.ir.source {
				t.Fatal("runtime span refers to a different source snapshot")
			}
			start, end := executionErr.Span.Bounds()
			if got := checked.ir.source.Text()[start:end]; got != test.text {
				t.Fatalf("failure span text = %q, want %q", got, test.text)
			}
		})
	}
}
