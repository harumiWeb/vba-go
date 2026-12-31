package vm

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func requireArrayError(t *testing.T, err error, code ErrorCode) *ExecutionError {
	t.Helper()
	got, ok := errors.AsType[*ExecutionError](err)
	if !ok || got.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
	return got
}

func TestExternalVariantArrayOwnsPayload(t *testing.T) {
	lower := int32(-1)
	payload := []struct {
		kind   ValueKind
		long   int32
		double float64
		text   string
	}{
		{kind: ValueKindLong, long: 10, double: math.NaN(), text: "\xff"},
		{kind: ValueKindString, text: "20"},
		{kind: ValueKindString, text: "x"},
		{kind: ValueKindDouble, double: 1.25},
		{kind: ValueKindString, text: "10"},
		{kind: ValueKindDouble, double: math.Copysign(0, -1)},
		{kind: ValueKindLong, long: math.MinInt32},
		{kind: ValueKindDouble, double: 1},
		{kind: ValueKindString, text: "あ😀"},
	}
	array, err := NewVariantArray(t.Context(), 50, lower, len(payload), func(i int) (ValueKind, int32, float64, string) {
		el := payload[i]
		return el.kind, el.long, el.double, el.text
	})
	if err != nil {
		t.Fatal(err)
	}
	lower = 99
	payload[0].long, payload[1].kind, payload[2].text, payload[3].double = 0, ValueKindNull, "lost", 0
	clear(payload)
	payload = nil
	want := []struct {
		kind  ValueKind
		long  int64
		bits  uint64
		units []uint16
	}{
		{kind: ValueKindLong, long: 10},
		{kind: ValueKindString, units: []uint16{0x32, 0x30}},
		{kind: ValueKindString, units: []uint16{0x78}},
		{kind: ValueKindDouble, bits: 0x3ff4000000000000},
		{kind: ValueKindString, units: []uint16{0x31, 0x30}},
		{kind: ValueKindDouble, bits: 0x8000000000000000},
		{kind: ValueKindLong, long: math.MinInt32},
		{kind: ValueKindDouble, bits: 0x3ff0000000000000},
		{kind: ValueKindString, units: []uint16{0x3042, 0xd83d, 0xde00}},
	}
	snapshot := array.Array.external
	for i, expected := range want {
		got, err := variantArrayElement(snapshot.lower, snapshot.values, Value{Kind: ValueKindLong, Number: int64(i) - 1}, source.Span{})
		if err != nil || got.Kind != expected.kind || got.Number != expected.long ||
			math.Float64bits(got.Double) != expected.bits || !slices.Equal(got.String, expected.units) {
			t.Fatalf("element %d = %+v, %v, want %+v", i, got, err, expected)
		}
	}
}

func externalVariantProcedure() Procedure {
	return Procedure{
		Parameters: []Location{1, 2}, ByRef: []bool{false, false}, Result: 0,
		Slots: Storage{0: {Kind: ValueKindLong}, 1: {Kind: ValueKindArray}, 2: {Kind: ValueKindLong}},
		Code: []Instruction{{Op: AssignLong, Location: 0, Type: "Long", Value: []Instruction{
			{Op: LoadArrayValueVariant, Location: 1, Value: []Instruction{{Op: LoadLong, Location: 2, Type: "Long"}}},
			{Op: CallIntrinsic, Intrinsic: intrinsic.VarType},
		}}},
	}
}

func TestExternalVariantArrayDirectVM(t *testing.T) {
	array, err := NewVariantArray(t.Context(), 5, math.MaxInt32-1, 2, func(i int) (ValueKind, int32, float64, string) {
		if i == 1 {
			return ValueKindDouble, 0, 1, ""
		}
		return ValueKindLong, 1, 0, ""
	})
	if err != nil {
		t.Fatal(err)
	}
	run := func(p Procedure, first Value, index int64, budget uint64) (Result, error) {
		return ExecuteFunctionValues(t.Context(), map[uint32]Procedure{1: p}, 1, []Value{first, {Kind: ValueKindLong, Number: index}}, budget, 3)
	}
	p := externalVariantProcedure()
	got, err := run(p, array, math.MaxInt32, 6)
	if err != nil || got.Used != 6 || got.Value.Kind != ValueKindLong || got.Value.Number != 5 {
		t.Fatalf("direct read = %+v / %v", got, err)
	}
	_, err = run(p, array, math.MinInt32, 10)
	requireArrayError(t, err, ErrorSubscriptOutOfRange)
	_, err = run(p, array, math.MaxInt32, 5)
	requireArrayError(t, err, ErrorBudget)
	_, err = run(p, array, math.MaxInt32+1, 10)
	requireArrayError(t, err, ErrorInvalidInput)
	for _, first := range []Value{
		{Kind: ValueKindArray},
		{Kind: ValueKindArray, Array: &ArrayValue{Values: []Value{{Kind: ValueKindLong}}}},
		{Kind: ValueKindArray, Array: &ArrayValue{Values: []Value{{Kind: ValueKindString}}}},
		{Kind: ValueKindArray, Array: &ArrayValue{external: array.Array.external, Values: []Value{}}},
	} {
		_, err := run(p, first, math.MaxInt32, 10)
		requireArrayError(t, err, ErrorInvalidInput)
	}
	for name, mutate := range map[string]func(*Procedure){
		"reverse":           func(p *Procedure) { slices.Reverse(p.Parameters) },
		"alias":             func(p *Procedure) { p.Parameters[1] = p.Result },
		"byref":             func(p *Procedure) { p.ByRef[0] = true },
		"string-result":     func(p *Procedure) { p.Slots[p.Result] = Value{Kind: ValueKindString} },
		"prototype-payload": func(p *Procedure) { p.Slots[p.Parameters[0]] = array },
		"old-read":          func(p *Procedure) { p.Code[0].Value[0].Op = LoadArrayValueString },
		"write":             func(p *Procedure) { p.Code[0].Op = AssignVariant; p.Code[0].Location = p.Parameters[0] },
		"hidden-call":       func(p *Procedure) { p.Code[0].Else = []Instruction{{Op: CallFunction}} },
	} {
		t.Run(name, func(t *testing.T) {
			p := externalVariantProcedure()
			mutate(&p)
			_, err := run(p, array, math.MaxInt32, 10)
			requireArrayError(t, err, ErrorUnsupported)
		})
	}
	runner := interpreter{ctx: t.Context(), budget: 10, maxDepth: 3, procedures: map[uint32]Procedure{1: p}}
	_, err = runner.call(1, []Value{array, {Kind: ValueKindLong}}, []uint32{0, 1}, source.Span{}, 1)
	requireArrayError(t, err, ErrorUnsupported)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ExecuteFunctionValues(ctx, runner.procedures, 1, []Value{array, {Kind: ValueKindLong}}, 1, 3)
	requireArrayError(t, err, ErrorCancelled)

	for _, code := range [][]Instruction{
		{{Op: AssignVariant, Location: 1, Value: []Instruction{{Op: PushLong, Integer: 1}}}},
		{{Op: AssignLong, Location: 0, Type: "Long", Value: []Instruction{{Op: LoadVariant, Location: 1}}}},
		{{Op: AssignLong, Location: 0, Type: "Long", Value: []Instruction{{Op: LoadArrayValueVariant, Location: 1}}}},
		{{Op: AssignLong, Location: 0, Type: "Long", Value: []Instruction{{Op: ArrayValueBound, Location: 1, Intrinsic: intrinsic.LBound}}}},
	} {
		_, err := Execute(t.Context(), code, Storage{0: {Kind: ValueKindLong}, 1: array}, 10)
		requireArrayError(t, err, ErrorUnsupported)
	}
}

type arrayCheckpointContext struct {
	context.Context
	remaining int
}

func (c *arrayCheckpointContext) Err() error {
	c.remaining--
	if c.remaining == 0 {
		return context.Canceled
	}
	return nil
}

func TestExternalVariantArrayIntakeRejectsInvalidSecondPass(t *testing.T) {
	calls := 0
	_, err := NewVariantArray(t.Context(), 1000, 0, 1, func(int) (ValueKind, int32, float64, string) {
		calls++
		if calls == 1 {
			return ValueKindLong, 1, 0, ""
		}
		return ValueKindDouble, 0, math.NaN(), ""
	})
	requireArrayError(t, err, ErrorInvalidInput)
	ctx := &arrayCheckpointContext{Context: t.Context(), remaining: 4}
	_, err = NewVariantArray(ctx, 10000, 0, 1, func(int) (ValueKind, int32, float64, string) {
		return ValueKindString, 0, 0, strings.Repeat("あ", 1000)
	})
	requireArrayError(t, err, ErrorCancelled)
	for _, kind := range []ValueKind{ValueKindInteger, ValueKindUnknown, ValueKindEmpty, ValueKindNull, ValueKindBoolean, ValueKindArray} {
		_, err := NewVariantArray(t.Context(), 100, math.MinInt32, 1, func(int) (ValueKind, int32, float64, string) {
			return kind, 0, 0, ""
		})
		requireArrayError(t, err, ErrorInvalidInput)
	}
}

func TestExternalVariantArrayAmountDirectVM(t *testing.T) {
	const lower = -4
	text := strings.Repeat("0", 4096)
	const codeTicks = 4
	ctx := t.Context()
	array, err := NewVariantArray(ctx, 10000, lower, 1, func(int) (ValueKind, int32, float64, string) {
		return ValueKindString, 0, 0, text
	})
	if err != nil {
		t.Fatal(err)
	}
	text = "x"
	src, err := source.NewSnapshot("CDbl(prices(i))")
	if err != nil {
		t.Fatal(err)
	}
	call, _ := src.Span(0, len(src.Text()))
	procedure := func() Procedure {
		p := externalVariantProcedure()
		p.Slots[p.Result] = Value{Kind: ValueKindDouble}
		store := &p.Code[0]
		store.Op, store.Type = AssignDouble, "Double"
		store.Value[1] = Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.CDbl, Span: call}
		return p
	}
	run := func(ctx context.Context, p Procedure, budget uint64) (Result, error) {
		return ExecuteFunctionValues(ctx, map[uint32]Procedure{1: p}, 1, []Value{array, {Kind: ValueKindLong, Number: lower}}, budget, 3)
	}
	const intake = 1 + 4096
	const fullBudget = intake + codeTicks + 4096
	got, err := run(ctx, procedure(), fullBudget)
	if err != nil || got.Value.Kind != ValueKindDouble || math.Float64bits(got.Value.Double) != 0 || got.Used != fullBudget {
		t.Fatalf("direct amount = %+v / %v", got, err)
	}
	for name, mutate := range map[string]func(*Procedure){
		"return-slot":            func(p *Procedure) { p.Slots[p.Result] = Value{Kind: ValueKindLong} },
		"store-op":               func(p *Procedure) { p.Code[0].Op = AssignLong },
		"store-type":             func(p *Procedure) { p.Code[0].Type = "Long" },
		"intrinsic":              func(p *Procedure) { p.Code[0].Value[1].Intrinsic = intrinsic.VarType },
		"other-double-intrinsic": func(p *Procedure) { p.Code[0].Value[1].Intrinsic = intrinsic.RoundDoubleTwoPlaces },
	} {
		t.Run(name, func(t *testing.T) {
			p := procedure()
			mutate(&p)
			_, err := run(ctx, p, fullBudget)
			requireArrayError(t, err, ErrorUnsupported)
		})
	}
	old := externalVariantProcedure()
	old.Code[0].Value[1].Intrinsic = intrinsic.CDbl
	_, err = run(ctx, old, fullBudget)
	requireArrayError(t, err, ErrorUnsupported)

	// After frame entry and the four instructions, the third conversion
	// checkpoint observes cancellation and budget exhaustion together.
	const boundary = intake + codeTicks + 2
	_, err = run(ctx, procedure(), boundary)
	if got := requireArrayError(t, err, ErrorBudget); got.Span != call {
		t.Fatalf("budget span = %v, want %v", got.Span, call)
	}
	checkpoint := &arrayCheckpointContext{Context: ctx, remaining: 8}
	_, err = run(checkpoint, procedure(), boundary)
	if got := requireArrayError(t, err, ErrorCancelled); got.Span != call {
		t.Fatalf("cancellation span = %v, want %v", got.Span, call)
	}
}
