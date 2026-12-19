package compile

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestCVarStringPreservesVariantSubtypeAndFeedsExistingConsumer(t *testing.T) {
	for _, text := range []string{"", "1.25E+", "日本😀"} {
		sourceText := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nProbe = VarType(CVar(" + `"` + text + `"` + "))\nEnd Function\n"
		got, err := ExecuteLongFunction(t.Context(), input(sourceText), "Probe", 0, 1000)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != 8 {
			t.Fatalf("VarType(CVar(%q)) = %+v, %v; want Long 8", text, got, err)
		}
	}

	const stringLocal = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As String\nvalue = \"1.25E+\"\nProbe = VarType(CVar(value))\nEnd Function\n"
	got, err := ExecuteLongFunction(t.Context(), input(stringLocal), "Probe", 0, 1000)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 8 {
		t.Fatalf("VarType(CVar(existing String)) = %+v, %v; want Long 8", got, err)
	}

	const consumer = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As String\nvalue = \"1.25\"\nIf IsNumeric(CVar(value)) Then\nProbe = 1\nElse\nProbe = 0\nEnd If\nEnd Function\n"
	got, err = ExecuteLongFunction(t.Context(), input(consumer), "Probe", 0, 1000)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 1 {
		t.Fatalf("IsNumeric(CVar(\"1.25\")) = %+v, %v; want Long 1", got, err)
	}
}

func TestCVarRequiresOnePositionalStringAndPreservesDiagnosticSpans(t *testing.T) {
	tests := []struct {
		name, expression, code, diagnosticText string
	}{
		{"missing", `CVar()`, "compile.intrinsic-arguments-unverified", `CVar()`},
		{"extra", `CVar("a", "b")`, "compile.intrinsic-arguments-unverified", `CVar("a", "b")`},
		{"named", `CVar(value:=1)`, "compile.intrinsic-named-arguments-unverified", `value`},
		{"non-string", `CVar(1)`, "compile.intrinsic-argument-type", `1`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sourceText := "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nProbe = VarType(" + tc.expression + ")\nEnd Function\n"
			checked, err := checkRuntime(input(sourceText))
			if err != nil {
				t.Fatal(err)
			}
			for _, gap := range checked.Gaps {
				if string(gap.Code) == tc.code {
					start, end := gap.Span.Bounds()
					if sourceText[start:end] != tc.diagnosticText {
						t.Fatalf("diagnostic span = %q, want %q", sourceText[start:end], tc.diagnosticText)
					}
					return
				}
			}
			t.Fatalf("missing diagnostic %s for %s; gaps=%+v", tc.code, tc.expression, checked.Gaps)
		})
	}

	shadow := "Option Explicit\nPublic Function CVar(ByVal n As Long) As Long\nCVar = n\nEnd Function\nPublic Function Probe(ByVal n As Long) As Long\nProbe = VarType(CVar(\"a\"))\nEnd Function\n"
	checked, err := checkRuntime(input(shadow))
	if err != nil {
		t.Fatal(err)
	}
	if checked.ir.coverage.complete() || len(checked.Gaps) == 0 {
		t.Fatalf("shadowed CVar name was treated as the intrinsic: %+v", checked)
	}
	if !strings.Contains(checked.Gaps[0].Message, "function_declaration") {
		t.Fatalf("same-named CVar was not rejected as unsupported syntax: %+v", checked.Gaps[0])
	}
}

func TestCVarIsLoweredOnceBeforeVariantConsumer(t *testing.T) {
	const sourceText = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nProbe = VarType(CVar(\"x\"))\nEnd Function\n"
	checked, err := checkRuntime(input(sourceText))
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("CVar check = coverage %+v, err=%v", checked.ir, err)
	}
	program, _, _, err := prepareLongFunction(checked.ir, "Probe")
	if err != nil {
		t.Fatal(err)
	}
	var calls []intrinsic.ID
	var walk func([]vm.Instruction)
	walk = func(instructions []vm.Instruction) {
		for _, instruction := range instructions {
			if instruction.Op == vm.CallIntrinsic {
				calls = append(calls, instruction.Intrinsic)
			}
			walk(instruction.Value)
		}
	}
	walk(program)
	if len(calls) != 2 || calls[0] != intrinsic.CVar || calls[1] != intrinsic.VarType {
		t.Fatalf("nested intrinsic evaluation order = %v, want one CVar then one VarType", calls)
	}
}
