package compile

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/vm"
)

const grossDoubleSource = `Option Explicit
Public Function Gross(ByVal amount As Double, ByVal rate As Double) As Double
    Gross = amount + (amount * rate)
End Function
`

const chargeDoubleSource = `Option Explicit
Public Function Charge(ByVal x As Double, ByVal y As Double) As Double
    Charge = (y + x) * y
End Function
`

func doubleInput(text string) Input {
	return Input{Text: text, ProjectName: "TestProject", ModuleName: "TestModule", AttributesKnownEmpty: true}
}

func doubleArguments(x, y float64) []ExecutionArgument {
	return []ExecutionArgument{{Kind: ExecutionArgumentDouble, Double: x}, {Kind: ExecutionArgumentDouble, Double: y}}
}

func TestDoubleEntryExactResults(t *testing.T) {
	for _, tc := range []struct {
		name, source, entry string
		x, y                float64
		bits                uint64
	}{
		{"G1", grossDoubleSource, "Gross", 80, 0.125, 0x4056800000000000},
		{"G2", grossDoubleSource, "Gross", 12.5, 0.25, 0x402f400000000000},
		{"G3", grossDoubleSource, "Gross", -8, 0.125, 0xc022000000000000},
		{"C1", chargeDoubleSource, "Charge", 2, 0.5, 0x3ff4000000000000},
		{"renamed-composed", strings.NewReplacer("amount + (amount * rate)", "((factor + principal) * ((principal + factor) * factor))",
			"Gross", "Compute", "amount", "principal", "rate", "factor").Replace(grossDoubleSource),
			"Compute", 3, 1, 0x4030000000000000},
		{"bare-formal", strings.Replace(grossDoubleSource, "amount + (amount * rate)", "RaTe", 1), "Gross", 1, math.Copysign(0, -1), 0x8000000000000000},
		{"round-before-add", grossDoubleSource, "Gross", 1 + 0x1p-52, -1 + 0x1p-52, 0x3cb0000000000000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), doubleInput(tc.source), tc.entry, doubleArguments(tc.x, tc.y), 1000, ExecutionCheckRuntime)
			bits := math.Float64bits(got.Value.Double)
			if err != nil || got.Value.Type != "Double" || bits != tc.bits {
				t.Fatalf("got %s %.17g (%016x), err %v; want Double bits %016x", got.Value.Type, got.Value.Double, bits, err, tc.bits)
			}
			t.Logf("type=%s bits=%016x", got.Value.Type, bits)
		})
	}
}

func TestDoubleEntryKeepsStaticAndRuntimeBoundaries(t *testing.T) {
	static, err := Check(doubleInput(grossDoubleSource))
	if err != nil || len(static.Gaps) == 0 || static.Gaps[0].Code != "compile.unsupported" {
		t.Fatalf("basic check: gaps=%v err=%v", static.Gaps, err)
	}
	for _, tc := range []struct{ name, source string }{
		{"byref", strings.Replace(grossDoubleSource, "ByVal amount", "ByRef amount", 1)},
		{"undeclared", strings.Replace(grossDoubleSource, "(amount * rate)", "(missing * rate)", 1)},
		{"mixed-integer-double", strings.Replace(grossDoubleSource, "(amount * rate)", "(amount * 2)", 1)},
		{"mixed-long-double", strings.Replace(grossDoubleSource, "    Gross = amount + (amount * rate)", "    Dim count As Long\n    Gross = amount + count", 1)},
		{"double-literal", strings.Replace(grossDoubleSource, "(amount * rate)", "(amount * 0.125)", 1)},
		{"subtract", strings.Replace(grossDoubleSource, "amount +", "amount -", 1)},
		{"no-directive", strings.TrimPrefix(grossDoubleSource, "Option Explicit\n")},
		{"implicit-public", strings.Replace(grossDoubleSource, "Public Function", "Function", 1)},
		{"private", strings.Replace(grossDoubleSource, "Public Function", "Private Function", 1)},
		{"additional-procedure", grossDoubleSource + "Private Function Helper() As Long\nEnd Function\n"},
		{"optional", strings.Replace(grossDoubleSource, "ByVal rate As Double", "Optional ByVal rate As Double = 1", 1)},
		{"array", strings.Replace(grossDoubleSource, "rate As Double", "rate() As Double", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), doubleInput(tc.source), "Gross", doubleArguments(80, 0.125), 1000, ExecutionCheckRuntime)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ExecutionUnsupported || !failure.Span.HasLocation() || got.Value.Type != "" {
				t.Fatalf("unsupported source required: %+v, %v", got, err)
			}
		})
	}
}

func TestDoubleEntryInputAndExecutionErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []ExecutionArgument
		mode ExecutionCheckMode
	}{
		{"unknown", []ExecutionArgument{{Kind: 255}, {Kind: 255}}, ExecutionCheckRuntime},
		{"mixed", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 80}, {Kind: ExecutionArgumentDouble, Double: 0.125}}, ExecutionCheckRuntime},
		{"nan", doubleArguments(1, math.NaN()), ExecutionCheckRuntime},
		{"positive-infinity", doubleArguments(math.Inf(1), 1), ExecutionCheckRuntime},
		{"negative-infinity", doubleArguments(1, math.Inf(-1)), ExecutionCheckRuntime},
		{"basic", doubleArguments(1, 1), ExecutionCheckBasic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// This source cannot reach execution. Its errors must not take
			// precedence over an invalid argument list.
			_, err := ExecuteFunction(t.Context(), doubleInput("not valid source"), "Gross", tc.args, 1000, tc.mode)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ExecutionInvalidInput || failure.Span.HasLocation() {
				t.Fatalf("input failure required: %v", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		args   []ExecutionArgument
		budget uint64
		code   vm.ErrorCode
	}{
		{"overflow", t.Context(), doubleArguments(math.MaxFloat64, 2), 1000, ExecutionOverflow},
		{"budget", t.Context(), doubleArguments(80, 0.125), 1, ExecutionBudget},
		{"cancel", ctx, doubleArguments(80, 0.125), 1000, ExecutionCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ExecuteFunction(tc.ctx, doubleInput(grossDoubleSource), "Gross", tc.args, tc.budget, ExecutionCheckRuntime)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != tc.code || result.Value.Type != "" {
				t.Fatalf("failure %s required: %+v, %v", tc.code, result, err)
			}
			if tc.code == ExecutionOverflow {
				start, end := failure.Span.Bounds()
				number, hasNumber := failure.Number()
				if !hasNumber || number != 6 || !failure.Span.HasLocation() || start != strings.Index(grossDoubleSource, "*") || end != start+1 {
					t.Fatalf("overflow number=%d, span=[%d,%d)", number, start, end)
				}
			}
		})
	}
	arguments := doubleArguments(80, 0.125)
	arguments[0].String, arguments[0].Long = "\xff", 999
	got, err := ExecuteFunction(t.Context(), doubleInput(grossDoubleSource), "Gross", arguments, 1000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Double" || got.Value.Double != 90 {
		t.Fatalf("unused fields affected execution: %+v, %v", got, err)
	}
}

func TestDoubleEntryRejectsChangedBoundFacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*boundModule, *boundProcedure, *boundAssignment)
	}{
		{"formal-id", func(_ *boundModule, p *boundProcedure, a *boundAssignment) {
			a.value.binary.left.declaration = p.parameters[1]
		}},
		{"formal-order", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.parameters[0], p.parameters[1] = p.parameters[1], p.parameters[0]
		}},
		{"operator", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.value.binary.operator.Text = "*" }},
		{"child-order", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			b := a.value.binary
			b.left, b.right = b.right, b.left
		}},
		{"child-type", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.value.binary.right.group.typ = "Long" }},
		{"result-slot", func(_ *boundModule, p *boundProcedure, a *boundAssignment) { a.target.id = p.parameters[0] }},
		{"result-declaration", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) { p.result = p.parameters[0] }},
		{"wrong-owner", func(m *boundModule, p *boundProcedure, _ *boundAssignment) {
			id := p.parameters[0]
			s := m.symbols[id]
			s.owner = boundID{}
			m.symbols[id] = s
		}},
		{"duplicate-assignment", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.operations = append(p.operations, p.operations[0])
		}},
		{"cycle", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			child := &a.value.binary.right
			child.group = child
		}},
		{"checked-cycle", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.association.expression.right = a.association.expression
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checked, err := checkRuntime(doubleInput(grossDoubleSource))
			if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
				t.Fatalf("checked source: %+v %v", checked.Gaps, err)
			}
			m := checked.ir
			p := &m.procedures[0]
			tc.mutate(m, p, p.operations[0].assignment)
			_, _, err = prepareCallableModule(m, "Gross")
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ExecutionUnsupported {
				t.Fatalf("damaged Bound must be unsupported: %v", err)
			}
		})
	}
}
