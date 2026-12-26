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

// Normal typed programs mirror the independently checked compiler lowering.
// Directly inspect caller cells after failures; an API error alone is not evidence.
func TestTrimActualSidesNormalCallBeforeLongStore(t *testing.T) {
	for _, tc := range []struct {
		name       string
		id         intrinsic.ID
		scan, kept int
	}{
		{"Trim$", intrinsic.TrimString, 4, 1},
		{"RTrim$", intrinsic.RTrimString, 2, 3},
		{"LTrim$", intrinsic.LTrimString, 3, 2},
	} {
		text := "Main = WidthOf(" + tc.name + "(row))\nWidthOf = Len(token)"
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
		statement, callSite, inner, leaf := site("Main = WidthOf("+tc.name+"(row))"), site("WidthOf("+tc.name+"(row))"), site(tc.name+"(row)"), site("row")
		body, token, length := site("WidthOf = Len(token)"), site("token"), site("Len(token)")
		code := []Instruction{{Op: AssignLong, Location: 1, Type: "Long", Span: statement, ValueSpan: callSite, Value: []Instruction{{Op: CallFunction, CallTarget: 2, Span: callSite, ArgumentParameters: []uint32{0}, Arguments: [][]Instruction{{{Op: LoadString, Location: 0, Type: "String", Span: leaf}, {Op: CallIntrinsic, Intrinsic: tc.id, Span: inner}}}}}}}
		helper := Procedure{Parameters: []Location{0}, ByRef: []bool{false}, Result: 1, Slots: Storage{0: {Kind: ValueKindString}, 1: {Kind: ValueKindLong}}, Code: []Instruction{{Op: AssignLong, Location: 1, Type: "Long", Span: body, ValueSpan: length, Value: []Instruction{{Op: LoadString, Location: 0, Type: "String", Span: token}, {Op: CallIntrinsic, Intrinsic: intrinsic.Len, Span: length}}}}}
		input := []uint16{' ', ' ', 'A', ' '}
		bodyStart := 4 + tc.scan + 2*tc.kept
		total := bodyStart + 3
		for _, cancelled := range []bool{false, true} {
			for budget := 0; budget < total; budget++ {
				ctx, cancel := context.WithCancel(t.Context())
				var current context.Context = ctx
				limit := uint64(budget)
				if cancelled {
					current = &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: budget + 1}
					limit = 100000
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
				case budget == 1 || budget >= 4+tc.scan+tc.kept && budget < bodyStart:
					want = callSite
				case budget == 2:
					want = leaf
				case budget == bodyStart:
					want = body
				case budget == bodyStart+1:
					want = token
				case budget == bodyStart+2:
					want = length
				}
				wantCode, wantClass := ErrorBudget, ErrorClassResourceLimit
				if cancelled {
					wantCode, wantClass = ErrorCancelled, ErrorClassCancellation
				}
				if !ok || ee.Code != wantCode || ee.Class() != wantClass || ee.Span != want || errors.Is(err, context.Canceled) != cancelled {
					t.Fatalf("%s budget=%d cancel=%t: %v want %v", tc.name, budget, cancelled, err, want)
				}
				row, _ := runner.readSlot(0)
				dest, _ := runner.readSlot(1)
				if !slices.Equal(row.String, input) || dest.Kind != ValueKindLong || dest.Number != 99 {
					t.Fatal("caller or destination changed on failure")
				}
				t.Logf("id=%d budget=%d cancelled=%t used=%d site=%v caller=%v destination=%d", tc.id, budget, cancelled, runner.used, ee.Span, row.String, dest.Number)
			}
		}
		slots := Storage{0: {Kind: ValueKindString, String: slices.Clone(input)}, 1: {Kind: ValueKindLong, Number: 99}}
		runner := interpreter{ctx: t.Context(), budget: uint64(total), slots: slots, cells: makeCells(slots), procedures: map[uint32]Procedure{2: helper}, maxDepth: 128}
		if _, err := runner.execute(code); err != nil {
			t.Fatal(err)
		}
		row, _ := runner.readSlot(0)
		dest, _ := runner.readSlot(1)
		if runner.used != uint64(total) || dest.Number != int64(tc.kept) || !slices.Equal(row.String, input) {
			t.Fatal("normal completion")
		}
		t.Logf("COST id=%d entry=0 scan=%d resultCopy=%d frameCopy=%d fixed=7 total=%d", tc.id, tc.scan, tc.kept, tc.kept, total)
	}
}
