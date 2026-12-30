package compile

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const repeatNetSource = `Option Explicit
Public Function RepeatNet(ByVal amount As Double, ByVal rate As Double) As Double
    Dim discount As Double
    discount = amount * rate
    RepeatNet = amount - discount
    RepeatNet = RepeatNet - discount
End Function
`

func TestRepeatNetDoubleResultFlow(t *testing.T) {
	// #89 rejected this local store before the completed Integer conversion.
	t.Run("integer-store", func(t *testing.T) {
		oldL := strings.Replace(repeatNetSource, "discount = amount * rate", "discount = 2 + 3", 1)
		got, err := ExecuteFunction(t.Context(), doubleInput(oldL), "RepeatNet", doubleArguments(9, .125), 19, ExecutionCheckRuntime)
		if err != nil || got.Instructions != 19 || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != 0xbff0000000000000 {
			t.Fatalf("result=%+v error=%v", got, err)
		}
	})
	for _, tc := range []struct{ name, old, replacement string }{
		{"uninitialized-local", "discount = amount * rate", "discount = amount * discount"},
		{"unused-local", "    discount = amount * rate", "    Dim fee As Double\n    fee = rate\n    discount = amount * rate"},
		{"early-result", "RepeatNet = amount - discount", "RepeatNet = RepeatNet - discount"},
		{"local-read-back", "RepeatNet = RepeatNet - discount", "discount = RepeatNet - discount\n    RepeatNet = discount"},
		{"bare-result", "RepeatNet = RepeatNet - discount", "RepeatNet = RepeatNet"},
		{"group-only", "RepeatNet = RepeatNet - discount", "RepeatNet = ((RepeatNet))"},
		{"round-before-result-read", "discount = amount * rate", "discount = Round(amount * rate, 2)"},
		{"body-directive", "discount = amount * rate", "#If True Then\n    discount = amount * rate\n#End If"},
		{"branch", "RepeatNet = RepeatNet - discount", "If amount > rate Then\n        RepeatNet = RepeatNet - discount\n    Else\n        RepeatNet = rate\n    End If"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(repeatNetSource, tc.old, tc.replacement, 1)
			got, err := ExecuteFunction(t.Context(), doubleInput(text), "RepeatNet", doubleArguments(9, .125), 1000, ExecutionCheckRuntime)
			requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
		})
	}
}

func TestRepeatNetDoubleResultLimits(t *testing.T) {
	input := doubleInput(repeatNetSource)
	// Ordered by the next operation at budgets 1 through 17.
	spans := [][2]int{
		{140, 146}, {147, 148}, {149, 153}, {147, 148}, {147, 148},
		{158, 187}, {170, 176}, {177, 178}, {179, 187}, {177, 178}, {177, 178},
		{192, 224}, {204, 213}, {214, 215}, {216, 224}, {214, 215}, {214, 215},
	}
	check := func(t *testing.T, ctx context.Context, args []ExecutionArgument, budget uint64, want ExecutionErrorCode, at [2]int) {
		t.Helper()
		got, err := ExecuteFunction(ctx, input, "RepeatNet", args, budget, ExecutionCheckRuntime)
		failure := requireMixedRouteFailure(t, got, err, want)
		start, end := failure.Span.Bounds()
		if [2]int{start, end} != at {
			t.Fatalf("budget=%d span=[%d,%d), want %v", budget, start, end, at)
		}
	}
	args := doubleArguments(9, .125)
	check(t, t.Context(), args, 0, ExecutionInvalidInput, [2]int{})
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	check(t, cancelled, args, 18, ExecutionCancelled, [2]int{129, 153})
	for i, span := range spans {
		budget := uint64(i + 1)
		t.Run(fmt.Sprintf("budget-%d", budget), func(t *testing.T) {
			check(t, t.Context(), args, budget, ExecutionBudget, span)
			check(t, &accountCancelAtTick{Context: t.Context(), remaining: i + 2}, args, budget, ExecutionCancelled, span)
		})
	}
	for _, tc := range []struct {
		budget uint64
		a, b   float64
	}{{5, math.MaxFloat64, 2}, {11, math.MaxFloat64, -1}, {17, math.Ldexp(1, 1023), -.75}} {
		t.Run(fmt.Sprintf("overflow-at-%d", tc.budget+1), func(t *testing.T) {
			at := spans[tc.budget-1]
			args := doubleArguments(tc.a, tc.b)
			check(t, t.Context(), args, tc.budget, ExecutionBudget, at)
			check(t, &accountCancelAtTick{Context: t.Context(), remaining: int(tc.budget) + 1}, args, tc.budget, ExecutionCancelled, at)
			got, err := ExecuteFunction(t.Context(), input, "RepeatNet", args, tc.budget+1, ExecutionCheckRuntime)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ExecutionOverflow || got != (ExecutionResult{}) {
				t.Fatalf("result=%+v error=%v", got, err)
			}
			number, guest := failure.Number()
			start, end := failure.Span.Bounds()
			if !guest || number != 6 || [2]int{start, end} != at {
				t.Fatalf("span=[%d,%d) guest=%t number=%d", start, end, guest, number)
			}
		})
	}
	for _, args := range [][]ExecutionArgument{
		doubleArguments(9, math.Inf(1)),
		{{Kind: ExecutionArgumentLong, Long: 9}, {Kind: ExecutionArgumentDouble, Double: .125}},
		{{Kind: ExecutionArgumentDouble, Double: 9}},
	} {
		got, err := ExecuteFunction(t.Context(), input, "RepeatNet", args, 18, ExecutionCheckRuntime)
		requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
	}
}

func checkRepeatNet(t *testing.T) (Result, *boundModule, *boundProcedure) {
	t.Helper()
	r, err := checkRuntime(doubleInput(repeatNetSource))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ValueAssignments) != 3 ||
		len(r.ir.symbols) != 5 || len(r.ir.procedures) != 1 || len(r.ir.procedures[0].operations) != 3 {
		t.Fatalf("facts=%d gaps=%+v Bound=%+v error=%v", len(r.ValueAssignments), r.Gaps, r.ir, err)
	}
	return r, r.ir, &r.ir.procedures[0]
}

func TestRepeatNetDoubleResultEvidence(t *testing.T) {
	r, m, p := checkRepeatNet(t)
	reads, err := m.validateDoubleResultReads(p, false)
	if err != nil || len(reads) != 1 || reads[2] != p.operations[2].assignment {
		t.Fatalf("result reads=%v error=%v", reads, err)
	}
	if _, err := m.validateDoubleResultReads(p, true); err == nil {
		t.Fatal("callee unexpectedly admitted")
	}
	locations, err := procedureLocations(m, p)
	if err != nil || len(locations) != 4 {
		t.Fatalf("locations=%v error=%v", locations, err)
	}
	for i, op := range p.operations {
		if op.assignment.association != &r.ValueAssignments[i] || op.span != r.sourceModule.Items[1].Body[i+1].Span {
			t.Fatalf("wrong association for op %d", i)
		}
	}
	code, owner, slots, err := prepareLongFunction(m, "RepeatNet")
	if err != nil || owner != p || !reflect.DeepEqual(slots, locations) || len(code) != 3 {
		t.Fatalf("direct preparation code=%+v slots=%v error=%v", code, slots, err)
	}
	local := locations[p.operations[0].assignment.target.id]
	result := locations[p.result]
	if local == result || code[0].Location != local || code[1].Location != result || code[2].Location != result ||
		len(code[2].Value) != 5 || code[2].Value[0].Op != vm.LoadDouble || code[2].Value[0].Location != result ||
		code[2].Value[2].Op != vm.LoadDouble || code[2].Value[2].Location != local || code[2].Value[4].Op != vm.Subtract {
		t.Fatalf("incorrect store or operand location: %+v", code)
	}
	procedures, id, err := prepareCallableModule(m, "RepeatNet")
	if err != nil || !reflect.DeepEqual(procedures[id].Code, code) {
		t.Fatalf("callable preparation did not match direct preparation: %v", err)
	}
}

func TestRepeatNetDoubleResultPreparation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*boundModule, *boundProcedure, *boundAssignment)
	}{
		{"wrong-owner", func(m *boundModule, p *boundProcedure, _ *boundAssignment) {
			id := p.operations[0].assignment.target.id
			symbol := m.symbols[id]
			symbol.owner = p.parameters[0]
			m.symbols[id] = symbol
		}},
		{"extra-symbol", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			m.symbols[boundID{}] = boundSymbol{}
		}},
		{"aliased-formals", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.parameters[1] = p.parameters[0]
		}},
		{"wrong-storage-role", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.operations[0].assignment.target.id.role = boundResultRole
		}},
		{"operand-order", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.left, a.value.binary.right = a.value.binary.right, a.value.binary.left
		}},
		{"wrong-use-location", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.left.site = a.value.binary.right.site
		}},
		{"identity-conversion", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.rightConversion.from = "Integer"
		}},
		{"wrong-operation-index", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.operations[1], p.operations[2] = p.operations[2], p.operations[1]
		}},
		{"missing-live", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			m.original.doubleResultAssignments = m.original.doubleResultAssignments[1:]
		}},
		{"live-copy", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.association = new(*a.association)
		}},
		{"retained-checked-only", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			m.original.checks.ValueAssignments[2].expression.right.typ = "Integer"
		}},
		{"live-and-bound", func(_ *boundModule, p *boundProcedure, a *boundAssignment) {
			earlier := p.operations[1].assignment
			a.association.expression.right.declaration = earlier.association.expression.left.declaration
			a.value.binary.right.declaration = p.parameters[0]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, m, p := checkRepeatNet(t)
			tc.mutate(m, p, p.operations[2].assignment)
			requireDoublePreparationRejection(t, m, "RepeatNet")
			if loc, err := procedureLocations(m, p); err == nil || loc != nil {
				t.Fatalf("standalone locations=%v error=%v", loc, err)
			}
		})
	}
}

func TestRepeatNetDistinctLocalEvidence(t *testing.T) {
	text := strings.NewReplacer(
		"    Dim discount As Double", "    Dim discount As Double\n    Dim previous As Double",
		"    RepeatNet = amount - discount", "    previous = discount\n    RepeatNet = amount - previous",
	).Replace(repeatNetSource)
	r, err := checkRuntime(doubleInput(text))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ir.procedures) != 1 ||
		len(r.ir.procedures[0].operations) != 4 {
		t.Fatalf("two-local Bound=%+v gaps=%+v error=%v", r.ir, r.Gaps, err)
	}
	owner := &r.ir.procedures[0]
	a := owner.operations[3].assignment
	other := owner.operations[1].assignment
	a.value.binary.right.declaration = other.target.id
	a.association.expression.right.declaration = other.association.Declaration
	r.ir.original.checks.ValueAssignments[3].expression.right.declaration = other.association.Declaration
	requireDoublePreparationRejection(t, r.ir, "RepeatNet")
	if loc, err := procedureLocations(r.ir, owner); err == nil || loc != nil {
		t.Fatalf("standalone locations=%v error=%v", loc, err)
	}
}

func TestRepeatNetDoubleResultPreassembly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Result)
	}{
		{"same-text-foreign-child", func(r *Result) {
			foreign, _ := source.NewSnapshot(repeatNetSource)
			module, _ := parseSourceInContext(foreign, nil, true)
			r.sourceModule.Items[1].Body[3].Arithmetic.Left = module.Items[1].Body[3].Arithmetic.Left
			r.ValueAssignments[2].expression.left.site = module.Items[1].Body[3].Arithmetic.Left.Site
		}},
		{"missing-assignment", func(r *Result) { r.ValueAssignments = r.ValueAssignments[1:] }},
		{"reordered-assignments", func(r *Result) {
			r.ValueAssignments[1], r.ValueAssignments[2] = r.ValueAssignments[2], r.ValueAssignments[1]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _, _ := checkRepeatNet(t)
			raw, _ := parseSourceInContext(r.sourceModule.Source, nil, true)
			symbols := boundSymbols(raw)
			tc.mutate(&r)
			for _, build := range []func(syntax.Module, *Result, map[boundID]boundSymbol) *boundModule{
				func(m syntax.Module, r *Result, s map[boundID]boundSymbol) *boundModule {
					return buildBoundModule(m, r, s)
				},
				func(m syntax.Module, r *Result, s map[boundID]boundSymbol) *boundModule {
					return assembleBoundModule(m, r, s, nil)
				},
			} {
				if b := build(raw, &r, symbols); b.coverage.complete() || len(b.procedures) != 0 {
					t.Fatal("damaged facts produced usable Bound")
				}
			}
		})
	}
}
