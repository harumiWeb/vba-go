package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

// A well-formed typed parameter-load/local-store sequence matching ordinary
// compiler lowering. This observes cells directly, without a debug API or hook.
func TestPublicStringCopyStoreIsAfterUTF16BudgetAndCancellation(t *testing.T) {
	snapshot, err := source.NewSnapshot("part = row")
	if err != nil {
		t.Fatal(err)
	}
	statement, _ := snapshot.Span(0, 10)
	rhs, _ := snapshot.Span(7, 10)
	program := []Instruction{{Op: AssignString, Location: 1, Type: "String", Span: statement, ValueSpan: rhs, Value: []Instruction{{Op: LoadString, Location: 0, Type: "String", Span: rhs}}}}
	input := []uint16{'猫', 0xd83d, 0xde00}
	sentinel := []uint16{'o', 'l', 'd'}
	for _, cancelled := range []bool{false, true} {
		for _, budget := range []uint64{2, 3, 4} {
			ctx, cancel := context.WithCancel(t.Context())
			var current context.Context = ctx
			limit := budget
			if cancelled {
				current = &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: int(budget) + 1}
				limit = 100
			}
			storage := Storage{0: {Kind: ValueKindString, String: slices.Clone(input)}, 1: {Kind: ValueKindString, String: slices.Clone(sentinel)}}
			runner := interpreter{ctx: current, budget: limit, slots: storage, cells: makeCells(storage)}
			_, err := runner.execute(program)
			cancel()
			ee, ok := errors.AsType[*ExecutionError](err)
			code, class := ErrorBudget, ErrorClassResourceLimit
			if cancelled {
				code, class = ErrorCancelled, ErrorClassCancellation
			}
			if !ok || ee.Code != code || ee.Class() != class || ee.Span != statement || errors.Is(err, context.Canceled) != cancelled {
				t.Fatalf("copy failure: %v", err)
			}
			before, _ := runner.readSlot(0)
			after, _ := runner.readSlot(1)
			if !slices.Equal(before.String, input) || !slices.Equal(after.String, sentinel) {
				t.Fatalf("failed copy changed input/local: %+v %+v", before, after)
			}
			t.Logf("budget=%d cancelled=%v used=%d source=%v destination=%v", budget, cancelled, runner.used, before.String, after.String)
		}
	}
	storage := Storage{0: {Kind: ValueKindString, String: slices.Clone(input)}, 1: {Kind: ValueKindString, String: slices.Clone(sentinel)}}
	runner := interpreter{ctx: t.Context(), budget: 5, slots: storage, cells: makeCells(storage)}
	if _, err := runner.execute(program); err != nil {
		t.Fatal(err)
	}
	before, _ := runner.readSlot(0)
	after, _ := runner.readSlot(1)
	if runner.used != 5 || !slices.Equal(before.String, input) || !slices.Equal(after.String, input) || &before.String[0] == &after.String[0] {
		t.Fatalf("independent successful copy: %+v %+v used=%d", before, after, runner.used)
	}
}
