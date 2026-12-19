package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestIssue48TrimStringSpaceBoundariesAndBudgetAccounting(t *testing.T) {
	snapshot, err := source.NewSnapshot("Trim$(text)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		text   []uint16
		want   []uint16
		budget uint64
		used   uint64
	}{
		{"outer U+0020 only", []uint16{' ', ' ', 'T', 'Y', 'O', ' ', '4', '2', ' ', ' '}, []uint16{'T', 'Y', 'O', ' ', '4', '2'}, 12, 12},
		{"unchanged", []uint16{'T', 'Y', 'O', ' ', '4', '2'}, []uint16{'T', 'Y', 'O', ' ', '4', '2'}, 8, 8},
		{"empty", nil, nil, 0, 0},
		{"spaces only", []uint16{' ', ' ', ' '}, nil, 3, 3},
		{"tabs are preserved", []uint16{' ', '\t', 'T', '\t', ' '}, []uint16{'\t', 'T', '\t'}, 7, 7},
		{"nonbreaking spaces are preserved", []uint16{0x00a0, 'T', 0x00a0}, []uint16{0x00a0, 'T', 0x00a0}, 5, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := interpreter{ctx: t.Context(), budget: tc.budget}
			got, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.TrimString, Span: span}, []Value{{Kind: ValueKindString, String: tc.text}})
			if callErr != nil || len(got) != 1 || got[0].Kind != ValueKindString || !slices.Equal(got[0].String, tc.want) || runner.used != tc.used {
				t.Fatalf("Trim$ result = %v, err=%v, used=%d; want %v and %d charged units", got, callErr, runner.used, tc.want, tc.used)
			}
		})
	}
}

func TestIssue48TrimStringBudgetAndCancellationCoverScanAndCopy(t *testing.T) {
	snapshot, err := source.NewSnapshot("Trim$(text)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		text   []uint16
		budget uint64
		used   uint64
	}{
		{"scan", []uint16{' ', ' ', ' ', 'A'}, 2, 2},
		{"copy", []uint16{'A'}, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := interpreter{ctx: t.Context(), budget: tc.budget}
			_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.TrimString, Span: span}, []Value{{Kind: ValueKindString, String: tc.text}})
			executionErr, ok := errors.AsType[*ExecutionError](callErr)
			if !ok || executionErr.Code != ErrorBudget || executionErr.Span != span || runner.used != tc.used {
				t.Fatalf("Trim$ budget error = %v, used=%d; want source-located budget error after %d ticks", callErr, runner.used, tc.used)
			}
		})
	}

	base, cancel := context.WithCancel(t.Context())
	ctx := &issue48CancelAfterChecks{Context: base, remaining: 1, cancel: cancel}
	runner := interpreter{ctx: ctx, budget: 10}
	_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.TrimString, Span: span}, []Value{{Kind: ValueKindString, String: []uint16{'A'}}})
	executionErr, ok := errors.AsType[*ExecutionError](callErr)
	if !ok || executionErr.Code != ErrorCancelled || executionErr.Span != span || runner.used != 1 {
		t.Fatalf("Trim$ copy cancellation = %v, used=%d; want source-located cancellation after the scan tick", callErr, runner.used)
	}
}

type issue48CancelAfterChecks struct {
	context.Context
	remaining int
	cancel    context.CancelFunc
}

func (ctx *issue48CancelAfterChecks) Err() error {
	if ctx.remaining == 0 {
		ctx.cancel()
	} else {
		ctx.remaining--
	}
	return ctx.Context.Err()
}
