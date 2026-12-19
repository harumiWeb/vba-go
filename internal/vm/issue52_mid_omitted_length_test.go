package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestIssue52MidOmittedLengthUsesUTF16UnitsAndCopiesOnlyResult(t *testing.T) {
	snapshot, err := source.NewSnapshot("Mid$(text, start)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		text  []uint16
		start int64
		want  []uint16
	}{
		{"empty", nil, 1, nil},
		{"from first", []uint16{'A', 'B'}, 1, []uint16{'A', 'B'}},
		{"last unit", []uint16{'A', 'B'}, 2, []uint16{'B'}},
		{"beyond end", []uint16{'A', 'B'}, 3, nil},
		{"preserve surrogate pair", []uint16{0xd83d, 0xde00}, 1, []uint16{0xd83d, 0xde00}},
		{"UTF16 boundary can be split internally", []uint16{0xd83d, 0xde00}, 2, []uint16{0xde00}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := interpreter{ctx: t.Context(), budget: 100}
			got, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.MidStringToEnd, Span: span}, []Value{
				{Kind: ValueKindString, String: tc.text}, {Kind: ValueKindLong, Number: tc.start},
			})
			if callErr != nil || len(got) != 1 || got[0].Kind != ValueKindString || !slices.Equal(got[0].String, tc.want) || runner.used != uint64(len(tc.want)) {
				t.Fatalf("Mid$(text, %d) = %v, %v, used=%d; want %v and copy cost %d", tc.start, got, callErr, runner.used, tc.want, len(tc.want))
			}
		})
	}
}

func TestIssue52MidOmittedLengthRejectsMalformedCallsAtOriginalSpan(t *testing.T) {
	snapshot, err := source.NewSnapshot("Mid$(text, start)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		arguments []Value
		want      string
	}{
		{"non-String text", []Value{{Kind: ValueKindLong}, {Kind: ValueKindLong, Number: 1}}, "bytecode intrinsic argument kind does not match its metadata"},
		{"unconverted Integer start", []Value{{Kind: ValueKindString}, {Kind: ValueKindInteger, Number: 1}}, "Mid$ arguments are outside the checked String/Long subset"},
		{"missing start operand", []Value{{Kind: ValueKindString}}, "bytecode intrinsic metadata or arguments are unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := interpreter{ctx: t.Context(), budget: 100}
			_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.MidStringToEnd, Span: span}, tc.arguments)
			executionErr, ok := errors.AsType[*ExecutionError](callErr)
			if !ok || executionErr.Code != ErrorUnsupported || executionErr.Err.Error() != tc.want || executionErr.Span != span || runner.used != 0 {
				t.Fatalf("malformed intrinsic = %v, used=%d; want Unsupported %q at call span without ticks", callErr, runner.used, tc.want)
			}
		})
	}
}

func TestIssue52MidOmittedLengthHonorsCopyBudgetAndCancellation(t *testing.T) {
	snapshot, err := source.NewSnapshot("Mid$(text, start)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	args := []Value{{Kind: ValueKindString, String: []uint16{'A', 'B'}}, {Kind: ValueKindLong, Number: 1}}
	runner := interpreter{ctx: t.Context(), budget: 1}
	_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.MidStringToEnd, Span: span}, args)
	executionErr, ok := errors.AsType[*ExecutionError](callErr)
	if !ok || executionErr.Code != ErrorBudget || executionErr.Span != span || runner.used != 1 {
		t.Fatalf("copy budget result = %v, used=%d; want source-located budget exhaustion after one unit", callErr, runner.used)
	}

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	runner = interpreter{ctx: cancelled, budget: 100}
	_, callErr = runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.MidStringToEnd, Span: span}, args)
	executionErr, ok = errors.AsType[*ExecutionError](callErr)
	if !ok || executionErr.Code != ErrorCancelled || executionErr.Span != span || runner.used != 0 {
		t.Fatalf("cancelled intrinsic = %v, used=%d; want source-located cancellation before copying", callErr, runner.used)
	}
}
