package vm

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func roundedSubtotalVMProgram(src source.Snapshot) Procedure {
	p := totalVMProgram(src)
	round, _ := src.Span(18, 23)
	update := &p.Code[0].Body[0].Then[0]
	sum := update.Value
	edge := Instruction{Op: Convert, From: "Double", To: "Double"}
	update.Value = append(slices.Clone(sum[:4]),
		edge,
		Instruction{Op: LoadDouble, Location: 5, Type: "Double"},
		edge,
		Instruction{Op: Multiply, Type: "Double"},
		Instruction{Op: PushInteger, Integer: 2, Type: "Integer"},
		Instruction{Op: Convert, From: "Integer", To: "Long"},
		Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.RoundDoubleTwoPlaces, Span: round},
		edge,
		Instruction{Op: Add, Type: "Double"},
	)
	p.Code[1].Value = p.Code[1].Value[:1]
	return p
}

func TestRoundedVariantSubtotalVM(t *testing.T) {
	src, _ := source.NewSnapshot("IsNumeric CDbl ForRound")
	p := roundedSubtotalVMProgram(src)
	update := p.Code[0].Body[0].Then[0]
	rows := []struct {
		kind   ValueKind
		number int32
		double float64
		text   string
	}{
		{kind: ValueKindLong, number: 1},
		{kind: ValueKindString, text: "n/a"},
		{kind: ValueKindDouble, double: 1},
	}
	reads := 0
	array, err := NewVariantArray(t.Context(), 100, 1, len(rows), func(i int) (ValueKind, int32, float64, string) {
		reads++
		row := rows[i]
		return row.kind, row.number, row.double, row.text
	})
	if err != nil || reads != 2*len(rows) {
		t.Fatalf("intake callbacks = %d, %v", reads, err)
	}
	rows[0].number, rows[1].text, rows[2].double = 9, "100", 8
	run := func(ctx context.Context, p Procedure, budget uint64) (Result, error) {
		return ExecuteFunctionValues(ctx, map[uint32]Procedure{1: p}, 1, []Value{array, {Kind: ValueKindDouble, Double: 0.125}}, budget, 3)
	}
	got, err := run(t.Context(), p, 61)
	if err != nil || got.Value.Kind != ValueKindDouble || math.Float64bits(got.Value.Double) != 0x3fceb851eb851eb8 ||
		got.Used != 61 || reads != 2*len(rows) {
		t.Fatalf("settled owned snapshot = %+v, %v, callback calls %d", got, err, reads)
	}
	const intake = 6
	round := update.Value[10].Span
	for _, budget := range []uint64{27, 55} {
		_, err := run(t.Context(), p, budget)
		if budgetFailure := requireArrayError(t, err, ErrorBudget); budgetFailure.Span != round {
			t.Fatalf("budget %d failed at %v, want Round %v", budget, budgetFailure.Span, round)
		}
		ctx := &arrayCheckpointContext{Context: t.Context(), remaining: int(budget-intake) + 2}
		_, err = run(ctx, p, budget)
		if cancelled := requireArrayError(t, err, ErrorCancelled); cancelled.Span != round {
			t.Fatalf("budget %d cancelled at %v, want Round %v", budget, cancelled.Span, round)
		}
		t.Logf("budget %d and cancellation stopped at Round", budget)
	}
	numeric, err := NewVariantArray(t.Context(), 100, 1, 1, func(int) (ValueKind, int32, float64, string) {
		return ValueKindLong, 1, 0, ""
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Procedure, *Instruction){
		"wrong-counter":      func(_ *Procedure, update *Instruction) { update.Value[2].Value[0].Location = 4 },
		"bare-rate-term":     func(_ *Procedure, update *Instruction) { update.Value[0].Location = 5 },
		"rate-store":         func(_ *Procedure, update *Instruction) { update.Location = 5 },
		"result-read":        func(p *Procedure, update *Instruction) { update.Value[0].Location = p.Result },
		"wrong-id":           func(_ *Procedure, update *Instruction) { update.Value[10].Intrinsic = intrinsic.CDbl },
		"wrong-places":       func(_ *Procedure, update *Instruction) { update.Value[8].Integer = 3 },
		"missing-conversion": func(_ *Procedure, update *Instruction) { update.Value = slices.Delete(update.Value, 4, 5) },
		"wrong-conversion":   func(_ *Procedure, update *Instruction) { update.Value[9].To = "Double" },
		"round-without-add":  func(_ *Procedure, update *Instruction) { update.Value = update.Value[2:11] },
		"addition-in-factor": func(_ *Procedure, update *Instruction) { update.Value[7].Op = Add },
		"rounded-factor":     func(_ *Procedure, update *Instruction) { update.Value[12].Op = Multiply },
		"nested-round": func(_ *Procedure, update *Instruction) {
			update.Value = slices.Insert(update.Value, 11, slices.Clone(update.Value[8:11])...)
		},
		"unselected-branch": func(p *Procedure, update *Instruction) {
			br := &p.Code[0].Body[0]
			br.Else = []Instruction{*update}
			br.Else[0].Value = slices.Clone(update.Value)
			br.Else[0].Value[8].Integer = 3
		},
		"unselected-cycle": func(p *Procedure, _ *Instruction) { p.Code[0].Body[0].Else = p.Code },
		"out-of-loop": func(p *Procedure, update *Instruction) {
			copy := *update
			copy.Value = slices.Replace(slices.Clone(copy.Value), 2, 4, Instruction{Op: LoadDouble, Location: 3, Type: "Double"})
			p.Code = append([]Instruction{copy}, p.Code...)
		},
		"single-formal": func(p *Procedure, update *Instruction) {
			p.Parameters, p.ByRef = p.Parameters[:1], p.ByRef[:1]
			update.Value[5].Location = 3
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := roundedSubtotalVMProgram(src)
			mutate(&p, &p.Code[0].Body[0].Then[0])
			args := []Value{numeric}
			if len(p.Parameters) == 2 {
				args = append(args, Value{Kind: ValueKindDouble, Double: 0.125})
			}
			_, err := ExecuteFunctionValues(t.Context(), map[uint32]Procedure{1: p}, 1, args, 500, 3)
			requireArrayError(t, err, ErrorUnsupported)
		})
	}
}
