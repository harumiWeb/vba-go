package compile

import (
	"errors"
	"testing"

	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestCDblVariantLocalExecutionSlice(t *testing.T) {
	const sourceText = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = CDbl(value)\nProbe = VarType(value)\nEnd Function\n"
	got, err := ExecuteLongFunction(t.Context(), input(sourceText), "Probe", 0, 1000)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 5 {
		t.Fatalf("CDbl Empty then VarType = %+v, %v; want Long 5", got, err)
	}

	const nullSource = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = Null\nvalue = CDbl(value)\nProbe = VarType(value)\nEnd Function\n"
	_, err = ExecuteLongFunction(t.Context(), input(nullSource), "Probe", 0, 1000)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionInvalidUseOfNull || executionErr.Class() != vm.ErrorClassGuestRuntime || !executionErr.Span.HasLocation() {
		t.Fatalf("CDbl Null execution error = %v", err)
	}
	if number, known := executionErr.Number(); number != 94 || !known {
		t.Fatalf("CDbl Null Number() = (%d,%t), want (94,true)", number, known)
	}
	start, end := executionErr.Span.Bounds()
	if nullSource[start:end] != "CDbl(value)" {
		t.Fatalf("CDbl Null span = %q, want original call", nullSource[start:end])
	}
}

func TestCDblVariantResultMayTargetDifferentLocal(t *testing.T) {
	const sourceText = "Option Explicit\nPublic Function Probe(ByVal mode As Long) As Long\nDim inputValue As Variant\nDim outputValue As Variant\noutputValue = CDbl(inputValue)\nIf mode = 0 Then\nProbe = VarType(inputValue)\nElse\nProbe = VarType(outputValue)\nEnd If\nEnd Function\n"
	for _, tc := range []struct{ mode, want int32 }{{0, 0}, {1, 5}} {
		got, err := ExecuteLongFunction(t.Context(), input(sourceText), "Probe", tc.mode, 1000)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Fatalf("mode %d: CDbl separate Variant target = %+v, %v; want Long %d", tc.mode, got, err, tc.want)
		}
	}
}

func TestCDblBindingRemainsProfileAndShapeLimited(t *testing.T) {
	for _, sourceText := range []string{
		"Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = CDbl(value:=value)\nProbe = 0\nEnd Function\n",
		"Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nDim result As Long\nresult = CDbl(value)\nProbe = 0\nEnd Function\n",
		"Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = CDbl(1)\nProbe = 0\nEnd Function\n",
	} {
		checked, err := checkRuntime(input(sourceText))
		if err != nil {
			t.Fatal(err)
		}
		if checked.ir.coverage.complete() || len(checked.Gaps) == 0 {
			t.Fatalf("unsupported CDbl runtime shape became complete: %v", sourceText)
		}
	}
	outside, err := Check(input("Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nvalue = CDbl(value)\nProbe = 0\nEnd Function\n"))
	if err != nil {
		t.Fatal(err)
	}
	if outside.ir.coverage.complete() {
		t.Fatal("CDbl unexpectedly entered the non-runtime Check profile")
	}
}
