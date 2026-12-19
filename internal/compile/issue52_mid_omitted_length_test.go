package compile

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestIssue52MidOmittedLengthTypedStringExecution(t *testing.T) {
	data, err := os.ReadFile("testdata/issue52-mid-omitted-length.bas")
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "Issue52", ModuleName: "MidCases", Text: string(data), AttributesKnownEmpty: true}
	for _, tc := range []struct {
		entry, row, want string
	}{
		{"Payload", "ID:0012", "0012"},
		{"EmptyPayload", "", ""},
		{"FromFirst", "ID:0012", "ID:0012"},
		{"LastCharacter", "last", "t"},
		{"BeyondEnd", "last", ""},
		{"LongStart", "ID:0012", "0012"},
		{"ExplicitZero", "ID:0012", ""},
		{"ThreeArgumentControl", "ID:0012", "0012"},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			got, runErr := ExecuteStringRuntimeFunction(t.Context(), input, tc.entry, tc.row, 10_000)
			if runErr != nil || got.Value.Type != "String" || got.Value.String != tc.want {
				t.Fatalf("%s(%q) = %+v, %v; want String %q", tc.entry, tc.row, got.Value, runErr, tc.want)
			}
		})
	}
}

func TestIssue52MidOmittedLengthPreservesUTF16OutputBoundary(t *testing.T) {
	data, err := os.ReadFile("testdata/issue52-mid-omitted-length.bas")
	if err != nil {
		t.Fatal(err)
	}
	sourceText := string(data)
	_, runErr := ExecuteStringRuntimeFunction(t.Context(), Input{ProjectName: "Issue52", ModuleName: "MidCases", Text: sourceText, AttributesKnownEmpty: true}, "Utf16TrailingUnit", "😀", 10_000)
	executionErr, ok := errors.AsType[*ExecutionError](runErr)
	if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != sourceText {
		t.Fatalf("trailing UTF-16 unit = %v; want unsupported output with source location", runErr)
	}
	start, end := executionErr.Span.Bounds()
	if got := sourceText[start:end]; got != "Mid$(row, 2)" {
		t.Fatalf("UTF-16 boundary span = %q; want executed Mid$ call", got)
	}
}

func TestIssue52MidOmittedLengthKeepsPreOneStartUnsupported(t *testing.T) {
	data, err := os.ReadFile("testdata/issue52-mid-omitted-length.bas")
	if err != nil {
		t.Fatal(err)
	}
	sourceText := string(data)
	for _, entry := range []string{"BeforeStartZero", "BeforeStartNegative"} {
		t.Run(entry, func(t *testing.T) {
			_, runErr := ExecuteStringRuntimeFunction(t.Context(), Input{ProjectName: "Issue52", ModuleName: "MidCases", Text: sourceText, AttributesKnownEmpty: true}, entry, "abc", 10_000)
			executionErr, ok := errors.AsType[*ExecutionError](runErr)
			if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != sourceText {
				t.Fatalf("%s = %v; want source-located Unsupported", entry, runErr)
			}
			start, end := executionErr.Span.Bounds()
			if got := sourceText[start:end]; !strings.HasPrefix(got, "Mid$(row,") {
				t.Fatalf("%s unsupported span = %q; want the Mid$ call", entry, got)
			}
		})
	}
}

func TestIssue52MidOmittedLengthRejectsUnsupportedTypesAndAritiesAtSource(t *testing.T) {
	for _, tc := range []struct {
		name, call, code, sourceText string
	}{
		{"missing start", "Mid$(row)", "compile.intrinsic-arguments-unverified", "Mid$(row)"},
		{"extra argument", "Mid$(row, 1, 1, 1)", "compile.intrinsic-arguments-unverified", "Mid$(row, 1, 1, 1)"},
		{"wrong text type", "Mid$(1, 4)", "compile.intrinsic-argument-type", "1"},
		{"wrong start type", `Mid$(row, "x")`, "compile.intrinsic-argument-type", `"x"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sourceText := "Option Explicit\nPublic Function Probe(ByVal row As String) As String\nProbe = " + tc.call + "\nEnd Function\n"
			checked, err := Check(Input{ProjectName: "P", ModuleName: "M", Text: sourceText, AttributesKnownEmpty: true})
			if err != nil || checked.ir == nil || checked.ir.coverage.complete() {
				t.Fatalf("unsupported call passed checks: coverage=%+v err=%v", checked.ir, err)
			}
			wantStart := strings.Index(sourceText, tc.sourceText)
			for _, gap := range checked.Gaps {
				start, end := gap.Span.Bounds()
				if string(gap.Code) == tc.code && gap.Span.HasLocation() && start == wantStart && end == wantStart+len(tc.sourceText) {
					return
				}
			}
			t.Fatalf("missing %s at %q: %+v", tc.code, tc.sourceText, checked.Gaps)
		})
	}
}

func TestIssue52MidOmittedLengthLoweringEvaluatesArgumentsOnceInOrder(t *testing.T) {
	const sourceText = `Option Explicit
Public Function Probe(ByVal row As String) As Long
Probe = Len(Mid$(row, Len(row)))
End Function
`
	checked, err := Check(input(sourceText))
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("Check = coverage %+v, err=%v", checked.ir, err)
	}
	program, _, _, err := prepareLongFunction(checked.ir, "Probe")
	if err != nil || len(program) != 1 {
		t.Fatalf("lower = %v, err=%v", program, err)
	}
	var calls []intrinsic.ID
	loads := 0
	var walk func([]vm.Instruction)
	walk = func(instructions []vm.Instruction) {
		for _, instruction := range instructions {
			if instruction.Op == vm.CallIntrinsic {
				calls = append(calls, instruction.Intrinsic)
			}
			if instruction.Op == vm.LoadString {
				loads++
			}
			walk(instruction.Value)
		}
	}
	walk(program)
	if len(calls) != 3 || calls[0] != intrinsic.Len || calls[1] != intrinsic.MidStringToEnd || calls[2] != intrinsic.Len || loads != 2 {
		t.Fatalf("lowered calls=%v String loads=%d; want one nested Len, one Mid$(text,start), one outer Len and two source loads", calls, loads)
	}
}
