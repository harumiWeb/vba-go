package vm

import (
	"context"
	"errors"
	"math"
	"testing"
	"unicode/utf16"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestCDblEmptyProducesPositiveDoubleZero(t *testing.T) {
	snapshot, _ := source.NewSnapshot("CDbl(value)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	runner := interpreter{ctx: t.Context(), budget: 20}
	values, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindEmpty}})
	if err != nil || len(values) != 1 || values[0].Kind != ValueKindDouble || math.Float64bits(values[0].Double) != 0 {
		t.Fatalf("CDbl(Empty) = %#v, %v; want Double positive zero", values, err)
	}
	cell := interpreter{slots: Storage{0: {Kind: ValueKindEmpty}}}
	if err := cell.storeTypedCell(0, ValueKindEmpty, values[0], span); err != nil {
		t.Fatal(err)
	}
	loaded, err := cell.loadTypedCell(0, ValueKindEmpty, span)
	if err != nil || loaded.Kind != ValueKindDouble || math.Float64bits(loaded.Double) != 0 {
		t.Fatalf("Variant Double cell = %#v, %v", loaded, err)
	}
}

func TestCDblNullReturnsGuestError94AtCallSpan(t *testing.T) {
	snapshot, _ := source.NewSnapshot("CDbl(value)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	runner := interpreter{ctx: t.Context(), budget: 20}
	_, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindNull}})
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorInvalidUseOfNull || executionErr.Class() != ErrorClassGuestRuntime || executionErr.Span != span {
		t.Fatalf("CDbl(Null) error = %v, want guest runtime error 94 at CDbl call span", err)
	}
	if number, known := executionErr.Number(); number != 94 || !known {
		t.Fatalf("CDbl(Null) Number() = (%d,%t), want (94,true)", number, known)
	}
}

func TestCDblNumericStringsAndDoubleIdentity(t *testing.T) {
	snapshot, _ := source.NewSnapshot("CDbl(value)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	for _, tc := range []struct {
		input string
		want  float64
	}{{"-12.5", -12.5}, {"0.125", .125}} {
		runner := interpreter{ctx: t.Context(), budget: 100}
		values, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindString, String: utf16.Encode([]rune(tc.input))}})
		if err != nil || len(values) != 1 || values[0].Kind != ValueKindDouble || values[0].Double != tc.want {
			t.Errorf("CDbl(%q) = %#v, %v; want Double %v", tc.input, values, err, tc.want)
		}
	}
	runner := interpreter{ctx: t.Context(), budget: 20}
	values, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindDouble, Double: 3.25}})
	if err != nil || len(values) != 1 || values[0].Kind != ValueKindDouble || values[0].Double != 3.25 {
		t.Fatalf("CDbl(Double) = %#v, %v; want identity", values, err)
	}
	comma := interpreter{ctx: t.Context(), budget: 20}
	_, err = comma.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindString, String: utf16.Encode([]rune("1,25"))}})
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorUnsupported || executionErr.Span != span {
		t.Fatalf("CDbl(locale comma) error = %v; want explicit unsupported at call span", err)
	}
}

func TestCDblNonnumericStringsAreGuestTypeMismatchAtCallSpan(t *testing.T) {
	snapshot, _ := source.NewSnapshot("CDbl(value)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	for _, input := range []string{"", "abc"} {
		runner := interpreter{ctx: t.Context(), budget: 100}
		_, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindString, String: utf16.Encode([]rune(input))}})
		executionErr, ok := errors.AsType[*ExecutionError](err)
		if !ok || executionErr.Code != ErrorTypeMismatch || executionErr.Class() != ErrorClassGuestRuntime || executionErr.Span != span {
			t.Errorf("CDbl(%q) error = %v; want guest type mismatch at call span", input, err)
			continue
		}
		if number, known := executionErr.Number(); number != 13 || !known {
			t.Errorf("CDbl(%q) Number() = (%d,%t), want (13,true)", input, number, known)
		}
	}
	limited := interpreter{ctx: t.Context(), budget: 1}
	_, err := limited.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindString, String: utf16.Encode([]rune("abc"))}})
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorBudget || executionErr.Span != span {
		t.Fatalf("CDbl nonnumeric budget error = %v; want budget error at call span", err)
	}
}

func TestCDblExponentStringFromItem229(t *testing.T) {
	snapshot, _ := source.NewSnapshot("CDbl(value)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	runner := interpreter{ctx: t.Context(), budget: 100}
	values, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindString, String: utf16.Encode([]rune("1.25E+3"))}})
	if err != nil || len(values) != 1 || values[0].Kind != ValueKindDouble || values[0].Double != 1250 {
		t.Fatalf("CDbl(item229 exponent string) = %#v, %v; want Double 1250", values, err)
	}
	for _, input := range []string{"1.25E+"} {
		runner := interpreter{ctx: t.Context(), budget: 100}
		_, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindString, String: utf16.Encode([]rune(input))}})
		executionErr, ok := errors.AsType[*ExecutionError](err)
		if !ok || executionErr.Code != ErrorUnsupported || executionErr.Span != span {
			t.Errorf("CDbl(%q) error = %v; want unsupported at call span", input, err)
		}
	}
	overflowRunner := interpreter{ctx: t.Context(), budget: 100}
	_, err = overflowRunner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindString, String: utf16.Encode([]rune("1E+309"))}})
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorOverflow || executionErr.Class() != ErrorClassGuestRuntime || executionErr.Span != span {
		t.Fatalf("CDbl overflow error = %v; want guest runtime overflow at call span", err)
	}
	if number, known := executionErr.Number(); number != 6 || !known {
		t.Fatalf("CDbl overflow Number() = (%d,%t), want (6,true)", number, known)
	}
	limited := interpreter{ctx: t.Context(), budget: 1}
	_, err = limited.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.CDbl, Span: span}, []Value{{Kind: ValueKindString, String: utf16.Encode([]rune("1.25E+3"))}})
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorBudget || executionErr.Span != span {
		t.Fatalf("CDbl exponent budget error = %v; want budget error at call span", err)
	}
}

func TestIsNumericDoubleIsTrue(t *testing.T) {
	snapshot, _ := source.NewSnapshot("IsNumeric(value)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	runner := interpreter{ctx: t.Context(), budget: 20}
	values, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.IsNumeric, Span: span}, []Value{{Kind: ValueKindDouble, Double: 1.25}})
	if err != nil || len(values) != 1 || values[0].Kind != ValueKindBoolean || !values[0].Boolean {
		t.Fatalf("IsNumeric(Double) = %#v, %v; want True", values, err)
	}
}

func TestIsNumericObservedExponentStringProfile(t *testing.T) {
	snapshot, _ := source.NewSnapshot("IsNumeric(value)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	tests := []struct {
		text      string
		want      bool
		wantError ErrorCode
	}{
		{"1.25E3", true, ""},
		{"1.25E+3", true, ""},
		{"1.25E-3", true, ""},
		{"1.25", true, ""},
		{"1.25E", false, ""},
		{"1.25EE3", false, ""},
		{"1.25E+", false, ""},
		{"abc", false, ""},
		{"1.25e3", false, ErrorUnsupported},
		{"1.25E+3x", false, ErrorUnsupported},
		{"1.25EE+3", false, ErrorUnsupported},
		{"E", false, ""},
		{"HELLO", false, ""},
		{"TEST", false, ""},
		{"1E999999", false, ErrorUnsupported},
		{"1E-999999", false, ErrorUnsupported},
	}
	for _, tc := range tests {
		t.Run(tc.text, func(t *testing.T) {
			runner := interpreter{ctx: t.Context(), budget: 100}
			values, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.IsNumeric, Span: span}, []Value{{Kind: ValueKindString, String: utf16.Encode([]rune(tc.text))}})
			if tc.wantError != "" {
				executionErr, ok := errors.AsType[*ExecutionError](err)
				if !ok || executionErr.Code != tc.wantError || executionErr.Span != span {
					t.Fatalf("IsNumeric(%q) error = %v; want %s at call span", tc.text, err, tc.wantError)
				}
				return
			}
			if err != nil || len(values) != 1 || values[0].Kind != ValueKindBoolean || values[0].Boolean != tc.want {
				t.Fatalf("IsNumeric(%q) = %#v, %v; want Boolean %t", tc.text, values, err, tc.want)
			}
		})
	}
}

func TestIsNumericStringKeepsBudgetAndCancellationFailures(t *testing.T) {
	snapshot, _ := source.NewSnapshot("IsNumeric(value)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	value := Value{Kind: ValueKindString, String: utf16.Encode([]rune("1.25E+3"))}
	limited := interpreter{ctx: t.Context(), budget: 0}
	_, err := limited.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.IsNumeric, Span: span}, []Value{value})
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorBudget || executionErr.Span != span {
		t.Fatalf("IsNumeric budget error = %v; want budget error at call span", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cancelled := interpreter{ctx: ctx, budget: 100}
	_, err = cancelled.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.IsNumeric, Span: span}, []Value{value})
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorCancelled || executionErr.Span != span {
		t.Fatalf("IsNumeric cancellation error = %v; want cancellation at call span", err)
	}
}

func TestSplitReturnsTypedZeroBasedStringArray(t *testing.T) {
	snapshot, _ := source.NewSnapshot("Split(value, delimiter)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	for _, tc := range []struct {
		input string
		want  []string
	}{
		{"", nil}, {"a,,b,", []string{"a", "", "b", ""}},
	} {
		runner := interpreter{ctx: t.Context(), budget: 100}
		values, err := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.Split, Span: span}, []Value{
			{Kind: ValueKindString, String: utf16.Encode([]rune(tc.input))},
			{Kind: ValueKindString, String: []uint16{','}},
		})
		if err != nil || len(values) != 1 || values[0].Kind != ValueKindArray || values[0].Array == nil {
			t.Fatalf("Split(%q) = %#v, %v; want Variant array value", tc.input, values, err)
		}
		if values[0].Array.Lower != 0 || len(values[0].Array.Values) != len(tc.want) {
			t.Fatalf("Split(%q) descriptor = %+v; want lower 0 and %d elements", tc.input, values[0].Array, len(tc.want))
		}
		for i, want := range tc.want {
			if string(utf16.Decode(values[0].Array.Values[i].String)) != want {
				t.Errorf("Split(%q)[%d] = %q, want %q", tc.input, i, string(utf16.Decode(values[0].Array.Values[i].String)), want)
			}
		}
	}
}

func TestSplitBudgetAndCancellationKeepCallSpan(t *testing.T) {
	snapshot, _ := source.NewSnapshot("Split(value, delimiter)")
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	arguments := []Value{
		{Kind: ValueKindString, String: utf16.Encode([]rune("word list"))},
		{Kind: ValueKindString, String: []uint16{' '}},
	}
	limited := interpreter{ctx: t.Context(), budget: 1}
	_, err := limited.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.Split, Span: span}, arguments)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorBudget || executionErr.Span != span {
		t.Fatalf("Split budget error = %v; want budget error at call span", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cancelled := interpreter{ctx: ctx, budget: 100}
	_, err = cancelled.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.Split, Span: span}, arguments)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorCancelled || executionErr.Span != span || !errors.Is(err, context.Canceled) {
		t.Fatalf("Split cancellation error = %v; want cancellation at call span", err)
	}
}
