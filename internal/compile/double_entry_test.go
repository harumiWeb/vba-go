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

const taxedDoubleSource = `Option Explicit
Public Function Taxed(ByVal amount As Double, ByVal rate As Double) As Double
    Taxed = amount * (1 + rate)
End Function
`

const annualCostDoubleSource = `Option Explicit
Public Function AnnualCost(ByVal monthly As Double, ByVal setup As Double) As Double
    AnnualCost = monthly * 12 + setup
End Function
`

func annualCostRHS(rhs string) string {
	return strings.Replace(annualCostDoubleSource, "monthly * 12 + setup", rhs, 1)
}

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
		{"gross-subtract", strings.Replace(grossDoubleSource, "amount +", "amount -", 1), "Gross", 80, 0.125, 0x4051800000000000},
		{"subtract-left-associative", annualCostRHS("monthly - setup - 2"), "AnnualCost", 10, 3, 0x4014000000000000},
		{"subtract-right-group", annualCostRHS("monthly - (setup - 2)"), "AnnualCost", 10, 3, 0x4022000000000000},
		{"subtract-after-product", annualCostRHS("monthly - setup * 2"), "AnnualCost", 10, 3, 0x4010000000000000},
		{"subtract-integer-left", annualCostRHS("2 - setup"), "AnnualCost", 10, 3, 0xbff0000000000000},
		{"G2", grossDoubleSource, "Gross", 12.5, 0.25, 0x402f400000000000},
		{"G3", grossDoubleSource, "Gross", -8, 0.125, 0xc022000000000000},
		{"C1", chargeDoubleSource, "Charge", 2, 0.5, 0x3ff4000000000000},
		{"taxed", taxedDoubleSource, "Taxed", 80, 0.125, 0x4056800000000000},
		{"taxed-round-before-multiply", taxedDoubleSource, "Taxed", 3, 0x1p-53, 0x4008000000000000},
		{"annual-cost", annualCostDoubleSource, "AnnualCost", 12.5, 3, 0x4063200000000000},
		{"max-integer", annualCostRHS("monthly + 32767"), "AnnualCost", 1, 0, 0x40e0000000000000},
		{"integer-group", annualCostRHS("(2 + 3) * monthly"), "AnnualCost", 1.5, 0, 0x401e000000000000},
		{"mixed-integer-double", strings.Replace(grossDoubleSource, "(amount * rate)", "(amount * 2)", 1), "Gross", 2, 0.5, 0x4018000000000000},
		{"left-heavy", annualCostRHS("monthly" + strings.Repeat(" + 1", 12) + " + setup"), "AnnualCost", 1, 2, 0x402e000000000000},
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
		{"out-of-range-integer", strings.Replace(grossDoubleSource, "(amount * rate)", "(amount * 32768)", 1)},
		{"integer-result", strings.Replace(grossDoubleSource, "amount + (amount * rate)", "(2 + 3)", 1)},
		{"unary-minus", strings.Replace(grossDoubleSource, "(amount * rate)", "(amount * -2)", 1)},
		{"mixed-long-double", strings.Replace(grossDoubleSource, "    Gross = amount + (amount * rate)", "    Dim count As Long\n    Gross = amount + count", 1)},
		{"double-literal", strings.Replace(grossDoubleSource, "(amount * rate)", "(amount * 0.125)", 1)},
		{"division", strings.Replace(grossDoubleSource, "amount +", "amount /", 1)},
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
		{"zero-budget", t.Context(), doubleArguments(80, 0.125), 0, ExecutionInvalidInput},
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
			requireDoublePreparationRejection(t, m, "Gross")
		})
	}
}

func TestDoubleEntryMixedOverflowSites(t *testing.T) {
	for _, tc := range []struct {
		name, text, operator string
		x, y                 float64
	}{
		{"integer-add", annualCostRHS("monthly + (32767 + 1)"), "+ 1", 1, 0},
		{"integer-multiply", annualCostRHS("monthly + (32767 * 2)"), "* 2", 1, 0},
		{"double-multiply", annualCostDoubleSource, "* 12", math.MaxFloat64, 0},
		{"left-before-right", annualCostRHS("(32767 + 1) * (monthly * 12)"), "+ 1", math.MaxFloat64, 0},
		{"integer-subtract", annualCostRHS("monthly + (0 - 32767 - 2)"), "- 2", 10, 3},
		{"double-subtract", annualCostRHS("monthly - setup"), "- setup", 1e308, -1e308},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), doubleInput(tc.text), "AnnualCost", doubleArguments(tc.x, tc.y), 1000, ExecutionCheckRuntime)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ExecutionOverflow || got.Value.Type != "" {
				t.Fatalf("expected overflow with no result: %+v, %v", got, err)
			}
			number, hasNumber := failure.Number()
			lo, hi := failure.Span.Bounds()
			want := strings.Index(tc.text, tc.operator)
			if !hasNumber || number != 6 || lo != want || hi != want+1 {
				t.Fatalf("error number=%d bytes=[%d,%d), want 6 at [%d,%d)", number, lo, hi, want, want+1)
			}
			t.Logf("guest=%d bytes=[%d,%d)", number, lo, hi)
		})
	}
}

func TestDoubleEntryRejectsChangedMixedFacts(t *testing.T) {
	for _, tc := range []struct {
		name          string
		mutate        func(*checkedExpression, *boundBinary, boundID)
		checkAssembly bool
	}{
		{"literal-site", func(c *checkedExpression, b *boundBinary, _ boundID) {
			c.right.site.Span = c.left.site.Span
			b.right.site.Span = b.left.site.Span
		}, true},
		{"literal-token", func(c *checkedExpression, b *boundBinary, _ boundID) {
			c.right.site.Text, b.right.site.Text = "13", "13"
		}, true},
		{"checked-integer-type", func(c *checkedExpression, _ *boundBinary, _ boundID) {
			c.right.typ = "Double"
		}, true},
		{"conversion-missing", func(_ *checkedExpression, b *boundBinary, _ boundID) {
			b.rightConversion = letConversion{}
		}, false},
		{"conversion-swapped", func(_ *checkedExpression, b *boundBinary, _ boundID) {
			b.leftConversion, b.rightConversion = b.rightConversion, b.leftConversion
		}, false},
		{"claimed-double", func(c *checkedExpression, b *boundBinary, _ boundID) {
			c.right.typ, b.right.typ = "Double", "Double"
			b.rightConversion = letConversion{"Double", "Double"}
		}, true},
		{"literal-declaration", func(c *checkedExpression, b *boundBinary, formal boundID) {
			c.right.declaration, b.right.declaration = c.left.declaration, formal
		}, true},
		{"checked-cycle-before-assembly", func(c *checkedExpression, _ *boundBinary, _ boundID) {
			c.right = c
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checked, err := checkRuntime(doubleInput(annualCostDoubleSource))
			if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
				t.Fatalf("checked source: gaps=%v err=%v", checked.Gaps, err)
			}
			m := checked.ir
			p := &m.procedures[0]
			c := m.original.checks.ValueAssignments[0].expression.left
			b := p.operations[0].assignment.value.binary.left.binary
			tc.mutate(c, b, p.parameters[0])
			requireDoublePreparationRejection(t, m, "AnnualCost")
			if tc.checkAssembly {
				rebuilt := buildBoundModule(m.original.module, &m.original.checks, m.symbols)
				if rebuilt.coverage.complete() {
					t.Fatal("checked-to-Bound assembly accepted damaged facts")
				}
			}
		})
	}
}

func requireDoublePreparationRejection(t *testing.T, m *boundModule, entry string) {
	t.Helper()
	_, _, err := prepareCallableModule(m, entry)
	failure, ok := errors.AsType[*ExecutionError](err)
	if !ok || failure.Code != ExecutionUnsupported {
		t.Fatalf("callable preparation accepted damaged Bound: %v", err)
	}
	_, _, _, err = prepareFunctionWithTargets(m, entry, nil, false)
	failure, ok = errors.AsType[*ExecutionError](err)
	if !ok || failure.Code != ExecutionUnsupported {
		t.Fatalf("direct preparation accepted damaged Bound: %v", err)
	}
}

func TestDoubleEntryStaysOutsideStaticCatalog(t *testing.T) {
	const longProcedure = "Public Sub Ping(ByVal n As Long)\nEnd Sub\n"
	for _, tc := range []struct {
		name, provider, call string
		complete             bool
	}{
		{"gross-arity", grossDoubleSource, "Gross(1)", false},
		{"gross-pair", grossDoubleSource, "Gross(1,2)", false},
		{"long-with-gross", grossDoubleSource + longProcedure, "Ping(1)", false},
		{"long-alone", "Option Explicit\n" + longProcedure, "Ping(1)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			consumer := "Option Explicit\nSub Entry()\n    Call Provider." + tc.call + "\nEnd Sub"
			project, err := NewProjectWithReferenceNames("ReviewProject", []ModuleInput{
				{Name: "Provider", Text: tc.provider, AttributesKnownEmpty: true},
				{Name: "Consumer", Text: consumer, AttributesKnownEmpty: true},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			result, err := CheckProject(project)
			if err != nil {
				t.Fatal(err)
			}
			local, err := Check(doubleInput(tc.provider))
			if err != nil {
				t.Fatal(err)
			}
			for _, provider := range []Result{local, result.Modules[0].Result} {
				if provider.moduleNames.complete != tc.complete || len(provider.moduleNames.procedures["gross"]) != 0 {
					t.Fatalf("Double leaked into the catalog: %+v", provider.moduleNames)
				}
				for _, symbol := range provider.ir.symbols {
					if symbol.name.Text == "Gross" {
						t.Fatalf("Double leaked into static Bound: %+v", symbol)
					}
				}
			}
			got := result.Modules[1].Result
			if len(got.Violations) != 0 {
				t.Fatalf("unexpected call violations: %+v", got.Violations)
			}
			if tc.complete {
				if len(got.Gaps) != 0 || len(got.Calls) != 1 || !got.Calls[0].ArgumentsChecked || got.Calls[0].Declaration.Text != "Ping" {
					t.Fatalf("Long control did not resolve: calls=%+v gaps=%v", got.Calls, got.Gaps)
				}
			} else if len(got.Calls) != 0 || len(got.Gaps) != 1 || got.Gaps[0].Code != "compile.call-lookup-unverified" {
				t.Fatalf("incomplete provider resolved a call: calls=%+v gaps=%v", got.Calls, got.Gaps)
			}
		})
	}
}

func TestDoubleRepeatedStoresAndFormalCollisions(t *testing.T) {
	const repeated = "    Gross = amount + (amount * rate)\n"
	const count = 6
	text := strings.Replace(grossDoubleSource, repeated, strings.Repeat(repeated, count-1)+"    Gross = rate\n", 1)
	checked, err := checkRuntime(doubleInput(text))
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() || len(checked.ir.procedures) != 1 ||
		len(checked.ValueAssignments) != count || len(checked.ir.procedures[0].operations) != count {
		t.Fatalf("expected %d checked and Bound stores: facts=%d gaps=%v err=%v", count, len(checked.ValueAssignments), checked.Gaps, err)
	}
	got, err := ExecuteFunction(t.Context(), doubleInput(text), "Gross", doubleArguments(80, 0.125), 1000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Double" || got.Value.Double != 0.125 {
		t.Fatalf("last store: %+v, %v", got, err)
	}
	p := &checked.ir.procedures[0]
	p.operations[0], p.operations[1] = p.operations[1], p.operations[0]
	requireDoublePreparationRejection(t, checked.ir, "Gross")
	for _, tc := range []struct {
		name string
		code string
	}{
		{"AmOuNt", "compile.duplicate-parameter"},
		{"GrOsS", "compile.parameter-function-name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := strings.Replace(text, "ByVal rate", "ByVal "+tc.name, 1)
			checked, err := checkRuntime(doubleInput(source))
			if err != nil || len(checked.Violations) != 1 || string(checked.Violations[0].Code) != tc.code ||
				len(checked.ValueAssignments) != 0 {
				t.Fatalf("collision: violations=%v facts=%v err=%v", checked.Violations, checked.ValueAssignments, err)
			}
			got, err := ExecuteFunction(t.Context(), doubleInput(source), "Gross", doubleArguments(80, 0.125), 1000, ExecutionCheckRuntime)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ExecutionInvalidInput || got.Value.Type != "" {
				t.Fatalf("collision executed: %+v, %v", got, err)
			}
		})
	}
}
