package vm

import (
	"context"
	"errors"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestIssue49StringFunctionArgumentUsesIndependentCalleeSlot(t *testing.T) {
	ctx := t.Context()
	callSpan := issue49CallSpan(t)
	programs := issue49StringCallPrograms(callSpan)
	input := Value{Kind: ValueKindString, String: []uint16{'a', 'b', 'c'}}
	result, err := ExecuteFunctionValue(ctx, programs, 1, input, 100, 8)
	if err != nil || result.Value.Kind != ValueKindLong || result.Value.Number != 3 {
		t.Fatalf("result after callee changes its String formal = %+v, %v; want caller's original String length 3", result.Value, err)
	}
}

func TestIssue49StringFrameCopyHonorsBudgetAndCancellationAtCallSpan(t *testing.T) {
	callSpan := issue49CallSpan(t)
	programs := issue49StringCallPrograms(callSpan)
	input := Value{Kind: ValueKindString, String: []uint16{'a', 'b', 'c'}}
	_, err := ExecuteFunctionValue(t.Context(), programs, 1, input, 7, 8)
	var executionErr *ExecutionError
	if !errors.As(err, &executionErr) || executionErr.Code != ErrorBudget || executionErr.Span != callSpan {
		t.Fatalf("budget during nested String copy = %v; want budget error at the call span", err)
	}

	ctx := &issue49CancelContext{Context: context.Background(), cancelAt: 8}
	_, err = ExecuteFunctionValue(ctx, programs, 1, input, 100, 8)
	if !errors.As(err, &executionErr) || executionErr.Code != ErrorCancelled || executionErr.Span != callSpan {
		t.Fatalf("cancellation during nested String copy = %v; want cancellation at the call span", err)
	}
}

func issue49StringCallPrograms(callSpan source.Span) map[uint32]Procedure {
	main := Procedure{
		Parameters: []Location{0},
		Slots: Storage{
			0: {Kind: ValueKindString},
			1: {Kind: ValueKindLong},
			2: {Kind: ValueKindLong},
		},
		Result: 1,
		Code: []Instruction{
			{Op: AssignLong, Location: 2, Type: "Long", Span: callSpan, Value: []Instruction{{
				Op: CallFunction, CallTarget: 2, Span: callSpan,
				Arguments:          [][]Instruction{{{Op: LoadString, Location: 0, Type: "String", Span: callSpan}}},
				ArgumentParameters: []uint32{0},
			}}},
			{Op: AssignLong, Location: 1, Type: "Long", Span: callSpan, Value: []Instruction{
				{Op: LoadString, Location: 0, Type: "String", Span: callSpan},
				{Op: CallIntrinsic, Intrinsic: intrinsic.Len, Span: callSpan},
			}},
		},
	}
	callee := Procedure{
		Parameters: []Location{0},
		Slots: Storage{
			0: {Kind: ValueKindString},
			1: {Kind: ValueKindLong},
		},
		Result: 1,
		Code: []Instruction{
			{Op: AssignString, Location: 0, Span: callSpan, Value: []Instruction{{Op: PushString, Type: "String", String: []uint16{'x'}, Span: callSpan}}},
			{Op: AssignLong, Location: 1, Type: "Long", Span: callSpan, Value: []Instruction{{Op: PushLong, Type: "Long", Integer: 0, Span: callSpan}}},
		},
	}
	return map[uint32]Procedure{1: main, 2: callee}
}

func issue49CallSpan(t *testing.T) source.Span {
	t.Helper()
	snapshot, err := source.NewSnapshot("012345678901234567890123456789")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(10, 20)
	if err != nil {
		t.Fatal(err)
	}
	return span
}

type issue49CancelContext struct {
	context.Context
	checks   int
	cancelAt int
}

func (ctx *issue49CancelContext) Err() error {
	ctx.checks++
	if ctx.checks >= ctx.cancelAt {
		return context.Canceled
	}
	return nil
}
