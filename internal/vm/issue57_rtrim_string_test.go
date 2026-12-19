package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestIssue57RTrimStringU0020BoundariesAndCharging(t *testing.T) {
	snapshot, err := source.NewSnapshot("RTrim$(text)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		text, want []uint16
		used       uint64
	}{
		{"empty", nil, nil, 0},
		{"single space", []uint16{' '}, nil, 1},
		{"all spaces", []uint16{' ', ' ', ' '}, nil, 3},
		{"preserve leading spaces and internals", []uint16{' ', ' ', 'A', ' ', 'B', ' ', ' '}, []uint16{' ', ' ', 'A', ' ', 'B'}, 8},
		{"tab and full-width space remain", []uint16{'\t', 'A', 0x3000, ' '}, []uint16{'\t', 'A', 0x3000}, 5},
		{"supplementary character remains", []uint16{' ', 0xd83d, 0xde00, ' '}, []uint16{' ', 0xd83d, 0xde00}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := slices.Clone(tc.text)
			runner := interpreter{ctx: t.Context(), budget: tc.used}
			got, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.RTrimString, Span: span}, []Value{{Kind: ValueKindString, String: input}})
			if callErr != nil || len(got) != 1 || got[0].Kind != ValueKindString || !slices.Equal(got[0].String, tc.want) || runner.used != tc.used {
				t.Fatalf("RTrim$ result = %v, err=%v, used=%d; want %v and %d charged units", got, callErr, runner.used, tc.want, tc.used)
			}
			if !slices.Equal(input, tc.text) {
				t.Fatalf("RTrim$ changed input: got %v, want %v", input, tc.text)
			}
			if len(got[0].String) > 0 {
				got[0].String[0] = 'X'
				if len(input) > 0 && input[0] == 'X' {
					t.Fatal("RTrim$ result aliases input storage")
				}
			}
		})
	}
}

func TestIssue57RTrimStringBudgetAndCancellationRetainCallSpan(t *testing.T) {
	snapshot, err := source.NewSnapshot("RTrim$(text)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		text         []uint16
		budget, used uint64
	}{
		{"scan", []uint16{'A', ' '}, 1, 1},
		{"copy", []uint16{'A'}, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := interpreter{ctx: t.Context(), budget: tc.budget}
			_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.RTrimString, Span: span}, []Value{{Kind: ValueKindString, String: tc.text}})
			executionErr, ok := errors.AsType[*ExecutionError](callErr)
			if !ok || executionErr.Code != ErrorBudget || executionErr.Span != span || runner.used != tc.used {
				t.Fatalf("RTrim$ budget error = %v, used=%d; want source-located budget error after %d ticks", callErr, runner.used, tc.used)
			}
		})
	}

	base, cancel := context.WithCancel(t.Context())
	ctx := &issue48CancelAfterChecks{Context: base, remaining: 1, cancel: cancel}
	runner := interpreter{ctx: ctx, budget: 10}
	_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.RTrimString, Span: span}, []Value{{Kind: ValueKindString, String: []uint16{'A'}}})
	executionErr, ok := errors.AsType[*ExecutionError](callErr)
	if !ok || executionErr.Code != ErrorCancelled || executionErr.Span != span || runner.used != 1 {
		t.Fatalf("RTrim$ copy cancellation = %v, used=%d; want source-located cancellation after the scan tick", callErr, runner.used)
	}
}
