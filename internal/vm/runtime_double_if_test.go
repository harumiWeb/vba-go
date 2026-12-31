package vm

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

func TestDoubleIfVMComparisonFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(Storage, []Instruction) []Instruction
		code ErrorCode
	}{
		{"comparison-operator", func(_ Storage, c []Instruction) []Instruction { c[2].Operator = "<"; return c }, ErrorUnsupported},
		{"comparison-type", func(_ Storage, c []Instruction) []Instruction { c[2].Type = "Long"; return c }, ErrorUnsupported},
		{"load-slot-missing", func(_ Storage, c []Instruction) []Instruction { c[0].Location = 7; return c }, ErrorUnsupported},
		{"load-slot-type", func(s Storage, c []Instruction) []Instruction { s[0] = Value{Kind: ValueKindLong}; return c }, ErrorUnsupported},
		{"comparison-nonfinite", func(s Storage, c []Instruction) []Instruction {
			s[1] = Value{Kind: ValueKindDouble, Double: math.Inf(1)}
			return c
		}, ErrorUnsupported},
		{"comparison-underflow", func(_ Storage, c []Instruction) []Instruction { return c[1:] }, ErrorEngineFailure},
		{"comparison-surplus", func(_ Storage, c []Instruction) []Instruction { return append(c, c[0]) }, ErrorEngineFailure},
		{"double-condition", func(_ Storage, c []Instruction) []Instruction { return c[:1] }, ErrorUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			slots := Storage{0: {Kind: ValueKindDouble, Double: 9}, 1: {Kind: ValueKindDouble, Double: 1}, 2: {Kind: ValueKindDouble, Double: 42}}
			condition := []Instruction{{Op: LoadDouble, Location: 0}, {Op: LoadDouble, Location: 1}, {Op: Compare, Type: "Double", Operator: ">"}}
			arm := []Instruction{{Op: AssignDouble, Location: 2, Value: []Instruction{{Op: LoadDouble, Location: 1}}}}
			got, err := Execute(t.Context(), []Instruction{{Op: If, Condition: tc.edit(slots, condition), Then: arm, Else: arm}}, slots, 20)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != tc.code || got.Used != 0 || got.Slots != nil || slots[2].Double != 42 {
				t.Fatalf("result=%+v error=%v target=%+v", got, err, slots[2])
			}
		})
	}
}

func TestDoubleIfVMOverflowAndEvaluationOrder(t *testing.T) {
	snapshot, err := source.NewSnapshot("if a > b then X* else Y*")
	if err != nil {
		t.Fatal(err)
	}
	thenStar, _ := snapshot.Span(15, 16)
	elseStar, _ := snapshot.Span(23, 24)
	cmp, _ := snapshot.Span(5, 6)
	load := func(slot Location) Instruction { return Instruction{Op: LoadDouble, Location: slot} }
	convert := Instruction{Op: Convert, From: "Double", To: "Double", Span: cmp}
	condition := []Instruction{load(0), convert, load(1), convert, {Op: Compare, Type: "Double", Operator: ">", Span: cmp}}
	copyArm := func(slot Location) []Instruction {
		return []Instruction{{Op: AssignDouble, Location: 2, Value: []Instruction{load(slot)}}}
	}
	productArm := func(slot Location, star source.Span) []Instruction {
		coerce := Instruction{Op: Convert, From: "Double", To: "Double", Span: star}
		return []Instruction{{Op: AssignDouble, Location: 2, Value: []Instruction{
			load(slot), coerce, load(slot), coerce, {Op: Multiply, Type: "Double", Span: star},
		}}}
	}
	max, half := math.MaxFloat64, math.Float64frombits(0x7fdfffffffffffff)
	for _, tc := range []struct {
		name       string
		a, b, want float64
		then, els  []Instruction
		star       source.Span
		ticks      uint64
	}{
		{"inactive-else-product", max, 1, 1, copyArm(1), productArm(0, elseStar), source.Span{}, 8},
		{"inactive-then-product", 1, max, 1, productArm(1, thenStar), copyArm(0), source.Span{}, 8},
		{"normal-else-product", 2, 3, 4, copyArm(1), productArm(0, elseStar), source.Span{}, 12},
		{"normal-then-product", 3, 2, 4, productArm(1, thenStar), copyArm(0), source.Span{}, 12},
		{"active-else-overflow", max, max, 0, copyArm(1), productArm(0, elseStar), elseStar, 12},
		{"active-then-overflow", max, half, 0, productArm(1, thenStar), copyArm(0), thenStar, 12},
		{"equal-two-products", max, max, 0, productArm(1, thenStar), productArm(0, elseStar), elseStar, 12},
		{"greater-two-products", max, half, 0, productArm(1, thenStar), productArm(0, elseStar), thenStar, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := []Instruction{{Op: If, Condition: condition, Then: tc.then, Else: tc.els}}
			perform := func(ctx context.Context, budget uint64) (Result, error, Storage) {
				slots := Storage{0: {Kind: ValueKindDouble, Double: tc.a}, 1: {Kind: ValueKindDouble, Double: tc.b}, 2: {Kind: ValueKindDouble, Double: 42}}
				got, err := Execute(ctx, code, slots, budget)
				return got, err, slots
			}
			got, err, slots := perform(t.Context(), tc.ticks)
			if !tc.star.HasLocation() {
				if err != nil || got.Used != tc.ticks || slots[2].Double != tc.want {
					t.Fatalf("result=%+v error=%v", got, err)
				}
				return
			}
			check := func(got Result, err error, slots Storage, code ErrorCode) {
				t.Helper()
				failure, ok := errors.AsType[*ExecutionError](err)
				if !ok || failure.Code != code || failure.Span != tc.star || got.Used != 0 || got.Slots != nil || slots[2].Double != 42 {
					t.Fatalf("expect %s at %v: result=%+v error=%v target=%+v", code, tc.star, got, err, slots[2])
				}
			}
			check(got, err, slots, ErrorOverflow)
			got, err, slots = perform(t.Context(), tc.ticks-1)
			check(got, err, slots, ErrorBudget)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			got, err, slots = perform(&cancelAfterErrCalls{Context: ctx, cancel: cancel, after: int(tc.ticks)}, tc.ticks-1)
			check(got, err, slots, ErrorCancelled)
		})
	}
}

func TestDoubleIfVMInactiveSubtraction(t *testing.T) {
	snapshot, err := source.NewSnapshot("If a > b Then subtract Else copy")
	if err != nil {
		t.Fatal(err)
	}
	operator, err := snapshot.Span(14, 22)
	if err != nil {
		t.Fatal(err)
	}
	convert := Instruction{Op: Convert, From: "Double", To: "Double"}
	condition := []Instruction{
		{Op: LoadDouble, Location: 0}, convert, {Op: LoadDouble, Location: 1}, convert,
		{Op: Compare, Type: "Double", Operator: ">"},
	}
	subtract := []Instruction{{Op: AssignDouble, Location: 2, Value: []Instruction{
		{Op: LoadDouble, Location: 0}, convert, {Op: LoadDouble, Location: 1}, convert,
		{Op: Subtract, Type: "Double", Span: operator},
	}}}
	copyArm := []Instruction{{Op: AssignDouble, Location: 2, Value: []Instruction{{Op: LoadDouble, Location: 1}}}}
	for _, tc := range []struct {
		name            string
		then, otherwise []Instruction
		a, b            float64
	}{
		{"inactive-then", subtract, copyArm, -math.MaxFloat64, math.MaxFloat64},
		{"inactive-else", copyArm, subtract, math.MaxFloat64, -math.MaxFloat64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := []Instruction{{Op: If, Condition: condition, Then: tc.then, Else: tc.otherwise}}
			slots := Storage{
				0: {Kind: ValueKindDouble, Double: tc.a},
				1: {Kind: ValueKindDouble, Double: tc.b},
				2: {Kind: ValueKindDouble, Double: 42},
			}
			got, err := Execute(t.Context(), code, slots, 8)
			if err != nil || got.Used != 8 || slots[2].Double != tc.b {
				t.Fatalf("inactive subtraction: result=%+v target=%+v error=%v", got, slots[2], err)
			}

			slots[0], slots[1] = slots[1], slots[0]
			slots[2] = Value{Kind: ValueKindDouble, Double: 42}
			got, err = Execute(t.Context(), code, slots, 12)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ErrorOverflow || failure.Span != operator || got.Used != 0 ||
				got.Slots != nil || slots[2].Double != 42 {
				t.Fatalf("selected subtraction: result=%+v target=%+v error=%v", got, slots[2], err)
			}
		})
	}
}
