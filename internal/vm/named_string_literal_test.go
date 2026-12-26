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

// A well-formed typed program corresponding to the compiler's normal literal
// lowering. Direct cell observations are separate from API error observations.
func TestNamedStringLiteralBeforeLongStore(t *testing.T) {
	text := "answer = G(quota:=n, token:=\"猫😀\")\nG = quota - Len(token)"
	snap, err := source.NewSnapshot(text)
	if err != nil {
		t.Fatal(err)
	}
	site := func(token string, last bool) source.Span {
		lo := strings.Index(text, token)
		if last {
			lo = strings.LastIndex(text, token)
		}
		s, e := snap.Span(lo, lo+len(token))
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	statement, call := site(`answer = G(quota:=n, token:="猫😀")`, false), site(`G(quota:=n, token:="猫😀")`, false)
	literal, name := site(`"猫😀"`, false), site("n,", false)
	lo, _ := name.Bounds()
	name, _ = snap.Span(lo, lo+1)
	body, quota, token, length, operator := site("G = quota - Len(token)", false), site("quota", true), site("token", true), site("Len(token)", false), site("-", false)
	constant := []uint16{'猫', 0xd83d, 0xde00}
	code := []Instruction{{Op: AssignLong, Location: 1, Type: "Long", Span: statement, ValueSpan: call, Value: []Instruction{{Op: CallFunction, CallTarget: 2, Span: call, ArgumentParameters: []uint32{1, 0}, Arguments: [][]Instruction{
		{{Op: LoadLong, Location: 0, Type: "Long", Span: name}, {Op: Convert, From: "Long", To: "Long", Span: name}},
		{{Op: PushString, Type: "String", String: constant, Span: literal}},
	}}}}}
	helper := Procedure{Parameters: []Location{0, 1}, ByRef: []bool{false, false}, Result: 2, Slots: Storage{0: {Kind: ValueKindString}, 1: {Kind: ValueKindLong}, 2: {Kind: ValueKindLong}}, Code: []Instruction{{Op: AssignLong, Location: 2, Type: "Long", Span: body, ValueSpan: body, Value: []Instruction{
		{Op: LoadLong, Location: 1, Type: "Long", Span: quota}, {Op: Convert, From: "Long", To: "Long", Span: operator},
		{Op: LoadString, Location: 0, Type: "String", Span: token}, {Op: CallIntrinsic, Intrinsic: intrinsic.Len, Span: length},
		{Op: Convert, From: "Long", To: "Long", Span: operator}, {Op: Subtract, Type: "Long", Span: operator},
	}}}}
	for _, cancelled := range []bool{false, true} {
		for _, budget := range []uint64{0, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17} {
			ctx, cancel := context.WithCancel(t.Context())
			var current context.Context = ctx
			limit := budget
			if cancelled {
				current = &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: int(budget) + 1}
				limit = 100
			}
			slots := Storage{0: {Kind: ValueKindLong, Number: 9}, 1: {Kind: ValueKindLong, Number: 99}}
			runner := interpreter{ctx: current, budget: limit, slots: slots, cells: makeCells(slots), procedures: map[uint32]Procedure{2: helper}, maxDepth: 128}
			_, err := runner.execute(code)
			cancel()
			ee, ok := errors.AsType[*ExecutionError](err)
			want := literal
			switch {
			case budget == 0:
				want = statement
			case budget == 6 || budget == 7:
				want = name
			case budget >= 8 && budget <= 10:
				want = call
			case budget == 11:
				want = body
			case budget == 12:
				want = quota
			case budget == 13 || budget >= 16:
				want = operator
			case budget == 14:
				want = token
			case budget == 15:
				want = length
			}
			code, class := ErrorBudget, ErrorClassResourceLimit
			if cancelled {
				code, class = ErrorCancelled, ErrorClassCancellation
			}
			if !ok || ee.Code != code || ee.Class() != class || ee.Span != want || errors.Is(err, context.Canceled) != cancelled {
				t.Fatalf("budget=%d cancelled=%v err=%v want=%v", budget, cancelled, err, want)
			}
			input, _ := runner.readSlot(0)
			dest, _ := runner.readSlot(1)
			if input.Number != 9 || dest.Number != 99 || !slices.Equal(constant, []uint16{'猫', 0xd83d, 0xde00}) {
				t.Fatal("caller/constant changed before store")
			}
			t.Logf("budget=%d cancel=%v span=%v input=%d destination=%d", budget, cancelled, ee.Span, input.Number, dest.Number)
		}
	}
	slots := Storage{0: {Kind: ValueKindLong, Number: 9}, 1: {Kind: ValueKindLong, Number: 99}}
	runner := interpreter{ctx: t.Context(), budget: 18, slots: slots, cells: makeCells(slots), procedures: map[uint32]Procedure{2: helper}, maxDepth: 128}
	if _, err := runner.execute(code); err != nil {
		t.Fatal(err)
	}
	input, _ := runner.readSlot(0)
	dest, _ := runner.readSlot(1)
	if input.Number != 9 || dest.Number != 6 || runner.used != 18 || !slices.Equal(constant, []uint16{'猫', 0xd83d, 0xde00}) {
		t.Fatalf("normal store %+v %+v %d", input, dest, runner.used)
	}
}
