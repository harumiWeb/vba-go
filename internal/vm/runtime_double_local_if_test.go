package vm

import (
	"errors"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

func doubleLocalIfProgram(t *testing.T) Procedure {
	t.Helper()
	src, err := source.NewSnapshot("c=a+a\nIf c>b Then\n  f=b\nElse\n  f=c\nEnd If\n")
	if err != nil {
		t.Fatal(err)
	}
	span := func(start, end int) source.Span {
		t.Helper()
		s, err := src.Span(start, end)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	load := func(slot Location, start int) Instruction {
		return Instruction{Op: LoadDouble, Type: "Double", Location: slot, Span: span(start, start+1)}
	}
	convert := func(start int) Instruction {
		return Instruction{Op: Convert, From: "Double", To: "Double", Span: span(start, start+1)}
	}
	store := func(slot Location, value []Instruction, stmt, expr source.Span) Instruction {
		return Instruction{Op: AssignDouble, Type: "Double", Location: slot, Value: value, Span: stmt, ValueSpan: expr}
	}
	code := []Instruction{
		store(3, []Instruction{load(0, 2), convert(3), load(0, 4), convert(3),
			{Op: Add, Type: "Double", Span: span(3, 4)}}, span(0, 5), span(2, 5)),
		{Op: If, Span: span(6, 41), Condition: []Instruction{
			load(3, 9), convert(10), load(1, 11), convert(10), {Op: Compare, Operator: ">", Type: "Double", Span: span(10, 11)},
		}, Then: []Instruction{store(2, []Instruction{load(1, 22)}, span(20, 23), span(22, 23))},
			Else: []Instruction{store(2, []Instruction{load(3, 33)}, span(31, 34), span(33, 34))}},
	}
	return Procedure{Parameters: []Location{0, 1}, Result: 2, Slots: Storage{
		0: {Kind: ValueKindDouble}, 1: {Kind: ValueKindDouble}, 2: {Kind: ValueKindDouble}, 3: {Kind: ValueKindDouble},
	}, Code: code}
}

func TestDoubleLocalIfFrame(t *testing.T) {
	for _, tc := range []struct {
		name         string
		amount, want float64
		arm          int
	}{
		{"then", 9, 12, 0}, {"else", 4, 8, 1}, {"equality", 6, 12, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := doubleLocalIfProgram(t)
			args := []Value{{Kind: ValueKindDouble, Double: tc.amount}, {Kind: ValueKindDouble, Double: 12}}
			procedures := map[uint32]Procedure{1: p}
			result, err := ExecuteFunctionValues(t.Context(), procedures, 1, args, 14, 128)
			if err != nil || result.Used != 14 || result.Value.Kind != ValueKindDouble || result.Value.Double != tc.want {
				t.Fatalf("result=%+v error=%v", result, err)
			}
			_, err = ExecuteFunctionValues(t.Context(), procedures, 1, args, 12, 128)
			failure, ok := errors.AsType[*ExecutionError](err)
			branch := &p.Code[1]
			arms := [2]*[]Instruction{&branch.Then, &branch.Else}
			if !ok || failure.Code != ErrorBudget || failure.Span != (*arms[tc.arm])[0].Span {
				t.Fatalf("wrong selected arm: %v", err)
			}

			// A standalone VM control has an extra store in the inactive arm.
			// The entry validator still requires exactly one store per arm.
			inactive := arms[1-tc.arm]
			*inactive = append(*inactive, (*inactive)[0])
			if validDoubleLocalIfFrame(p) {
				t.Fatal("entry accepted an extra arm store")
			}
			p.Slots[0], p.Slots[1] = args[0], args[1]
			standalone, err := Execute(t.Context(), p.Code, p.Slots, 14)
			if err != nil || standalone.Used != 14 || p.Slots[2].Double != tc.want {
				t.Fatalf("inactive arm consumed instructions: result=%+v error=%v", standalone, err)
			}
		})
	}
}

func TestDoubleLocalIfFrameRejectsMismatches(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Procedure)
	}{
		{"uninitialized-load", func(p *Procedure) { p.Code[0].Value[0].Location = 3 }},
		{"aliased-slot", func(p *Procedure) { p.Code[0].Location = p.Result }},
		{"extra-slot", func(p *Procedure) { p.Slots[4] = Value{Kind: ValueKindDouble} }},
		{"wrong-slot-type", func(p *Procedure) { p.Slots[3] = Value{Kind: ValueKindLong} }},
		{"byref", func(p *Procedure) { p.ByRef = []bool{true, false} }},
		{"condition-kind", func(p *Procedure) { p.Code[1].Condition[4].Operator = "<" }},
		{"condition-order", func(p *Procedure) {
			c := p.Code[1].Condition
			c[0], c[2] = c[2], c[0]
		}},
		{"conversion", func(p *Procedure) { p.Code[0].Value[3].To = "Long" }},
		{"missing-arm", func(p *Procedure) { p.Code[1].Else = nil }},
		{"same-arm-name", func(p *Procedure) { p.Code[1].Else[0].Value[0].Location = 1 }},
		{"foreign-site", func(p *Procedure) {
			original := p.Code[0].Value[0].Span
			foreign, _ := source.NewSnapshot(original.Source().Text())
			start, end := original.Bounds()
			p.Code[0].Value[0].Span, _ = foreign.Span(start, end)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := doubleLocalIfProgram(t)
			tc.edit(&p)
			if validDoubleLocalIfFrame(p) {
				t.Fatal("invalid bytecode matched the frame")
			}
			args := []Value{{Kind: ValueKindDouble, Double: 9}, {Kind: ValueKindDouble, Double: 12}}
			result, err := ExecuteFunctionValues(t.Context(), map[uint32]Procedure{1: p}, 1, args, 14, 128)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ErrorUnsupported || result.Used != 0 || result.Slots != nil {
				t.Fatalf("invalid frame executed: result=%+v error=%v", result, err)
			}
		})
	}
}
