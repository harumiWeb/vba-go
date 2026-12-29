package vm

import (
	"math"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func totalVMProgram(src source.Snapshot) Procedure {
	p := subtotalVMProgram(src)
	p.Parameters = append(p.Parameters, 5)
	p.ByRef = append(p.ByRef, false)
	p.Slots[5] = Value{Kind: ValueKindDouble}
	round, _ := src.Span(18, 23)
	p.Code[1].Value = []Instruction{
		{Op: LoadDouble, Location: 3, Type: "Double"},
		{Op: Convert, From: "Double", To: "Double"},
		{Op: LoadDouble, Location: 5, Type: "Double"},
		{Op: Convert, From: "Double", To: "Double"},
		{Op: Add, Type: "Double"},
		{Op: PushInteger, Type: "Integer", Integer: 2},
		{Op: Convert, From: "Integer", To: "Long"},
		{Op: CallIntrinsic, Intrinsic: intrinsic.RoundDoubleTwoPlaces, Span: round},
	}
	return p
}

func TestExternalVariantTotalDirectVM(t *testing.T) {
	src, _ := source.NewSnapshot("IsNumeric CDbl ForRound")
	lower, amount, reads := int32(-7), 0.125, 0
	array, err := NewVariantArray(t.Context(), 100, lower, 1, func(int) (ValueKind, int32, float64, string) {
		reads++
		return ValueKindDouble, 0, amount, ""
	})
	if err != nil {
		t.Fatal(err)
	}
	lower, amount = 90, 8
	if array.Array.external.lower == lower || reads != 2 {
		t.Fatal("snapshot did not capture the original bound with one validation pass and one ownership pass")
	}
	rate := Value{Kind: ValueKindDouble, Double: 0.25}
	run := func(p Procedure, rate Value, budget uint64) (Result, error) {
		return ExecuteFunctionValues(t.Context(), map[uint32]Procedure{1: p}, 1, []Value{array, rate}, budget, 3)
	}
	p := totalVMProgram(src)
	got, err := run(p, rate, 28)
	if err != nil || got.Value.Double != 0.38 || got.Used != 28 || reads != 2 {
		t.Fatalf("VM total = %+v, %v", got, err)
	}
	round := p.Code[1].Value[7].Span
	_, err = run(p, rate, 27)
	if failure := requireArrayError(t, err, ErrorBudget); failure.Span != round {
		t.Fatalf("budget span = %v, want %v", failure.Span, round)
	}
	ctx := &arrayCheckpointContext{Context: t.Context(), remaining: 28}
	_, err = ExecuteFunctionValues(ctx, map[uint32]Procedure{1: p}, 1, []Value{array, rate}, 27, 3)
	if failure := requireArrayError(t, err, ErrorCancelled); failure.Span != round {
		t.Fatalf("cancellation span = %v, want %v", failure.Span, round)
	}
	subtraction := totalVMProgram(src)
	subtraction.Code[1].Value[4].Op = Subtract
	got, err = run(subtraction, rate, 28)
	if err != nil || got.Value.Kind != ValueKindDouble || got.Value.Double != -0.12 || got.Used != 28 {
		t.Fatalf("VM subtraction = %+v, %v", got, err)
	}
	for name, change := range map[string]func(*Procedure){
		"alias":                   func(p *Procedure) { p.Parameters[1] = p.Result },
		"byref":                   func(p *Procedure) { p.ByRef[1] = true },
		"negative-zero-prototype": func(p *Procedure) { p.Slots[5] = Value{Kind: ValueKindDouble, Double: math.Copysign(0, -1)} },
		"rate-as-index":           func(p *Procedure) { p.Code[0].Body[0].Condition[0].Value[0].Location = 5 },
		"rate-store":              func(p *Procedure) { p.Code[0].Body[0].Then[0].Location = 5 },
		"rate-in-update":          func(p *Procedure) { p.Code[0].Body[0].Then[0].Value[0].Location = 5 },
		"result-read":             func(p *Procedure) { p.Code[1].Value[0].Location = p.Result },
		"wrong-conversion":        func(p *Procedure) { p.Code[1].Value[1].From = "Integer" },
		"wrong-digits":            func(p *Procedure) { p.Code[1].Value[5].Integer = 3 },
		"wrong-op":                func(p *Procedure) { p.Code[1].Value[4].Op = Compare },
		"wrong-subtraction-type":  func(p *Procedure) { p.Code[1].Value[4].Op, p.Code[1].Value[4].Type = Subtract, "Integer" },
		"wrong-subtraction-conversion": func(p *Procedure) {
			p.Code[1].Value[4].Op = Subtract
			p.Code[1].Value[3].From = "Integer"
		},
		"subtraction-in-update": func(p *Procedure) {
			value := p.Code[0].Body[0].Then[0].Value
			value[len(value)-1].Op = Subtract
		},
		"premature-integer-widening": func(p *Procedure) {
			for _, i := range []int{0, 2} {
				p.Code[1].Value[i] = Instruction{Op: PushInteger, Type: "Integer", Integer: 32767}
				p.Code[1].Value[i+1].From = "Integer"
			}
		},
		"reround": func(p *Procedure) {
			value := p.Code[1].Value
			p.Code[1].Value = append(value, value[5:]...)
		},
		"unselected-cycle": func(p *Procedure) { p.Code[0].Body[0].Else = p.Code },
	} {
		t.Run(name, func(t *testing.T) {
			p := totalVMProgram(src)
			change(&p)
			_, err := run(p, rate, 100)
			requireArrayError(t, err, ErrorUnsupported)
		})
	}
	_, err = run(p, Value{Kind: ValueKindDouble, Double: math.Inf(1)}, 100)
	requireArrayError(t, err, ErrorInvalidInput)
	runner := interpreter{ctx: t.Context(), budget: 100, maxDepth: 3, procedures: map[uint32]Procedure{1: p}}
	_, err = runner.call(1, []Value{array, rate}, []uint32{0, 1}, source.Span{}, 1)
	requireArrayError(t, err, ErrorUnsupported)
}
