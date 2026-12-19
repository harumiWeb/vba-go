package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestIssue63LTrimStringU0020BoundariesAndCharging(t *testing.T) {
	snapshot, err := source.NewSnapshot("LTrim$(text)")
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
		{"no leading spaces", []uint16{'N', 'o', ' ', 't', 'r', 'i', 'm'}, []uint16{'N', 'o', ' ', 't', 'r', 'i', 'm'}, 8},
		{"preserve internal and trailing spaces", []uint16{' ', ' ', 'A', ' ', 'B', ' ', ' '}, []uint16{'A', ' ', 'B', ' ', ' '}, 8},
		{"tab and NBSP remain", []uint16{' ', '\t', 0x00a0, 'Y', ' '}, []uint16{'\t', 0x00a0, 'Y', ' '}, 6},
		{"supplementary character remains as UTF-16 pair", []uint16{' ', 0xd83d, 0xde00, ' ', ' '}, []uint16{0xd83d, 0xde00, ' ', ' '}, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := slices.Clone(tc.text)
			originalInput := slices.Clone(input)
			runner := interpreter{ctx: t.Context(), budget: tc.used}
			got, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.LTrimString, Span: span}, []Value{{Kind: ValueKindString, String: input}})
			if callErr != nil || len(got) != 1 || got[0].Kind != ValueKindString || !slices.Equal(got[0].String, tc.want) || runner.used != tc.used {
				t.Fatalf("LTrim$ result = %v, err=%v, used=%d; want %v and %d charged units", got, callErr, runner.used, tc.want, tc.used)
			}
			if !slices.Equal(input, tc.text) {
				t.Fatalf("LTrim$ changed input: got %v, want %v", input, tc.text)
			}
			if len(got[0].String) > 0 {
				mutated := uint16('X')
				if got[0].String[0] == mutated {
					mutated = 'Y'
				}
				got[0].String[0] = mutated
				if !slices.Equal(input, originalInput) {
					t.Fatalf("mutating LTrim$ result changed the full input: got %v, original %v", input, originalInput)
				}
			}
		})
	}
}

func TestIssue63LTrimStringBudgetAndCancellationCoverScanAndLongCopy(t *testing.T) {
	snapshot, err := source.NewSnapshot("LTrim$(text)")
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
		{"all-space scan", []uint16{' ', ' ', ' '}, 2, 2},
		{"long unchanged copy", slices.Repeat([]uint16{'A'}, 4096), 4096, 4096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := interpreter{ctx: t.Context(), budget: tc.budget}
			_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.LTrimString, Span: span}, []Value{{Kind: ValueKindString, String: tc.text}})
			executionErr, ok := errors.AsType[*ExecutionError](callErr)
			if !ok || executionErr.Code != ErrorBudget || executionErr.Span != span || runner.used != tc.used {
				t.Fatalf("LTrim$ budget error = %v, used=%d; want source-located budget error after %d ticks", callErr, runner.used, tc.used)
			}
		})
	}

	for _, tc := range []struct {
		name string
		text []uint16
	}{
		{"all-space scan", []uint16{' ', ' ', ' ', ' '}},
		{"long unchanged copy", slices.Repeat([]uint16{'A'}, 4096)},
	} {
		t.Run(tc.name+" cancellation", func(t *testing.T) {
			base, cancel := context.WithCancel(t.Context())
			ctx := &issue48CancelAfterChecks{Context: base, remaining: 1, cancel: cancel}
			runner := interpreter{ctx: ctx, budget: 10_000}
			_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.LTrimString, Span: span}, []Value{{Kind: ValueKindString, String: tc.text}})
			executionErr, ok := errors.AsType[*ExecutionError](callErr)
			if !ok || executionErr.Code != ErrorCancelled || executionErr.Span != span || runner.used != 1 {
				t.Fatalf("LTrim$ cancellation = %v, used=%d; want source-located cancellation after one tick", callErr, runner.used)
			}
		})
	}
}
