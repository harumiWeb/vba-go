package compile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSumCSVVerticalSlice(t *testing.T) {
	sourceBytes, err := os.ReadFile(filepath.Join("testdata", "sum-csv.bas"))
	if err != nil {
		t.Fatal(err)
	}
	sourceText := string(sourceBytes)
	input := Input{ProjectName: "Experiment", ModuleName: "SumCSVModule", Text: sourceText, AttributesKnownEmpty: true}
	checked, checkErr := checkRuntime(input)
	if checkErr != nil || len(checked.Gaps) != 0 {
		t.Fatalf("runtime check gaps = %#v; err=%v", checked.Gaps, checkErr)
	}
	for _, test := range []struct {
		input string
		want  float64
	}{
		{"", 0},
		{"1,2.5,-3,ignored", 0.5},
		{"-10.25,0,2.5", -7.75},
	} {
		got, err := ExecuteStringRuntimeFunction(context.Background(), input, "SumCSV", test.input, 10000)
		if err != nil {
			if executionErr, ok := err.(*ExecutionError); ok {
				start, end := executionErr.Span.Bounds()
				t.Fatalf("SumCSV(%q): %v span=%d:%d source=%q", test.input, err, start, end, sourceText[start:end])
			}
			t.Fatalf("SumCSV(%q): %v", test.input, err)
		}
		if got.Value.Type != "Double" || got.Value.Double != test.want {
			t.Fatalf("SumCSV(%q) = %+v, want Double %v", test.input, got.Value, test.want)
		}
	}
}

func TestIssue5UnallocatedArrayBoundsClassificationIsPreserved(t *testing.T) {
	sourceBytes, err := os.ReadFile(filepath.Join("..", "..", "conformance", "differential", "item5", "split-empty-bounds.bas"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "Experiment", ModuleName: "Item5Probe", Text: string(sourceBytes), AttributesKnownEmpty: true}
	for _, tc := range []struct {
		entry, expression string
	}{
		{"UnallocatedLBound", "LBound(parts)"},
		{"UnallocatedUBound", "UBound(parts)"},
	} {
		_, runErr := ExecuteStringRuntimeFunction(t.Context(), input, tc.entry, "", 10000)
		executionErr, ok := errors.AsType[*ExecutionError](runErr)
		if !ok || executionErr.Code != ExecutionSubscriptOutOfRange {
			t.Errorf("%s error = %v, want guest error 9", tc.entry, runErr)
			continue
		}
		if number, known := executionErr.Number(); number != 9 || !known {
			t.Errorf("%s error number = (%d, %t), want (9, true)", tc.entry, number, known)
		}
		start, end := executionErr.Span.Bounds()
		if start < 0 || end > len(sourceBytes) || string(sourceBytes[start:end]) != tc.expression {
			t.Errorf("%s source span = [%d,%d), want the %s call", tc.entry, start, end, tc.expression)
		}
	}
}

func TestVariantSplitStringElementAssignmentAndDoubleIsNumeric(t *testing.T) {
	const sourceText = `Option Explicit
Public Function Probe(ByVal row As String) As Long
    Dim fields As Variant
    Dim field As String
    Dim value As Variant
    fields = Split(row, ",")
    field = fields(0)
    value = CDbl(fields(0))
    If IsNumeric(value) Then
        Probe = VarType(value)
    End If
End Function
`
	got, err := ExecuteStringRuntimeFunction(context.Background(), Input{ProjectName: "Experiment", ModuleName: "ProbeModule", Text: sourceText, AttributesKnownEmpty: true}, "Probe", "-2.75,not-read", 10000)
	if err != nil {
		t.Fatal(err)
	}
	if got.Value.Type != "Long" || got.Value.Long != 5 {
		t.Fatalf("Probe result = %+v, want Long VarType(Double)=5", got.Value)
	}
}

func TestSplitDefaultDelimiterVariantBoundsAndElements(t *testing.T) {
	sourceBytes, err := os.ReadFile(filepath.Join("testdata", "split-default.bas"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "Experiment", ModuleName: "SplitDefaultModule", Text: string(sourceBytes), AttributesKnownEmpty: true}
	for _, tc := range []struct {
		function string
		argument string
		wantType string
		wantLong int32
		wantText string
	}{
		{"DefaultUpper", "alpha  beta\tgamma", "Long", 2, ""},
		{"DefaultFirst", "alpha  beta\tgamma", "String", 0, "alpha"},
		{"DefaultSecond", "alpha  beta\tgamma", "String", 0, ""},
		{"DefaultFirst", "alpha\tbeta gamma", "String", 0, "alpha\tbeta"},
		{"ExplicitSpaceFirst", "alpha\tbeta gamma", "String", 0, "alpha\tbeta"},
		{"ExplicitSpaceSecond", "alpha  beta\tgamma", "String", 0, ""},
		{"ExplicitEmptyFirst", "alpha,beta", "String", 0, "alpha,beta"},
		{"CustomUpper", "alpha,beta", "Long", 1, ""},
		{"CustomFirst", "alpha,beta", "String", 0, "alpha"},
	} {
		got, runErr := ExecuteStringRuntimeFunction(t.Context(), input, tc.function, tc.argument, 10000)
		if runErr != nil {
			t.Fatalf("%s(%q): %v", tc.function, tc.argument, runErr)
		}
		if got.Value.Type != tc.wantType || got.Value.Long != tc.wantLong || got.Value.String != tc.wantText {
			t.Errorf("%s(%q) = %+v, want %s %q", tc.function, tc.argument, got.Value, tc.wantType, tc.wantText)
		}
	}
}

func TestIssue5SplitBoundsMatchSavedExcelCases(t *testing.T) {
	sourceBytes, err := os.ReadFile(filepath.Join("..", "..", "conformance", "differential", "item5", "split-empty-bounds.bas"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "Experiment", ModuleName: "Item5Probe", Text: string(sourceBytes), AttributesKnownEmpty: true}
	for _, tc := range []struct {
		entry string
		arg   string
		want  int32
	}{
		{"EmptySplitLBound", "", 0},
		{"EmptySplitUBound", "", -1},
		{"EmptySplitLoopCount", "", 0},
		{"NonemptySplitLBound", "alpha,beta", 0},
		{"NonemptySplitUBound", "alpha,beta", 1},
		{"NonemptySplitLoopCount", "alpha,beta", 2},
	} {
		got, runErr := ExecuteStringRuntimeFunction(t.Context(), input, tc.entry, tc.arg, 10000)
		if runErr != nil {
			t.Fatalf("%s(%q): %v", tc.entry, tc.arg, runErr)
		}
		if got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Errorf("%s(%q) = %+v, want typed Long %d", tc.entry, tc.arg, got.Value, tc.want)
		}
	}
}
