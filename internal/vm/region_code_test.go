package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestRegionCodeIntrinsicCopyAndCancellation(t *testing.T) {
	snapshot, err := source.NewSnapshot("UCase$(Left$(raw, 2))")
	if err != nil {
		t.Fatal(err)
	}
	leftSpan, _ := snapshot.Span(7, 20)
	upperSpan, _ := snapshot.Span(0, len(snapshot.Text()))
	left := Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.LeftString, Span: leftSpan}
	upper := Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.UCaseString, Span: upperSpan}
	input := []uint16{'j', 'p', 0xd83d, 0xde00}
	before := slices.Clone(input)
	length := Value{Kind: ValueKindLong, Number: 2}
	runner := interpreter{ctx: t.Context(), budget: 4}
	prefix, err := runner.evaluateIntrinsic(left, []Value{{Kind: ValueKindString, String: input}, length})
	if err != nil || runner.used != 2 || len(prefix) != 1 || !slices.Equal(prefix[0].String, before[:2]) {
		t.Fatalf("prefix=%+v used=%d error=%v", prefix, runner.used, err)
	}
	originalPrefix := prefix[0]
	result, err := runner.evaluateIntrinsic(upper, prefix)
	if err != nil || runner.used != 4 || len(result) != 1 || !slices.Equal(result[0].String, []uint16{'J', 'P'}) {
		t.Fatalf("upper=%+v used=%d error=%v", result, runner.used, err)
	}
	result[0].String[0] = '?'
	if originalPrefix.String[0] != 'j' {
		t.Fatal("uppercase result aliases the prefix")
	}
	originalPrefix.String[0] = '?'
	if !slices.Equal(input, before) {
		t.Fatal("prefix aliases or changed the input")
	}

	for _, instruction := range []Instruction{left, upper} {
		for _, cancelOnSecondUnit := range []bool{false, true} {
			ctx, cancel := context.WithCancel(t.Context())
			var current context.Context = ctx
			want := ErrorBudget
			if cancelOnSecondUnit {
				current = &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: 2}
				want = ErrorCancelled
			}
			runner := interpreter{ctx: current, budget: 1}
			stack := []Value{{Kind: ValueKindString, String: input}}
			if instruction.Intrinsic == intrinsic.LeftString {
				stack = append(stack, length)
			}
			got, err := runner.evaluateIntrinsic(instruction, stack)
			cancel()
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != want || failure.Span != instruction.Span || runner.used != 1 ||
				len(got) != 0 || !slices.Equal(input, before) {
				t.Fatalf("intrinsic=%v cancelled=%v used=%d result=%+v error=%v", instruction.Intrinsic, cancelOnSecondUnit, runner.used, got, err)
			}
		}
	}

	text := Value{Kind: ValueKindString, String: input}
	for _, args := range [][]Value{
		{text},
		{length, text},
		{text, {Kind: ValueKindInteger, Number: 2}},
		{text, {Kind: ValueKindLong, Number: -1}},
	} {
		runner := interpreter{ctx: t.Context(), budget: 5}
		got, err := runner.evaluateIntrinsic(left, args)
		failure, ok := errors.AsType[*ExecutionError](err)
		if !ok || failure.Code != ErrorUnsupported || failure.Span != leftSpan || len(got) != 0 || runner.used != 0 {
			t.Fatalf("stack=%+v result=%+v used=%d error=%v", args, got, runner.used, err)
		}
	}
}
