package vm

import (
	"context"
	"errors"
	"testing"
	"unicode/utf16"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestCVarReturnsStringValueWithoutChangingContent(t *testing.T) {
	snapshot, _ := source.NewSnapshot(`CVar("input")`)
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	for _, text := range []string{"", "1.25E+", "日本😀"} {
		input := utf16.Encode([]rune(text))
		runner := interpreter{ctx: t.Context(), budget: 1}
		values, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CVar, Span: span}, []Value{{Kind: ValueKindString, String: input}})
		if err != nil || len(values) != 1 || values[0].Kind != ValueKindString || string(utf16.Decode(values[0].String)) != text {
			t.Fatalf("CVar(%q) = %#v, %v; want same String value", text, values, err)
		}
	}
}

func TestCVarStillObservesInstructionBudgetAndCancellation(t *testing.T) {
	snapshot, _ := source.NewSnapshot(`CVar("x")`)
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	code := []Instruction{{Op: AssignLong, Span: span, Value: []Instruction{
		{Op: PushString, String: []uint16{'x'}, Span: span},
		{Op: CallIntrinsic, Intrinsic: intrinsic.CVar, Span: span},
	}}}
	_, err := Execute(t.Context(), code, Storage{}, 1)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorBudget || executionErr.Span != span {
		t.Fatalf("CVar budget result = %v; want budget error at source span", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = Execute(ctx, code, Storage{}, 10)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorCancelled || executionErr.Span != span || !errors.Is(err, context.Canceled) {
		t.Fatalf("CVar cancellation result = %v; want cancellation at source span", err)
	}
}
