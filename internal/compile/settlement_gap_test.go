package compile

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const settlementGapSource = `Option Explicit
Public Function SettlementGap(ByVal installment As Double, ByVal paid As Double) As Double
    Dim due As Double
    due = installment + installment
    If due > paid Then
        SettlementGap = due - paid
    Else
        SettlementGap = paid - due
    End If
End Function
`

func TestSettlementGapSelection(t *testing.T) {
	ledger := strings.ReplaceAll(`Option Explicit
Public Function LedgerDelta(ByVal installment As Double, ByVal paid As Double) As Double
    Dim due As Double
    Let Due = installment * installment
    If PAID > Due Then
        Let LEDGERDELTA = DUE - paid
    Else
        ledgerDelta = Paid - DUE
    End If
End Function
`, "\n", "\r\n")
	sameOrder := strings.Replace(settlementGapSource, "paid - due", "due - paid", 1)
	minusZero := math.Copysign(0, -1)
	for _, tc := range []struct {
		name, text, entry string
		a, b              float64
		bits              uint64
	}{
		{"short", settlementGapSource, "SettlementGap", 60, 112, 0x4020000000000000},
		{"over", settlementGapSource, "SettlementGap", 60, 125, 0x4014000000000000},
		{"equal", settlementGapSource, "SettlementGap", 60, 120, 0},
		{"credit", settlementGapSource, "SettlementGap", -6, -15, 0x4008000000000000},
		{"ledger-then", ledger, "LedgerDelta", 3, 12, 0xc008000000000000},
		{"ledger-else", ledger, "LedgerDelta", 3, 4, 0xc014000000000000},
		{"same-order", sameOrder, "SettlementGap", 60, 125, 0xc014000000000000},
		{"adjacent-below", settlementGapSource, "SettlementGap", 0.5, math.Nextafter(1, 0), 0x3ca0000000000000},
		{"adjacent-above", settlementGapSource, "SettlementGap", 0.5, math.Nextafter(1, 2), 0x3cb0000000000000},
		{"plus-minus-zero", settlementGapSource, "SettlementGap", 0, minusZero, 0x8000000000000000},
		{"minus-plus-zero", settlementGapSource, "SettlementGap", minusZero, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), doubleInput(tc.text), tc.entry, doubleArguments(tc.a, tc.b), 18, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != tc.bits || got.Instructions != 18 {
				t.Fatalf("result=%+v bits=%016x error=%v", got, math.Float64bits(got.Value.Double), err)
			}
		})
	}
}

func TestSettlementGapBudget(t *testing.T) {
	common := [][2]int{
		{139, 150}, {151, 152}, {153, 164}, {151, 152}, {151, 152},
		{169, 277}, {172, 175}, {176, 177}, {178, 182}, {176, 177}, {176, 177},
	}
	for _, tc := range []struct {
		name string
		paid float64
		arm  [6][2]int
	}{
		{"then", 112, [6][2]int{{196, 222}, {212, 215}, {216, 217}, {218, 222}, {216, 217}, {216, 217}}},
		{"else", 125, [6][2]int{{240, 266}, {256, 260}, {261, 262}, {263, 266}, {261, 262}, {261, 262}}},
		{"equal-else", 120, [6][2]int{{240, 266}, {256, 260}, {261, 262}, {263, 266}, {261, 262}, {261, 262}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, args := doubleInput(settlementGapSource), doubleArguments(60, tc.paid)
			got, err := ExecuteFunction(t.Context(), input, "SettlementGap", args, 0, ExecutionCheckRuntime)
			requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
			for i, want := range append(common, tc.arm[:]...) {
				t.Run(fmt.Sprint(i+1), func(t *testing.T) {
					for _, code := range []ExecutionErrorCode{ExecutionBudget, ExecutionCancelled} {
						ctx := t.Context()
						if code == ExecutionCancelled {
							ctx = &accountCancelAtTick{Context: ctx, remaining: i + 2}
						}
						got, err := ExecuteFunction(ctx, input, "SettlementGap", args, uint64(i+1), ExecutionCheckRuntime)
						stop := requireMixedRouteFailure(t, got, err, code)
						if lo, hi := stop.Span.Bounds(); [2]int{lo, hi} != want {
							t.Fatalf("%s span=[%d,%d), want %v", code, lo, hi, want)
						}
					}
				})
			}
		})
	}
}

func TestSettlementGapOverflowAndInvalidInput(t *testing.T) {
	input := doubleInput(settlementGapSource)
	max := math.MaxFloat64
	for _, tc := range []struct {
		name string
		a, b float64
		span [2]int
	}{
		{"prefix", max, max, [2]int{151, 152}},
		{"then", max / 2, -max, [2]int{216, 217}},
		{"else", -max / 2, max, [2]int{261, 262}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), input, "SettlementGap", doubleArguments(tc.a, tc.b), 18, ExecutionCheckRuntime)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ExecutionOverflow || got != (ExecutionResult{}) {
				t.Fatalf("overflow result=%+v error=%v", got, err)
			}
			number, guest := failure.Number()
			if lo, hi := failure.Span.Bounds(); number != 6 || !guest || [2]int{lo, hi} != tc.span {
				t.Fatalf("overflow guest=%d/%t span=[%d,%d), want %v", number, guest, lo, hi, tc.span)
			}
		})
	}
	for _, args := range [][]ExecutionArgument{
		doubleArguments(math.NaN(), 112), doubleArguments(60, math.Inf(1)), doubleArguments(math.Inf(-1), 112),
		{{Kind: ExecutionArgumentLong, Long: 60}, {Kind: ExecutionArgumentDouble, Double: 112}},
		doubleArguments(60, 112)[:1], append(doubleArguments(60, 112), ExecutionArgument{Kind: ExecutionArgumentDouble}),
	} {
		ctx := &accountCancelAtTick{Context: t.Context(), remaining: 1}
		got, err := ExecuteFunction(ctx, input, "SettlementGap", args, 18, ExecutionCheckRuntime)
		requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
		if ctx.remaining != 1 {
			t.Fatal("invalid arguments reached execution")
		}
	}
}

func checkedSettlementGap(t *testing.T) Result {
	t.Helper()
	r, err := checkRuntime(doubleInput(settlementGapSource))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ir.procedures) != 1 ||
		len(r.conditions) != 1 || len(r.ValueAssignments) != 3 || len(r.ir.procedures[0].operations) != 2 {
		t.Fatalf("facts=%d conditions=%d gaps=%+v error=%v", len(r.ValueAssignments), len(r.conditions), r.Gaps, err)
	}
	return r
}

func TestSettlementGapPreparation(t *testing.T) {
	r := checkedSettlementGap(t)
	m, p := r.ir, &r.ir.procedures[0]
	store, branch := p.operations[0].assignment, p.operations[1].branch
	for i, assignment := range []*boundAssignment{store, branch.then[0].assignment, branch.otherwise[0].assignment} {
		retained := m.original.checks.ValueAssignments[i].expression
		live := r.ValueAssignments[i].expression
		if assignment.association != &r.ValueAssignments[i] || retained == live || retained.left == live.left || retained.right == live.right {
			t.Fatalf("invalid retained or live assignment %d", i)
		}
	}
	if m.original.doubleIfCondition != &r.conditions[0] ||
		m.original.checks.conditions[0].value.left == r.conditions[0].value.left {
		t.Fatal("invalid retained or live condition")
	}
	if ok, err := m.validateDoubleIf(p, true); ok || err == nil {
		t.Fatal("accepted as callee")
	}
	code, owner, direct, err := prepareFunctionWithTargets(m, "SettlementGap", nil, false)
	if err != nil || owner != p || len(code) != 2 || len(direct) != 4 {
		t.Fatalf("direct code=%v slots=%v error=%v", code, direct, err)
	}
	standalone, err := procedureLocations(m, p)
	if err != nil || !reflect.DeepEqual(standalone, direct) {
		t.Fatalf("standalone=%v direct=%v error=%v", standalone, direct, err)
	}
	procedures, entry, err := prepareCallableModule(m, "SettlementGap")
	if err != nil || !reflect.DeepEqual(procedures[entry].Code, code) {
		t.Fatalf("callable code=%v error=%v", procedures, err)
	}
	slots := procedures[entry].Slots
	if len(slots) != 4 {
		t.Fatalf("callable slots=%v", slots)
	}
	seen := make(map[vm.Location]bool)
	for _, id := range []boundID{p.parameters[0], p.parameters[1], p.result, store.target.id} {
		loc, present := direct[id]
		if !present || loc >= 4 || seen[loc] || slots[loc].Kind != vm.ValueKindDouble {
			t.Fatalf("invalid location for %v: %d, slots=%v", id, loc, slots)
		}
		seen[loc] = true
	}
	local := store.target.id
	slot := direct[local]
	direct[local] = direct[p.result]
	if err := m.checkDoubleIfLocations(p, direct); err == nil {
		t.Fatal("aliased local slot accepted")
	}
	direct[local] = slot
	direct[boundID{p.span, boundLocalRole}] = 4
	if err := m.checkDoubleIfLocations(p, direct); err == nil {
		t.Fatal("extra local slot accepted")
	}
}

func TestSettlementGapAssemblyEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Result)
	}{
		{"foreign-source", func(r *Result) {
			foreign, _ := source.NewSnapshot(settlementGapSource)
			r.sourceModule, _ = parseSourceInContext(foreign, nil, true)
		}},
		{"both-markers-missing", func(r *Result) {
			r.doubleIfSite = source.Span{}
			r.doubleEntrySnapshot = source.Snapshot{}
		}},
		{"arm-uses-reordered", func(r *Result) {
			fact := r.ValueAssignments[2].expression
			fact.left, fact.right = fact.right, fact.left
		}},
		{"missing-assignment", func(r *Result) { r.ValueAssignments = r.ValueAssignments[:2] }},
		{"duplicate-assignment", func(r *Result) { r.ValueAssignments = append(r.ValueAssignments, r.ValueAssignments[2]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedSettlementGap(t)
			raw, _ := parseSourceInContext(r.sourceModule.Source, nil, true)
			symbols := boundSymbols(raw)
			tc.edit(&r)
			for _, m := range []*boundModule{
				buildBoundModule(raw, &r, symbols),
				assembleBoundModule(raw, &r, symbols, nil),
			} {
				if m.coverage.complete() || len(m.procedures) != 0 {
					t.Fatal("assembled invalid source or checked evidence")
				}
			}
		})
	}
}

func TestSettlementGapPreparationEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*boundModule, *boundProcedure, *boundAssignment)
	}{
		{"retained-only", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			e := m.original.checks.ValueAssignments[2].expression
			e.left, e.right = e.right, e.left
		}},
		{"live-copy", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.association = new(*a.association)
		}},
		{"unselected-bound-only", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.rightConversion.to = "Long"
		}},
		{"checked-and-bound", func(m *boundModule, _ *boundProcedure, a *boundAssignment) {
			e := m.original.checks.ValueAssignments[2].expression
			e.left, e.right = e.right, e.left
			e = a.association.expression
			e.left, e.right = e.right, e.left
			b := a.value.binary
			b.left, b.right = b.right, b.left
		}},
		{"both-markers-missing", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			m.doubleIfSnapshot = source.Snapshot{}
			m.doubleIfSite = source.Span{}
			m.original.checks.doubleEntrySnapshot = source.Snapshot{}
			m.original.checks.doubleIfSite = source.Span{}
			m.original.doubleIfAssignments = nil
			m.original.doubleIfCondition = nil
		}},
		{"reordered-operations", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.operations[0], p.operations[1] = p.operations[1], p.operations[0]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedSettlementGap(t)
			m, p := r.ir, &r.ir.procedures[0]
			tc.edit(m, p, p.operations[1].branch.otherwise[0].assignment)
			requireDoublePreparationRejection(t, m, "SettlementGap")
			slots, err := procedureLocations(m, p)
			failure, ok := errors.AsType[*ExecutionError](err)
			if slots != nil || !ok || failure.Code != ExecutionUnsupported {
				t.Fatalf("standalone slots=%v error=%v", slots, err)
			}
		})
	}
}
