package compile

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const serviceTotalSource = `Option Explicit
Public Function ServiceTotal(ByVal amount As Double, ByVal rate As Double) As Double
    Dim fixedFee As Double
    fixedFee = 10 + 2
    ServiceTotal = amount * rate + fixedFee
End Function
`

func TestServiceTotalIntegerStore(t *testing.T) {
	args := doubleArguments(80, .125)
	for _, tc := range []struct {
		rhs   string
		want  float64
		ticks uint64
	}{
		{"10 + 2", 22, 17},
		{"(2 + 3) * 4", 30, 21},
		{"2 + 3 * 4", 24, 21},
		{"(2 - 5)", 7, 17},
		{"0 - 32767 - 1", -32758, 21},
		{"32767 + 0", 32777, 17},
	} {
		t.Run(tc.rhs, func(t *testing.T) {
			text := strings.Replace(serviceTotalSource, "10 + 2", tc.rhs, 1)
			got, err := ExecuteFunction(t.Context(), doubleInput(text), "ServiceTotal", args, tc.ticks, ExecutionCheckRuntime)
			if err != nil || got.Instructions != tc.ticks || got.Value.Type != "Double" ||
				math.Float64bits(got.Value.Double) != math.Float64bits(tc.want) {
				t.Fatalf("got %+v, %v; expected Double %g at %d ticks", got, err, tc.want, tc.ticks)
			}
		})
	}
	renamed := strings.NewReplacer("ServiceTotal", "TotalFee", "    fixedFee = 10 + 2", "    Let FeE = (10 + 2)",
		"fixedFee", "fee", "\n", "\r\n").Replace(serviceTotalSource)
	multiple := strings.Replace(serviceTotalSource, "    fixedFee = 10 + 2",
		"    Dim saved As Double\n    fixedFee = 10 + 2\n    saved = fixedFee\n    fixedFee = 1 + 2", 1)
	multiple = strings.Replace(multiple, "+ fixedFee", "+ saved + fixedFee", 1)
	for _, tc := range []struct {
		text, entry string
		localCount  int
		want        float64
	}{{renamed, "totalfee", 1, 22}, {multiple, "ServiceTotal", 2, 25}} {
		got, err := ExecuteFunction(t.Context(), doubleInput(tc.text), tc.entry, args, 1000, ExecutionCheckRuntime)
		if err != nil || got.Value.Type != "Double" || got.Value.Double != tc.want {
			t.Fatalf("got %+v, %v; expected Double %g", got, err, tc.want)
		}
		checked, err := checkRuntime(doubleInput(tc.text))
		if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
			t.Fatalf("checked gaps=%+v; error=%v", checked.Gaps, err)
		}
		m := checked.ir
		locations, err := procedureLocations(m, &m.procedures[0])
		if err != nil || len(locations) != tc.localCount+3 {
			t.Fatalf("locations %+v, %v", locations, err)
		}
		program, _, _, err := prepareLongFunction(m, tc.entry)
		if err != nil {
			t.Fatal(err)
		}
		rhs := program[0].ValueSpan
		start, end := rhs.Bounds()
		want := "10 + 2"
		if tc.localCount == 1 {
			want = "(" + want + ")"
		}
		if !rhs.HasLocation() || tc.text[start:end] != want || program[0].Value[5].Span != rhs {
			t.Fatalf("store conversion does not cover RHS at [%d,%d)", start, end)
		}
	}
}

func TestServiceTotalIntegerStoreRejections(t *testing.T) {
	for _, rhs := range []string{"12", "(12)", "+12 + 1", "-1 + 2", "32768 + 1", "12& + 1", "12 / 2", "amounts + 1", "Round(1 + 2, 2)"} {
		t.Run(rhs, func(t *testing.T) {
			text := strings.Replace(serviceTotalSource, "10 + 2", rhs, 1)
			got, err := ExecuteFunction(t.Context(), doubleInput(text), "ServiceTotal", doubleArguments(80, .125), 1000, ExecutionCheckRuntime)
			requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
		})
	}
	for _, tc := range []struct{ name, old, replacement string }{
		{"long-local", "fixedFee As Double", "fixedFee As Long"},
		{"parameter-write", "fixedFee = 10 + 2", "amount = 10 + 2"},
		{"local-before-initialization", "10 + 2", "fixedFee + 2"},
		{"result-before-initialization", "amount * rate + fixedFee", "ServiceTotal + fixedFee"},
		{"double-local-readback", "10 + 2", "ServiceTotal + 2"},
		{"If-prefix", "ServiceTotal = amount * rate + fixedFee", "If fixedFee > rate Then\n        ServiceTotal = rate\n    Else\n        ServiceTotal = fixedFee\n    End If"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), doubleInput(strings.Replace(serviceTotalSource, tc.old, tc.replacement, 1)),
				"ServiceTotal", doubleArguments(80, .125), 1000, ExecutionCheckRuntime)
			requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
		})
	}
}

func TestServiceTotalIntegerStoreLimits(t *testing.T) {
	args := doubleArguments(80, .125)
	check := func(t *testing.T, ctx context.Context, budget uint64, code ExecutionErrorCode, at [2]int) {
		t.Helper()
		got, err := ExecuteFunction(ctx, doubleInput(serviceTotalSource), "ServiceTotal", args, budget, ExecutionCheckRuntime)
		failure := requireMixedRouteFailure(t, got, err, code)
		start, end := failure.Span.Bounds()
		if [2]int{start, end} != at {
			t.Fatalf("span [%d,%d); expected %v", start, end, at)
		}
	}
	check(t, t.Context(), 0, ExecutionInvalidInput, [2]int{})
	check(t, &accountCancelAtTick{Context: t.Context(), remaining: 1}, 17, ExecutionCancelled, [2]int{132, 149})
	spans := [][2]int{
		{143, 145}, {146, 147}, {148, 149}, {146, 147}, {146, 147},
		{143, 149}, {154, 193}, {169, 175}, {176, 177}, {178, 182},
		{176, 177}, {176, 177}, {183, 184}, {185, 193}, {183, 184}, {183, 184},
	}
	for i, span := range spans {
		budget := uint64(i + 1)
		t.Run(fmt.Sprintf("boundary-%d", budget), func(t *testing.T) {
			check(t, t.Context(), budget, ExecutionBudget, span)
			check(t, &accountCancelAtTick{Context: t.Context(), remaining: i + 2}, budget, ExecutionCancelled, span)
		})
	}
	for _, tc := range []struct {
		rhs            string
		operatorOffset int
		ticks          uint64
	}{
		{"32767 + 1", 6, 6},
		{"(32767 + 1) * (32767 + 1)", 7, 6},
		{"0 - 32767 - 2", 10, 11},
		{"32767 * 2", 6, 6},
	} {
		t.Run(tc.rhs, func(t *testing.T) {
			text := strings.Replace(serviceTotalSource, "10 + 2", tc.rhs, 1)
			got, err := ExecuteFunction(t.Context(), doubleInput(text), "ServiceTotal", args, tc.ticks, ExecutionCheckRuntime)
			failure, ok := err.(*ExecutionError)
			if !ok || failure.Code != ExecutionOverflow || got != (ExecutionResult{}) {
				t.Fatalf("got %+v, %v; expected overflow before store", got, err)
			}
			number, guest := failure.Number()
			start, end := failure.Span.Bounds()
			operator := strings.Index(text, tc.rhs) + tc.operatorOffset
			if !guest || number != 6 || start != operator || end != operator+1 || failure.Span.Source().Text() != text {
				t.Fatalf("guest %t number %d at [%d,%d); expected 6 at %d", guest, number, start, end, operator)
			}
		})
	}
}

func TestServiceTotalIntegerStoreEvidence(t *testing.T) {
	check := func(t *testing.T) (Result, *boundModule, *boundProcedure) {
		t.Helper()
		r, err := checkRuntime(doubleInput(serviceTotalSource))
		if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ValueAssignments) != 2 {
			t.Fatalf("checked gaps %+v, error %v", r.Gaps, err)
		}
		return r, r.ir, &r.ir.procedures[0]
	}
	r, m, owner := check(t)
	store := owner.operations[0].assignment
	if r.ValueAssignments[0].SourceType != "Integer" || store.association != &r.ValueAssignments[0] ||
		store.value.typ != "Integer" || store.target.typ != "Double" ||
		store.target.id.role != boundLocalRole || store.conversion != (letConversion{"Integer", "Double"}) {
		t.Fatalf("bad store evidence: %+v", store)
	}
	locations, err := procedureLocations(m, owner)
	if err != nil || len(locations) != 4 {
		t.Fatalf("locations=%v error=%v", locations, err)
	}
	seen := make(map[vm.Location]bool)
	for _, id := range []boundID{owner.parameters[0], owner.parameters[1], owner.result, store.target.id} {
		slot, ok := locations[id]
		if !ok || seen[slot] || m.symbols[id].typ.Text != "Double" {
			t.Fatalf("missing, aliased or mistyped location for %+v", id)
		}
		seen[slot] = true
	}
	code, direct, directLocations, err := prepareLongFunction(m, "ServiceTotal")
	if err != nil || direct != owner || !reflect.DeepEqual(directLocations, locations) || len(code) != 2 ||
		len(code[0].Value) != 6 || code[0].Value[4].Op != vm.Add || code[0].Value[4].Type != "Integer" ||
		!reflect.DeepEqual(code[0].Value[5],
			vm.Instruction{Op: vm.Convert, From: "Integer", To: "Double", Span: code[0].ValueSpan}) {
		t.Fatalf("bad direct lowering: %+v, %v", code, err)
	}
	procedures, id, err := prepareCallableModule(m, "ServiceTotal")
	if err != nil || len(procedures[id].Slots) != 4 || !reflect.DeepEqual(procedures[id].Code, code) {
		t.Fatalf("callable lowering differs: %v", err)
	}

	for _, tc := range []struct {
		name   string
		change func(*boundModule, *boundProcedure, *boundAssignment)
	}{
		{"equal-association-copy", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.association = new(*a.association) }},
		{"retained-source-type", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			m.original.checks.ValueAssignments[0].SourceType = "Double"
		}},
		{"retained-operator", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			m.original.checks.ValueAssignments[0].expression.operator.Text = "-"
		}},
		{"live-type-and-bound-type", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.association.expression.typ, a.value.typ = "Double", "Double"
		}},
		{"wrong-conversion", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.conversion = letConversion{"Double", "Integer"}
		}},
		{"wrong-symbol-owner", func(m *boundModule, p *boundProcedure, a *boundAssignment) {
			s := m.symbols[a.target.id]
			s.owner = p.result
			m.symbols[a.target.id] = s
		}},
		{"wrong-snapshot", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			snapshot, err := source.NewSnapshot(serviceTotalSource)
			if err != nil {
				t.Fatal(err)
			}
			m.original.checks.sourceModule.Source = snapshot
		}},
		{"wrong-order", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.operations[0], p.operations[1] = p.operations[1], p.operations[0]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, m, p := check(t)
			tc.change(m, p, p.operations[0].assignment)
			requireDoublePreparationRejection(t, m, "ServiceTotal")
			if _, err := procedureLocations(m, p); err == nil {
				t.Fatal("standalone locations accepted damaged Double store evidence")
			}
		})
	}
}
