package vm

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

// A well-formed normal typed program matching the compiler's D lowering.
// Observe caller cells separately from API errors, without editing any Bound facts.
func TestTrimActualNormalCallBeforeLongStore(t *testing.T) {
	text := "Main = WidthOf(Trim$(row))\nWidthOf = Len(token)"
	snap, err := source.NewSnapshot(text)
	if err != nil {
		t.Fatal(err)
	}
	site := func(s string) source.Span {
		lo := strings.Index(text, s)
		p, e := snap.Span(lo, lo+len(s))
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	statement, callSite, inner, leaf := site("Main = WidthOf(Trim$(row))"), site("WidthOf(Trim$(row))"), site("Trim$(row)"), site("row")
	body, token, length := site("WidthOf = Len(token)"), site("token"), site("Len(token)")
	code := []Instruction{{Op: AssignLong, Location: 1, Type: "Long", Span: statement, ValueSpan: callSite, Value: []Instruction{{Op: CallFunction, CallTarget: 2, Span: callSite, ArgumentParameters: []uint32{0}, Arguments: [][]Instruction{{{Op: LoadString, Location: 0, Type: "String", Span: leaf}, {Op: CallIntrinsic, Intrinsic: intrinsic.TrimString, Span: inner}}}}}}}
	helper := Procedure{Parameters: []Location{0}, ByRef: []bool{false}, Result: 1, Slots: Storage{0: {Kind: ValueKindString}, 1: {Kind: ValueKindLong}}, Code: []Instruction{{Op: AssignLong, Location: 1, Type: "Long", Span: body, ValueSpan: length, Value: []Instruction{{Op: LoadString, Location: 0, Type: "String", Span: token}, {Op: CallIntrinsic, Intrinsic: intrinsic.Len, Span: length}}}}}
	input := []uint16{'猫', 0xd83d, 0xde00}
	for _, cancelled := range []bool{false, true} {
		for _, budget := range []uint64{0, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14} {
			ctx, cancel := context.WithCancel(t.Context())
			var current context.Context = ctx
			limit := budget
			if cancelled {
				current = &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: int(budget) + 1}
				limit = 100
			}
			slots := Storage{0: {Kind: ValueKindString, String: slices.Clone(input)}, 1: {Kind: ValueKindLong, Number: 99}}
			runner := interpreter{ctx: current, budget: limit, slots: slots, cells: makeCells(slots), procedures: map[uint32]Procedure{2: helper}, maxDepth: 128}
			_, err := runner.execute(code)
			cancel()
			ee, ok := errors.AsType[*ExecutionError](err)
			want := inner
			switch {
			case budget == 0:
				want = statement
			case budget >= 9 && budget <= 11:
				want = callSite
			case budget == 12:
				want = body
			case budget == 13:
				want = token
			case budget == 14:
				want = length
			}
			code, class := ErrorBudget, ErrorClassResourceLimit
			if cancelled {
				code, class = ErrorCancelled, ErrorClassCancellation
			}
			if !ok || ee.Code != code || ee.Class() != class || ee.Span != want || errors.Is(err, context.Canceled) != cancelled {
				t.Fatalf("budget=%d cancellation=%v: %v want %v", budget, cancelled, err, want)
			}
			row, _ := runner.readSlot(0)
			dest, _ := runner.readSlot(1)
			if !slices.Equal(row.String, input) || dest.Kind != ValueKindLong || dest.Number != 99 {
				t.Fatalf("caller cells changed before Long store: %+v %+v", row, dest)
			}
			t.Logf("budget=%d cancelled=%v used=%d span=%v caller=%v destination=%d", budget, cancelled, runner.used, ee.Span, row.String, dest.Number)
		}
	}
	slots := Storage{0: {Kind: ValueKindString, String: slices.Clone(input)}, 1: {Kind: ValueKindLong, Number: 99}}
	runner := interpreter{ctx: t.Context(), budget: 15, slots: slots, cells: makeCells(slots), procedures: map[uint32]Procedure{2: helper}, maxDepth: 128}
	if _, err := runner.execute(code); err != nil {
		t.Fatal(err)
	}
	row, _ := runner.readSlot(0)
	dest, _ := runner.readSlot(1)
	if runner.used != 15 || dest.Kind != ValueKindLong || dest.Number != 3 || !slices.Equal(row.String, input) {
		t.Fatalf("normal completed Long store: %+v %+v %d", row, dest, runner.used)
	}
}
