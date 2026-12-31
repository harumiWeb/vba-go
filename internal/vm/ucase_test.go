package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestUCaseStringVM(t *testing.T) {
	snapshot, err := source.NewSnapshot("UCase$(name)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	instruction := Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.UCaseString, Span: span}
	input := []uint16{' ', 'a', 'B', 'z', '-', '9', '\t', 0}
	expected := []uint16{' ', 'A', 'B', 'Z', '-', '9', '\t', 0}
	runner := interpreter{ctx: t.Context(), budget: uint64(len(input))}
	got, err := runner.evaluateIntrinsic(instruction, []Value{{Kind: ValueKindString, String: input}})
	if err != nil || len(got) != 1 || got[0].Kind != ValueKindString || !slices.Equal(got[0].String, expected) ||
		runner.used != uint64(len(input)) {
		t.Fatalf("got=%+v used=%d err=%v", got, runner.used, err)
	}
	got[0].String[1] = '?'
	if input[1] != 'a' || input[3] != 'z' {
		t.Fatal("uppercase changed or aliased the input")
	}
	for _, tc := range []struct {
		name   string
		data   []uint16
		budget uint64
		code   ErrorCode
	}{
		{"budget", input, 2, ErrorBudget},
		{"cancel", input, 100, ErrorCancelled},
		{"non-ASCII", []uint16{'a', 'é'}, 10, ErrorUnsupported},
		{"surrogate", []uint16{'a', 0xd83d, 0xde00}, 10, ErrorUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var current context.Context = ctx
			if tc.code == ErrorCancelled {
				current = &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: 3}
			}
			runner := interpreter{ctx: current, budget: tc.budget}
			before := slices.Clone(tc.data)
			values, err := runner.evaluateIntrinsic(instruction, []Value{{Kind: ValueKindString, String: tc.data}})
			var failure *ExecutionError
			if !errors.As(err, &failure) || failure.Code != tc.code || failure.Span != span ||
				len(values) != 0 || !slices.Equal(tc.data, before) {
				t.Fatalf("got=%+v error=%v (want %s at call span and unchanged input)", values, err, tc.code)
			}
		})
	}
}
