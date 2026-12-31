package vm

import (
	"errors"
	"math"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

func TestDirectDoubleFunctionEntry(t *testing.T) {
	programs := map[uint32]Procedure{1: {
		Slots:      Storage{0: {Kind: ValueKindDouble}, 1: {Kind: ValueKindDouble}, 2: {Kind: ValueKindDouble}},
		Parameters: []Location{0, 1},
		Result:     2,
		Code: []Instruction{{Op: AssignDouble, Location: 2, Value: []Instruction{
			{Op: LoadDouble, Location: 0}, {Op: LoadDouble, Location: 1}, {Op: Multiply, Type: "Double"},
		}}},
	}}
	args := []Value{{Kind: ValueKindDouble, Double: 2}, {Kind: ValueKindDouble, Double: 0.125}}
	got, err := ExecuteFunctionValues(t.Context(), programs, 1, args, 100, 10)
	if err != nil || got.Value.Kind != ValueKindDouble || got.Value.Double != 0.25 {
		t.Fatalf("Double entry: %+v, %v", got, err)
	}
	for _, tc := range []struct {
		name  string
		other Value
		code  ErrorCode
	}{
		{"long", Value{Kind: ValueKindLong, Number: 1}, ErrorUnsupported},
		{"nan", Value{Kind: ValueKindDouble, Double: math.NaN()}, ErrorInvalidInput},
		{"infinity", Value{Kind: ValueKindDouble, Double: math.Inf(1)}, ErrorInvalidInput},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := range args {
				pair := append([]Value(nil), args...)
				pair[i] = tc.other
				result, err := ExecuteFunctionValues(t.Context(), programs, 1, pair, 100, 10)
				failure, ok := errors.AsType[*ExecutionError](err)
				if !ok || failure.Code != tc.code || result.Used != 0 {
					t.Fatalf("direct Double input: %+v, %v", result, err)
				}
			}
		})
	}
	t.Run("guest-call", func(t *testing.T) {
		interpreter := interpreter{ctx: t.Context(), budget: 100, maxDepth: 10, procedures: programs}
		_, err := interpreter.call(1, args, []uint32{0, 1}, source.Span{}, 1)
		failure, ok := errors.AsType[*ExecutionError](err)
		if !ok || failure.Code != ErrorUnsupported {
			t.Fatalf("guest call should reject Double formals: %v", err)
		}
	})
}

func TestDoubleConversionFromInteger(t *testing.T) {
	snapshot, err := source.NewSnapshot("+")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, from string
		op         Op
		value      int64
		code       ErrorCode
	}{
		{"integer-max", "Integer", PushInteger, 32767, ""},
		{"integer-min", "Integer", PushInteger, -32768, ""},
		{"integer-overflow", "Integer", PushInteger, 32768, ErrorOverflow},
		{"integer-underflow", "Integer", PushInteger, -32769, ErrorOverflow},
		{"from-mismatch", "Integer", PushLong, 1, ErrorUnsupported},
		{"existing-long", "Long", PushLong, 2147483647, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := interpreter{ctx: t.Context(), budget: 10}
			got, err := v.evaluate([]Instruction{
				{Op: tc.op, Integer: tc.value},
				{Op: Convert, From: tc.from, To: "Double", Span: span},
			})
			if tc.code == "" {
				if err != nil || got.Kind != ValueKindDouble || got.Double != float64(tc.value) {
					t.Fatalf("conversion: %+v, %v", got, err)
				}
				return
			}
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != tc.code || failure.Span != span || got.Kind != ValueKindUnknown {
				t.Fatalf("conversion failure: %+v, %v", got, err)
			}
		})
	}
}
