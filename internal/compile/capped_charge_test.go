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
)

const cappedChargeSource = `Option Explicit
Public Function CappedCharge(ByVal units As Double, ByVal cap As Double) As Double
    Dim charge As Double
    charge = units + units
    If charge > cap Then
        CappedCharge = cap
    Else
        CappedCharge = charge
    End If
End Function
`

func TestCappedChargeLimits(t *testing.T) {
	input := doubleInput(cappedChargeSource)
	common := [][2]int{
		{137, 142}, {143, 144}, {145, 150}, {143, 144}, {143, 144},
		{155, 252}, {158, 164}, {165, 166}, {167, 170}, {165, 166}, {165, 166},
	}
	check := func(t *testing.T, ctx context.Context, args []ExecutionArgument, budget uint64, code ExecutionErrorCode, at [2]int) {
		t.Helper()
		got, err := ExecuteFunction(ctx, input, "CappedCharge", args, budget, ExecutionCheckRuntime)
		failure := requireMixedRouteFailure(t, got, err, code)
		if lo, hi := failure.Span.Bounds(); [2]int{lo, hi} != at {
			t.Fatalf("budget=%d %s at [%d,%d), want %v", budget, code, lo, hi, at)
		}
	}
	for _, tc := range []struct {
		name        string
		units, want float64
		arm, read   [2]int
	}{
		{"then", 9, 12, [2]int{184, 202}, [2]int{199, 202}},
		{"else", 4, 8, [2]int{220, 241}, [2]int{235, 241}},
		{"equal-else", 6, 12, [2]int{220, 241}, [2]int{235, 241}},
		{"negative", -3, -6, [2]int{220, 241}, [2]int{235, 241}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := doubleArguments(tc.units, 12)
			check(t, t.Context(), args, 0, ExecutionInvalidInput, [2]int{})
			for i, at := range append(common, tc.arm, tc.read) {
				budget := uint64(i + 1)
				t.Run(fmt.Sprint(budget), func(t *testing.T) {
					check(t, t.Context(), args, budget, ExecutionBudget, at)
					check(t, &accountCancelAtTick{Context: t.Context(), remaining: i + 2}, args, budget, ExecutionCancelled, at)
				})
			}
			got, err := ExecuteFunction(t.Context(), input, "CappedCharge", args, 14, ExecutionCheckRuntime)
			if err != nil || got.Instructions != 14 || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != math.Float64bits(tc.want) {
				t.Fatalf("result=%+v error=%v", got, err)
			}
		})
	}
	overflow := doubleArguments(math.MaxFloat64, math.MaxFloat64)
	at := [2]int{143, 144}
	check(t, t.Context(), overflow, 5, ExecutionBudget, at)
	check(t, &accountCancelAtTick{Context: t.Context(), remaining: 6}, overflow, 5, ExecutionCancelled, at)
	got, err := ExecuteFunction(t.Context(), input, "CappedCharge", overflow, 14, ExecutionCheckRuntime)
	failure, ok := errors.AsType[*ExecutionError](err)
	if !ok || failure.Code != ExecutionOverflow || got != (ExecutionResult{}) {
		t.Fatalf("overflow result=%+v error=%v", got, err)
	}
	num, guest := failure.Number()
	if lo, hi := failure.Span.Bounds(); !guest || num != 6 || [2]int{lo, hi} != at {
		t.Fatalf("overflow guest %d=%t span=[%d,%d)", num, guest, lo, hi)
	}
	for _, args := range [][]ExecutionArgument{
		doubleArguments(math.NaN(), 12), doubleArguments(9, math.Inf(1)), doubleArguments(math.Inf(-1), 12),
		{{Kind: ExecutionArgumentLong, Long: 9}, {Kind: ExecutionArgumentDouble, Double: 12}},
		{{Kind: ExecutionArgumentDouble, Double: 9}},
	} {
		ctx := &accountCancelAtTick{Context: t.Context(), remaining: 1}
		got, err := ExecuteFunction(ctx, input, "CappedCharge", args, 14, ExecutionCheckRuntime)
		requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
		if ctx.remaining != 1 {
			t.Fatal("invalid arguments reached guest execution")
		}
	}
}

func TestCappedChargeSourceProfile(t *testing.T) {
	renamed := strings.NewReplacer(
		"    charge = units + units", "    Let AMOUNT = maximum * quantity",
		"If charge > cap", "If MaXiMuM > aMoUnT",
		"CappedCharge = cap", "Let MYLIMIT = AMOUNT", "CappedCharge = charge", "Let mylimit = maximum",
		"CappedCharge", "MyLimit", "units", "quantity", "cap", "maximum", "charge", "amount",
		"\n", "\r\n",
	).Replace(cappedChargeSource)
	got, err := ExecuteFunction(t.Context(), doubleInput(renamed), "MYLIMIT", doubleArguments(3, 12), 14, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Double" || got.Value.Double != 12 || got.Instructions != 14 {
		t.Fatalf("renamed reverse comparison: result=%+v error=%v", got, err)
	}
	got, err = ExecuteFunction(t.Context(), doubleInput(cappedChargeSource), "CappedCharge", doubleArguments(9, 12), 14, ExecutionCheckBasic)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
	for _, tc := range []struct{ name, old, replacement string }{
		{"no-store", "    charge = units + units\n", ""},
		{"extra-local", "    Dim charge As Double", "    Dim fee As Double\n    Dim charge As Double"},
		{"local-case-collision", "Dim charge As Double", "Dim UNITS As Double"},
		{"local-type", "Dim charge As Double", "Dim charge As Long"},
		{"local-array", "Dim charge As Double", "Dim charge(1) As Double"},
		{"parameter-type", "cap As Double", "cap As Long"},
		{"byref", "ByVal cap", "ByRef cap"},
		{"self-read", "units + units", "charge + units"},
		{"result-prefix", "units + units", "CappedCharge + units"},
		{"prefix-round", "units + units", "Round(units, 2)"},
		{"prefix-nested", "units + units", "units + cap + units"},
		{"condition-arithmetic", "charge > cap", "charge + units > cap"},
		{"condition-formals-only", "charge > cap", "units > cap"},
		{"condition-group", "charge > cap", "(charge) > cap"},
		{"same-arm", "CappedCharge = cap", "CappedCharge = CHARGE"},
		{"wrong-formal-arm", "CappedCharge = cap", "CappedCharge = units"},
		{"subtraction-arm", "CappedCharge = cap", "CappedCharge = cap - charge"},
		{"result-arm", "CappedCharge = charge", "CappedCharge = CappedCharge"},
		{"grouped-arm", "CappedCharge = charge", "CappedCharge = (charge)"},
		{"elseif", "    Else", "    ElseIf cap > charge Then"},
		{"after", "    End If", "    End If\n    CappedCharge = cap"},
		{"directive", "    charge = units + units", "#If True Then\n    charge = units + units\n#End If"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(cappedChargeSource, tc.old, tc.replacement, 1)
			got, err := ExecuteFunction(t.Context(), doubleInput(text), "CappedCharge", doubleArguments(9, 12), 1000, ExecutionCheckRuntime)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || (failure.Code != ExecutionUnsupported && failure.Code != ExecutionInvalidInput) {
				t.Fatalf("outside profile: result=%+v error=%v", got, err)
			}
			requireMixedRouteFailure(t, got, err, failure.Code)
		})
	}
}

func checkedCappedCharge(t *testing.T) Result {
	t.Helper()
	r, err := checkRuntime(doubleInput(cappedChargeSource))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ir.procedures) != 1 ||
		len(r.conditions) != 1 || len(r.ValueAssignments) != 3 || len(r.ir.procedures[0].operations) != 2 {
		t.Fatalf("facts=%d conditions=%d gaps=%+v error=%v", len(r.ValueAssignments), len(r.conditions), r.Gaps, err)
	}
	return r
}

func TestCappedChargePreparation(t *testing.T) {
	r := checkedCappedCharge(t)
	m, p := r.ir, &r.ir.procedures[0]
	prefix, branch := p.operations[0], p.operations[1].branch
	if prefix.assignment.association != &r.ValueAssignments[0] || branch.then[0].assignment.association != &r.ValueAssignments[1] ||
		branch.otherwise[0].assignment.association != &r.ValueAssignments[2] ||
		m.original.checks.ValueAssignments[0].expression.left == r.ValueAssignments[0].expression.left {
		t.Fatal("incorrect live associations or retained checked children")
	}
	if ok, err := m.validateDoubleIf(p, true); ok || err == nil {
		t.Fatal("local-and-If entry reused as a callee")
	}
	code, owner, locations, err := prepareFunctionWithTargets(m, "CappedCharge", nil, false)
	if err != nil || owner != p || len(locations) != 4 || len(code) != 2 {
		t.Fatalf("direct preparation: error=%v locations=%v", err, locations)
	}
	standalone, err := procedureLocations(m, p)
	if err != nil || !reflect.DeepEqual(standalone, locations) {
		t.Fatalf("standalone locations=%v, want %v: %v", standalone, locations, err)
	}
	procedures, entry, err := prepareCallableModule(m, "CappedCharge")
	if err != nil || !reflect.DeepEqual(procedures[entry].Code, code) {
		t.Fatalf("callable preparation: error=%v", err)
	}
	local := prefix.assignment.target.id
	locations[local] = locations[p.result]
	if err := m.checkDoubleIfLocations(p, locations); err == nil {
		t.Fatal("aliased local slot accepted")
	}
	locations[local] = 3
	locations[boundID{p.span, boundLocalRole}] = 4
	if err := m.checkDoubleIfLocations(p, locations); err == nil {
		t.Fatal("extra local slot accepted")
	}
}

func TestCappedChargeAssemblyMutations(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Result)
	}{
		{"foreign-projection", func(r *Result) {
			foreign, _ := source.NewSnapshot(cappedChargeSource)
			r.sourceModule, _ = parseSourceInContext(foreign, nil, true)
		}},
		{"foreign-use", func(r *Result) {
			foreign, _ := source.NewSnapshot(cappedChargeSource)
			projection, _ := parseSourceInContext(foreign, nil, true)
			r.sourceModule.Items[1].Body[1].Arithmetic.Left = projection.Items[1].Body[1].Arithmetic.Left
			r.ValueAssignments[0].expression.left.site = projection.Items[1].Body[1].Arithmetic.Left.Site
		}},
		{"unmarked", func(r *Result) { r.doubleIfSite = source.Span{} }},
		{"missing-source", func(r *Result) { r.sourceModule.Source = source.Snapshot{} }},
		{"missing-prefix", func(r *Result) { r.ValueAssignments = r.ValueAssignments[1:] }},
		{"surplus-assignment", func(r *Result) { r.ValueAssignments = append(r.ValueAssignments, r.ValueAssignments[0]) }},
		{"assignment-reorder", func(r *Result) {
			r.ValueAssignments[0], r.ValueAssignments[1] = r.ValueAssignments[1], r.ValueAssignments[0]
		}},
		{"condition-reorder", func(r *Result) {
			c := &r.conditions[0].value
			c.left, c.right = c.right, c.left
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedCappedCharge(t)
			raw, _ := parseSourceInContext(r.sourceModule.Source, nil, true)
			symbols := boundSymbols(raw)
			tc.edit(&r)
			for _, rebuilt := range []*boundModule{
				buildBoundModule(raw, &r, symbols),
				assembleBoundModule(raw, &r, symbols, nil),
			} {
				if rebuilt.coverage.complete() || len(rebuilt.procedures) != 0 {
					t.Fatal("altered source or checked facts yielded a procedure")
				}
			}
		})
	}
}

func TestCappedChargePreparationMutations(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*boundModule, *boundProcedure, *boundAssignment, *boundIf)
	}{
		{"role", func(_ *boundModule, _ *boundProcedure, a *boundAssignment, _ *boundIf) {
			a.target.id.role = boundResultRole
		}},
		{"owner", func(m *boundModule, p *boundProcedure, a *boundAssignment, _ *boundIf) {
			symbol := m.symbols[a.target.id]
			symbol.owner = p.result
			m.symbols[a.target.id] = symbol
		}},
		{"prefix-use-order", func(_ *boundModule, _ *boundProcedure, a *boundAssignment, _ *boundIf) {
			a.value.binary.left, a.value.binary.right = a.value.binary.right, a.value.binary.left
		}},
		{"condition-conversion", func(_ *boundModule, _ *boundProcedure, _ *boundAssignment, b *boundIf) {
			b.condition.binary.leftConversion.to = "Long"
		}},
		{"missing-operation", func(_ *boundModule, p *boundProcedure, _ *boundAssignment, _ *boundIf) {
			p.operations = p.operations[1:]
		}},
		{"duplicate-operation", func(_ *boundModule, p *boundProcedure, _ *boundAssignment, _ *boundIf) {
			p.operations = append(p.operations, p.operations[0])
		}},
		{"operation-order", func(_ *boundModule, p *boundProcedure, _ *boundAssignment, _ *boundIf) {
			p.operations[0], p.operations[1] = p.operations[1], p.operations[0]
		}},
		{"retained-only", func(m *boundModule, _ *boundProcedure, _ *boundAssignment, _ *boundIf) {
			m.original.checks.ValueAssignments[0].expression.right.declaration = syntax.Atom{}
		}},
		{"unselected-bound-only", func(_ *boundModule, _ *boundProcedure, _ *boundAssignment, b *boundIf) {
			b.otherwise[0].assignment.value.site = b.then[0].assignment.value.site
		}},
		{"checked-and-bound", func(m *boundModule, p *boundProcedure, a *boundAssignment, _ *boundIf) {
			a.value.binary.left.declaration = p.parameters[1]
			a.association.expression.left.declaration = m.symbols[p.parameters[1]].name
			m.original.checks.ValueAssignments[0].expression.left.declaration = m.symbols[p.parameters[1]].name
		}},
		{"live-copy", func(_ *boundModule, _ *boundProcedure, a *boundAssignment, _ *boundIf) {
			a.association = new(*a.association)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedCappedCharge(t)
			p := &r.ir.procedures[0]
			tc.edit(r.ir, p, p.operations[0].assignment, p.operations[1].branch)
			requireDoublePreparationRejection(t, r.ir, "CappedCharge")
			slots, err := procedureLocations(r.ir, p)
			failure, ok := errors.AsType[*ExecutionError](err)
			if slots != nil || !ok || failure.Code != ExecutionUnsupported {
				t.Fatalf("standalone locations=%v error=%v", slots, err)
			}
		})
	}
}

func TestCappedChargeStandaloneSourceObligation(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*boundModule)
	}{
		{"no-admission-markers", func(m *boundModule) {
			m.doubleIfSnapshot = source.Snapshot{}
			m.doubleIfSite = source.Span{}
			m.original.checks.doubleEntrySnapshot = source.Snapshot{}
			m.original.checks.doubleIfSite = source.Span{}
			m.original.doubleIfAssignments = nil
			m.original.doubleIfCondition = nil
		}},
		{"missing-source", func(m *boundModule) {
			m.source = source.Snapshot{}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedCappedCharge(t)
			tc.edit(r.ir)
			locations, err := procedureLocations(r.ir, &r.ir.procedures[0])
			failure, ok := errors.AsType[*ExecutionError](err)
			if locations != nil || !ok || failure.Code != ExecutionUnsupported {
				t.Fatalf("standalone locations=%v error=%v", locations, err)
			}
		})
	}
	t.Run("non-if-with-live-if-evidence", func(t *testing.T) {
		r, m, p := checkRepeatNet(t)
		m.original.doubleIfAssignments = r.ValueAssignments
		locations, err := procedureLocations(m, p)
		failure, ok := errors.AsType[*ExecutionError](err)
		if locations != nil || !ok || failure.Code != ExecutionUnsupported {
			t.Fatalf("standalone locations=%v error=%v", locations, err)
		}
	})
}
