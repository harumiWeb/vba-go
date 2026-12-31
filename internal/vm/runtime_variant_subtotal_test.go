package vm

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func subtotalVMProgram(src source.Snapshot) Procedure {
	predicate, _ := src.Span(0, 9)
	conversion, _ := src.Span(10, 14)
	loop, _ := src.Span(0, len(src.Text()))
	element := func() Instruction {
		return Instruction{Op: LoadArrayValueVariant, Location: 1, Value: []Instruction{{Op: LoadLong, Location: 2, Type: "Long"}}}
	}
	return Procedure{
		Parameters: []Location{1}, ByRef: []bool{false}, Result: 0,
		Slots: Storage{0: {Kind: ValueKindDouble}, 1: {Kind: ValueKindArray}, 2: {Kind: ValueKindLong}, 3: {Kind: ValueKindDouble}, 4: {Kind: ValueKindLong}},
		Code: []Instruction{
			{Op: For, Counter: 2, Span: loop,
				Start: []Instruction{{Op: ArrayValueBound, Location: 1, Intrinsic: intrinsic.LBound}},
				End:   []Instruction{{Op: ArrayValueBound, Location: 1, Intrinsic: intrinsic.UBound, ArrayBoundUpper: true}},
				Step:  []Instruction{{Op: PushInteger, Integer: 1, Type: "Integer"}},
				Body: []Instruction{{Op: If,
					Condition: []Instruction{element(), {Op: CallIntrinsic, Intrinsic: intrinsic.IsNumeric, Span: predicate}},
					Then: []Instruction{{Op: AssignDouble, Location: 3, Type: "Double", Value: []Instruction{
						{Op: LoadDouble, Location: 3, Type: "Double"},
						{Op: Convert, From: "Double", To: "Double"},
						element(), {Op: CallIntrinsic, Intrinsic: intrinsic.CDbl, Span: conversion},
						{Op: Convert, From: "Double", To: "Double"},
						{Op: Add, Type: "Double"},
					}}},
				}},
			},
			{Op: AssignDouble, Location: 0, Type: "Double", Value: []Instruction{{Op: LoadDouble, Location: 3, Type: "Double"}}},
		},
	}
}

func TestExternalVariantSubtotalDirectVM(t *testing.T) {
	src, _ := source.NewSnapshot("IsNumeric CDbl For")
	array, err := NewVariantArray(t.Context(), 99, -1, 1, func(int) (ValueKind, int32, float64, string) {
		return ValueKindLong, 7, 0, ""
	})
	if err != nil {
		t.Fatal(err)
	}
	run := func(p Procedure, first Value) (Result, error) {
		return ExecuteFunctionValues(t.Context(), map[uint32]Procedure{1: p}, 1, []Value{first}, 100, 3)
	}
	p := subtotalVMProgram(src)
	got, err := run(p, array)
	if err != nil || got.Value.Kind != ValueKindDouble || got.Value.Double != 7 || got.Used != 21 {
		t.Fatalf("result = %+v, %v", got, err)
	}
	for name, mutate := range map[string]func(*Procedure){
		"alias":                   func(p *Procedure) { p.Result = p.Parameters[0] },
		"byref":                   func(p *Procedure) { p.ByRef[0] = true },
		"negative-zero-prototype": func(p *Procedure) { p.Slots[3] = Value{Kind: ValueKindDouble, Double: math.Copysign(0, -1)} },
		"bound-metadata":          func(p *Procedure) { p.Code[0].End[0].ArrayBoundUpper = false },
		"other-index":             func(p *Procedure) { p.Code[0].Body[0].Condition[0].Value[0].Location = 4 },
		"wrong-store":             func(p *Procedure) { p.Code[0].Body[0].Then[0].Location = 1 },
		"false-intrinsic":         func(p *Procedure) { p.Code[0].Body[0].Condition[1].Intrinsic = intrinsic.VarType },
		"unused-child":            func(p *Procedure) { p.Code[0].Body[0].Condition[1].Then = p.Code },
		"unselected-cycle":        func(p *Procedure) { p.Code[0].Body[0].Else = p.Code },
	} {
		t.Run(name, func(t *testing.T) {
			p := subtotalVMProgram(src)
			mutate(&p)
			_, err := run(p, array)
			requireArrayError(t, err, ErrorUnsupported)
		})
	}
	runner := interpreter{ctx: t.Context(), budget: 100, maxDepth: 3, procedures: map[uint32]Procedure{1: p}}
	_, err = runner.call(1, []Value{array}, []uint32{0}, source.Span{}, 1)
	requireArrayError(t, err, ErrorUnsupported)
	array.Array.external.lower = math.MaxInt32
	array.Array.external.values = append(array.Array.external.values, Value{Kind: ValueKindLong})
	_, err = run(p, array)
	requireArrayError(t, err, ErrorEngineFailure)
}

func TestExternalVariantSubtotalSnapshotAndCancellation(t *testing.T) {
	src, _ := source.NewSnapshot("IsNumeric CDbl For")
	p := subtotalVMProgram(src)
	const units = 4096
	lower, text := int32(-11), strings.Repeat("0", units-1)+"7"
	array, err := NewVariantArray(t.Context(), 100000, lower, 1, func(int) (ValueKind, int32, float64, string) {
		return ValueKindString, 0, 0, text
	})
	if err != nil {
		t.Fatal(err)
	}
	lower, text = 90, "x"
	if array.Array.external.lower == lower {
		t.Fatal("array lower bound aliases the caller")
	}
	run := func(ctx context.Context, budget uint64) (Result, error) {
		return ExecuteFunctionValues(ctx, map[uint32]Procedure{1: p}, 1, []Value{array}, budget, 3)
	}
	const intake = 1 + units
	const fullBudget = 21 + 3*units
	got, err := run(t.Context(), fullBudget)
	if err != nil || got.Value.Double != 7 || got.Used != fullBudget {
		t.Fatalf("subtotal = %+v, %v", got, err)
	}
	tests := []struct {
		name  string
		spent uint64
		span  source.Span
	}{
		{"loop", 4, p.Code[0].Span},
		{"predicate-string", 9 + 2, p.Code[0].Body[0].Condition[1].Span},
		{"conversion-string", 9 + units + 6 + 2, p.Code[0].Body[0].Then[0].Value[3].Span},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := run(t.Context(), intake+tc.spent)
			if got := requireArrayError(t, err, ErrorBudget); got.Span != tc.span {
				t.Fatalf("budget span = %v, want %v", got.Span, tc.span)
			}
			checkpoint := &arrayCheckpointContext{Context: t.Context(), remaining: int(tc.spent) + 2}
			_, err = run(checkpoint, intake+tc.spent)
			if got := requireArrayError(t, err, ErrorCancelled); got.Span != tc.span {
				t.Fatalf("cancellation span = %v, want %v", got.Span, tc.span)
			}
		})
	}
}
