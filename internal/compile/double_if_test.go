package compile

import (
	"errors"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func cappedFeeFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/capped-fee.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func checkedCappedFee(t *testing.T) Result {
	t.Helper()
	r, err := checkRuntime(doubleInput(cappedFeeFixture(t)))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() {
		t.Fatalf("check: error=%v gaps=%+v violations=%+v ir=%+v", err, r.Gaps, r.Violations, r.ir)
	}
	return r
}

func TestCappedFeeDoubleIf(t *testing.T) {
	text := cappedFeeFixture(t)
	r := checkedCappedFee(t)
	m := r.ir
	if len(r.conditions) != 1 || len(r.ValueAssignments) != 2 || !reflect.DeepEqual(r.sourceModule, m.original.module) {
		t.Fatal("source or checked inventory does not match")
	}
	p, entry, err := prepareCallableModule(m, "CappedFee")
	if err != nil {
		t.Fatal(err)
	}
	program := p[entry]
	direct, _, _, err := prepareFunctionWithTargets(m, "CappedFee", nil, false)
	if err != nil || !reflect.DeepEqual(direct, program.Code) {
		t.Fatalf("direct prepare: %+v %v", direct, err)
	}
	if len(program.Code) != 1 || program.Code[0].Op != vm.If || len(program.Parameters) != 2 {
		t.Fatalf("unexpected instructions: %+v", program)
	}
	branch := program.Code[0]
	if len(branch.Condition) != 5 || len(branch.Then) != 1 || len(branch.Else) != 1 {
		t.Fatalf("unexpected branch: %+v", branch)
	}
	for i, want := range []vm.Op{vm.LoadDouble, vm.Convert, vm.LoadDouble, vm.Convert, vm.Compare} {
		if branch.Condition[i].Op != want {
			t.Fatalf("comparison instruction %d: %+v", i, branch.Condition[i])
		}
	}
	if branch.Condition[0].Location != program.Parameters[0] ||
		branch.Condition[2].Location != program.Parameters[1] ||
		branch.Condition[4].Type != "Double" || branch.Condition[4].Operator != ">" {
		t.Fatalf("comparison operands: %+v", branch.Condition)
	}
	for i, arm := range [][]vm.Instruction{branch.Then, branch.Else} {
		a := arm[0]
		if a.Op != vm.AssignDouble || a.Location != program.Result || len(a.Value) != 1 ||
			a.Value[0].Op != vm.LoadDouble || a.Value[0].Location != program.Parameters[1-i] {
			t.Fatalf("arm %d: %+v", i, arm)
		}
	}

	// Fixed design vectors derived from signed integer multiples of 2^-1074.
	vectors := []struct {
		id               string
		a, b, resultBits uint64
		then             bool
	}{
		{"C01", 0x4022000000000000, 0x3fc0000000000000, 0x3fc0000000000000, true},
		{"C02", 0x3fc0000000000000, 0x4022000000000000, 0x3fc0000000000000, false},
		{"C03", 0x4022000000000000, 0x4022000000000000, 0x4022000000000000, false},
		{"C04", 0x8000000000000000, 0x0000000000000000, 0x8000000000000000, false},
		{"C05", 0x0000000000000000, 0x8000000000000000, 0x0000000000000000, false},
		{"C06", 0x3ff0000000000001, 0x3ff0000000000000, 0x3ff0000000000000, true},
		{"C07", 0x3fefffffffffffff, 0x3ff0000000000000, 0x3fefffffffffffff, false},
		{"C08", 0xbff0000000000000, 0xbff0000000000001, 0xbff0000000000001, true},
		{"C09", 0xc000000000000000, 0xbff0000000000000, 0xc000000000000000, false},
		{"C10", 0x0000000000000001, 0x8000000000000000, 0x8000000000000000, true},
		{"C11", 0x8000000000000001, 0x0000000000000000, 0x8000000000000001, false},
		{"C12", 0x7fefffffffffffff, 0xffefffffffffffff, 0xffefffffffffffff, true},
		{"C13", 0xffefffffffffffff, 0x7fefffffffffffff, 0xffefffffffffffff, false},
		{"C14", 0x0010000000000000, 0x000fffffffffffff, 0x000fffffffffffff, true},
	}
	for _, tc := range vectors {
		t.Run(tc.id, func(t *testing.T) {
			a, b := math.Float64frombits(tc.a), math.Float64frombits(tc.b)
			got, err := ExecuteFunction(t.Context(), doubleInput(text), "CappedFee", doubleArguments(a, b), 8, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "Double" || got.Instructions != 8 || math.Float64bits(got.Value.Double) != tc.resultBits {
				t.Fatalf("API result=%+v bits=%016x error=%v", got, math.Float64bits(got.Value.Double), err)
			}
			left, right := vm.Value{Kind: vm.ValueKindDouble, Double: a}, vm.Value{Kind: vm.ValueKindDouble, Double: b}
			slots := vm.Storage{program.Parameters[0]: left, program.Parameters[1]: right, program.Result: {Kind: vm.ValueKindBoolean}}
			probe := []vm.Instruction{{Op: vm.AssignBoolean, Location: program.Result, Value: branch.Condition}}
			condition, err := vm.Execute(t.Context(), probe, slots, 6)
			if err != nil || condition.Slots[program.Result].Kind != vm.ValueKindBoolean ||
				condition.Slots[program.Result].Boolean != tc.then || condition.Used != 6 {
				t.Fatalf("comparison=%+v error=%v", condition, err)
			}
			result, err := vm.ExecuteFunctionValues(t.Context(), p, entry, []vm.Value{left, right}, 8, 128)
			if err != nil || result.Value.Kind != vm.ValueKindDouble ||
				math.Float64bits(result.Value.Double) != tc.resultBits || result.Used != 8 {
				t.Fatalf("bytecode result=%+v error=%v", result, err)
			}
			_, err = vm.ExecuteFunctionValues(t.Context(), p, entry, []vm.Value{left, right}, 6, 128)
			failure, ok := errors.AsType[*vm.ExecutionError](err)
			want := branch.Else[0].Span
			if tc.then {
				want = branch.Then[0].Span
			}
			if !ok || failure.Code != vm.ErrorBudget || failure.Span != want {
				t.Fatalf("selection: error=%v expected site=%v", err, want)
			}
			t.Logf("Boolean=%t selected assignment=%v Double bits=%016x ticks=%d",
				condition.Slots[program.Result].Boolean, failure.Span, math.Float64bits(got.Value.Double), got.Instructions)
		})
	}
}

func TestCappedFeeSameNameArms(t *testing.T) {
	text := strings.Replace(cappedFeeFixture(t), "CappedFee = amount", "CappedFee = RaTe", 1)
	input := doubleInput(text)
	r, err := checkRuntime(input)
	if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ir.procedures) != 1 ||
		len(r.conditions) != 1 || len(r.ValueAssignments) != 2 {
		t.Fatalf("check: error=%v gaps=%+v", err, r.Gaps)
	}
	proof := inspectDoubleIfSource(r.sourceModule.Source)
	if proof.obligation != doubleIfRequired || proof.procedure == nil || proof.branch == nil {
		t.Fatalf("original source obligation=%v", proof.obligation)
	}
	formals := proof.procedure.Parameters
	m, owner := r.ir, &r.ir.procedures[0]
	if len(owner.parameters) != 2 {
		t.Fatalf("parameters=%v", owner.parameters)
	}
	scope := doubleIfScope(proof.procedure)
	if !scope.matchesDoubleIfCondition(proof.branch, r.conditions[0]) {
		t.Fatal("comparison does not match the original distinct parameters")
	}
	then, otherwise := proof.branch.Body[0].Value, proof.branch.Alternative[0].Value
	if then.Span == otherwise.Span || then.Text != "rate" || otherwise.Text != "RaTe" {
		t.Fatalf("expected distinct uses of rate, got %v and %v", then, otherwise)
	}
	for i, use := range [2]syntax.Atom{then, otherwise} {
		fact := r.ValueAssignments[i]
		read := declaredRead{use: use, declaration: subtotalDeclaration(formals[1], boundParameterRole), typ: "Double"}
		if fact.Value != use || !read.matchesCheckedName(fact.expression, boundID{}) {
			t.Fatalf("arm %d did not retain the use of rate", i)
		}
	}

	procedures, entry, err := prepareCallableModule(m, "CappedFee")
	if err != nil {
		t.Fatal(err)
	}
	program := procedures[entry]
	direct, directOwner, locations, err := prepareFunctionWithTargets(m, "CappedFee", nil, false)
	if err != nil || directOwner != owner || !reflect.DeepEqual(program.Code, direct) {
		t.Fatalf("direct=%v error=%v", direct, err)
	}
	standalone, err := procedureLocations(m, owner)
	if err != nil || len(locations) != 3 || len(program.Slots) != 3 ||
		len(program.Parameters) != 2 || !reflect.DeepEqual(standalone, locations) {
		t.Fatalf("standalone=%v direct=%v slots=%v error=%v", standalone, locations, program.Slots, err)
	}
	seen := make(map[vm.Location]bool)
	for i, id := range []boundID{owner.parameters[0], owner.parameters[1], owner.result} {
		want := program.Result
		if i < 2 {
			want = program.Parameters[i]
		}
		loc, ok := locations[id]
		if !ok || loc != want || loc >= 3 || seen[loc] || program.Slots[loc].Kind != vm.ValueKindDouble {
			t.Fatalf("invalid location for %v: %d", id, loc)
		}
		seen[loc] = true
	}

	for _, tc := range []struct {
		name string
		a, b float64
		bits uint64
		arm  int
	}{
		{"then", 9, 0.125, 0x3fc0000000000000, 0},
		{"else", 0.5, 1, 0x3ff0000000000000, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := doubleArguments(tc.a, tc.b)
			got, err := ExecuteFunction(t.Context(), input, "CappedFee", args, 8, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "Double" || got.Instructions != 8 || math.Float64bits(got.Value.Double) != tc.bits {
				t.Fatalf("result=%+v bits=%016x error=%v", got, math.Float64bits(got.Value.Double), err)
			}
			got, err = ExecuteFunction(t.Context(), input, "CappedFee", args, 6, ExecutionCheckRuntime)
			stop := requireMixedRouteFailure(t, got, err, ExecutionBudget)
			stmt := [2]syntax.Item{proof.branch.Body[0], proof.branch.Alternative[0]}[tc.arm]
			lo, hi := stop.Span.Bounds()
			start, end := stmt.Span.Bounds()
			if lo != start || hi != end {
				t.Fatalf("selected arm [%d,%d), want [%d,%d)", lo, hi, start, end)
			}
		})
	}
}
