package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

// Normal typed lowering for an initially empty own result and a String formal.
// Cell observation is separate from the compiler API's error/span evidence.
func TestStringLocalResultConcatAndStoreBeforeMutation(t *testing.T) {
	snapshot, err := source.NewSnapshot("part = Main & row")
	if err != nil {
		t.Fatal(err)
	}
	statement, _ := snapshot.Span(0, 17)
	resultSite, _ := snapshot.Span(7, 11)
	peerSite, _ := snapshot.Span(14, 17)
	operator, _ := snapshot.Span(12, 13)
	rhs, _ := snapshot.Span(7, 17)
	program := []Instruction{{Op: AssignString, Location: 2, Type: "String", Span: statement, ValueSpan: rhs, Value: []Instruction{
		{Op: LoadString, Location: 0, Type: "String", Span: resultSite}, {Op: LoadString, Location: 1, Type: "String", Span: peerSite}, {Op: ConcatString, Span: operator},
	}}}
	input := []uint16{'猫', 0xd83d, 0xde00}
	sentinel := []uint16{'o', 'l', 'd'}
	storage := func() Storage {
		return Storage{0: {Kind: ValueKindString}, 1: {Kind: ValueKindString, String: slices.Clone(input)}, 2: {Kind: ValueKindString, String: slices.Clone(sentinel)}}
	}
	for _, cancelled := range []bool{false, true} {
		for _, budget := range []uint64{4, 5, 6, 7, 8, 9} {
			ctx, cancel := context.WithCancel(t.Context())
			var current context.Context = ctx
			limit := budget
			if cancelled {
				current = &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: int(budget) + 1}
				limit = 100
			}
			slots := storage()
			runner := interpreter{ctx: current, budget: limit, slots: slots, cells: makeCells(slots)}
			_, err := runner.execute(program)
			cancel()
			ee, ok := errors.AsType[*ExecutionError](err)
			code, class := ErrorBudget, ErrorClassResourceLimit
			if cancelled {
				code, class = ErrorCancelled, ErrorClassCancellation
			}
			want := operator
			if budget >= 7 {
				want = statement
			}
			if !ok || ee.Code != code || ee.Class() != class || ee.Span != want || errors.Is(err, context.Canceled) != cancelled {
				t.Fatalf("failure budget=%d cancellation=%v: %v", budget, cancelled, err)
			}
			result, _ := runner.readSlot(0)
			peer, _ := runner.readSlot(1)
			dest, _ := runner.readSlot(2)
			if len(result.String) != 0 || !slices.Equal(peer.String, input) || !slices.Equal(dest.String, sentinel) {
				t.Fatalf("pre-store mutation: %+v %+v %+v", result, peer, dest)
			}
			t.Logf("budget=%d cancellation=%v used=%d span=%v result=%v peer=%v destination=%v", budget, cancelled, runner.used, ee.Span, result.String, peer.String, dest.String)
		}
	}
	slots := storage()
	runner := interpreter{ctx: t.Context(), budget: 10, slots: slots, cells: makeCells(slots)}
	if _, err := runner.execute(program); err != nil {
		t.Fatal(err)
	}
	peer, _ := runner.readSlot(1)
	dest, _ := runner.readSlot(2)
	if runner.used != 10 || !slices.Equal(dest.String, input) || &dest.String[0] == &peer.String[0] {
		t.Fatalf("independent successful copy: %+v %+v %d", peer, dest, runner.used)
	}
}
