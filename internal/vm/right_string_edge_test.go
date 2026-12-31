package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestRightSubstringCopyAndCancellation(t *testing.T) {
	snap, err := source.NewSnapshot("Right$(raw, 3)")
	if err != nil {
		t.Fatal(err)
	}
	span, _ := snap.Span(0, len(snap.Text()))
	right := Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.RightString, Span: span}
	input := []uint16{0xd83d, 0xde00, 'a', 'b', 'c'}
	before := slices.Clone(input)
	args := []Value{{Kind: ValueKindString, String: input}, {Kind: ValueKindLong, Number: 3}}
	runner := interpreter{ctx: t.Context(), budget: 3}
	copied, err := runner.evaluateIntrinsic(right, args)
	if err != nil || runner.used != 3 || len(copied) != 1 || !slices.Equal(copied[0].String, []uint16{'a', 'b', 'c'}) {
		t.Fatalf("value=%+v used=%d error=%v", copied, runner.used, err)
	}
	copied[0].String[0] = '?'
	if !slices.Equal(input, before) {
		t.Fatal("Right$ output aliases input")
	}
	for _, paid := range []uint64{0, 2} {
		ctx, cancel := context.WithCancel(t.Context())
		runner := interpreter{ctx: &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: int(paid) + 1}, budget: paid}
		result, err := runner.evaluateIntrinsic(right, args)
		cancel()
		failure, ok := errors.AsType[*ExecutionError](err)
		if !ok || failure.Code != ErrorCancelled || failure.Span != span || len(result) != 0 || runner.used != paid || !slices.Equal(input, before) {
			t.Fatalf("value=%+v used=%d error=%v", result, runner.used, err)
		}
		if n, ok := failure.Number(); ok {
			t.Fatalf("unexpected guest number %d", n)
		}
	}
}

func TestSubstringUCaseAndConcatCancellationOrder(t *testing.T) {
	snap, err := source.NewSnapshot("UCase$(a & b)")
	if err != nil {
		t.Fatal(err)
	}
	upperSpan, _ := snap.Span(0, len(snap.Text()))
	concatSpan, _ := snap.Span(9, 10)
	for _, tc := range []struct {
		name             string
		budget, wantUsed uint64
		cancelAt         int
		code             ErrorCode
		span             source.Span
	}{
		{"UCase non-ASCII", 1, 1, 0, ErrorUnsupported, upperSpan},
		{"UCase cancellation before non-ASCII", 0, 0, 1, ErrorCancelled, upperSpan},
		{"concat budget preflight", 6, 5, 6, ErrorBudget, concatSpan},
		{"concat cancellation in copy", 7, 6, 7, ErrorCancelled, concatSpan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var current context.Context = ctx
			if tc.cancelAt != 0 {
				current = &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: tc.cancelAt}
			}
			runner := interpreter{ctx: current, budget: tc.budget}
			var err error
			if tc.span == upperSpan {
				values, failure := runner.evaluateIntrinsic(Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.UCaseString, Span: upperSpan},
					[]Value{{Kind: ValueKindString, String: []uint16{0xde00}}})
				err = failure
				if len(values) != 0 {
					t.Fatalf("partial output: %+v", values)
				}
			} else {
				value, failure := runner.evaluate([]Instruction{
					{Op: PushString, String: []uint16{'a'}}, {Op: PushString, String: []uint16{'b'}}, {Op: ConcatString, Span: concatSpan},
				})
				err = failure
				if value.Kind != 0 || value.String != nil {
					t.Fatalf("partial output: %+v", value)
				}
			}
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != tc.code || failure.Span != tc.span || runner.used != tc.wantUsed {
				t.Fatalf("used=%d error=%v, want %d and %s", runner.used, err, tc.wantUsed, tc.code)
			}
			if n, ok := failure.Number(); ok {
				t.Fatalf("unexpected guest number %d", n)
			}
		})
	}
}
