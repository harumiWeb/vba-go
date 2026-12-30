package compile

import (
	"errors"
	"math"
	"os"
	"reflect"
	"testing"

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
