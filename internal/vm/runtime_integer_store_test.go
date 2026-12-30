package vm

import (
	"context"
	"errors"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

func completedIntegerProcedure(t *testing.T) Procedure {
	t.Helper()
	src, err := source.NewSnapshot("local = 10 + 2\nresult = local\n")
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
	op, rhs := span(11, 12), span(8, 14)
	identity := Instruction{Op: Convert, From: "Integer", To: "Integer", Span: op}
	return Procedure{
		Parameters: []Location{0, 1}, Result: 2,
		Slots: Storage{0: {Kind: ValueKindDouble}, 1: {Kind: ValueKindDouble}, 2: {Kind: ValueKindDouble}, 3: {Kind: ValueKindDouble}},
		Code: []Instruction{
			{Op: AssignDouble, Type: "Double", Location: 3, Span: span(0, 14), ValueSpan: rhs, Value: []Instruction{
				{Op: PushInteger, Type: "Integer", Integer: 10, Span: span(8, 10)},
				identity,
				{Op: PushInteger, Type: "Integer", Integer: 2, Span: span(13, 14)},
				identity,
				{Op: Add, Type: "Integer", Span: op},
				{Op: Convert, From: "Integer", To: "Double", Span: rhs},
			}},
			{Op: AssignDouble, Type: "Double", Location: 2, Span: span(15, 29), ValueSpan: span(24, 29), Value: []Instruction{
				{Op: LoadDouble, Type: "Double", Location: 3, Span: span(24, 29)},
			}},
		},
	}
}

func TestCompletedIntegerStoreFrame(t *testing.T) {
	args := []Value{{Kind: ValueKindDouble}, {Kind: ValueKindDouble}}
	for _, tc := range []struct {
		name   string
		change func(*Procedure)
	}{
		{"valid", nil},
		{"missing-conversion", func(p *Procedure) { p.Code[0].Value = p.Code[0].Value[:5] }},
		{"repeated-conversion", func(p *Procedure) { p.Code[0].Value = append(p.Code[0].Value, p.Code[0].Value[5]) }},
		{"reverse-conversion", func(p *Procedure) { p.Code[0].Value[5].From, p.Code[0].Value[5].To = "Double", "Integer" }},
		{"conversion-position", func(p *Procedure) { p.Code[0].Value[5].Span = p.Code[0].Value[4].Span }},
		{"early-widening", func(p *Procedure) { p.Code[0].Value[1].To = "Double" }},
		{"bare-value", func(p *Procedure) { p.Code[0].Value = []Instruction{p.Code[0].Value[0], p.Code[0].Value[5]} }},
		{"stack-order", func(p *Procedure) { p.Code[0].Value[0], p.Code[0].Value[4] = p.Code[0].Value[4], p.Code[0].Value[0] }},
		{"wrong-destination", func(p *Procedure) { p.Code[0].Location = p.Result }},
		{"wrong-slot-type", func(p *Procedure) { p.Slots[3] = Value{Kind: ValueKindLong} }},
		{"uninitialized-read", func(p *Procedure) { p.Code[0], p.Code[1] = p.Code[1], p.Code[0] }},
		{"aliased-formal", func(p *Procedure) { p.Parameters[1] = p.Parameters[0] }},
		{"result-only-frame", func(p *Procedure) {
			p.Code = p.Code[:1]
			p.Code[0].Location = p.Result
			delete(p.Slots, 3)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := completedIntegerProcedure(t)
			if tc.change != nil {
				tc.change(&p)
			}
			got, err := ExecuteFunctionValues(t.Context(), map[uint32]Procedure{1: p}, 1, args, 9, 10)
			if tc.change == nil {
				if err != nil || got.Value.Kind != ValueKindDouble || got.Value.Double != 12 || got.Used != 9 {
					t.Fatalf("got %+v, %v; expected Double 12 at 9 ticks", got, err)
				}
			} else if failure, ok := errors.AsType[*ExecutionError](err); !ok || failure.Code != ErrorUnsupported || got.Value.Kind != ValueKindUnknown {
				t.Fatalf("got %+v, %v; expected rejection", got, err)
			}
		})
	}
}

type cancelBeforeStore struct {
	context.Context
	runner *interpreter
}

func (c cancelBeforeStore) Err() error {
	if c.runner.used == 6 {
		return context.Canceled
	}
	return nil
}

func TestCompletedIntegerStoreFailureDoesNotWrite(t *testing.T) {
	for _, tc := range []struct {
		code  ErrorCode
		first int64
	}{
		{ErrorBudget, 10},
		{ErrorCancelled, 10},
		{ErrorOverflow, 32767},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			p := completedIntegerProcedure(t)
			p.Code[0].Value[0].Integer = tc.first
			if !validDoubleLocalFrame(p) {
				t.Fatal("the closed Double local frame must pass validation")
			}
			p.Slots[3] = Value{Kind: ValueKindDouble, Double: 41}
			p.Slots[2] = Value{Kind: ValueKindDouble, Double: 42}
			runner := interpreter{ctx: t.Context(), budget: 6, slots: p.Slots, cells: makeCells(p.Slots),
				hasResult: true, result: 2, doubleLocalFrame: true}
			if tc.code == ErrorCancelled {
				runner.ctx = cancelBeforeStore{Context: t.Context(), runner: &runner}
			}
			_, err := runner.execute(p.Code)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != tc.code || runner.used != 6 {
				t.Fatalf("used %d, error %v; expected %s at six charged steps", runner.used, err, tc.code)
			}
			span := p.Code[0].ValueSpan
			if tc.code == ErrorOverflow {
				span = p.Code[0].Value[4].Span
			}
			local, localOK := runner.readSlot(3)
			result, resultOK := runner.readSlot(2)
			if !localOK || !resultOK || local.Double != 41 || result.Double != 42 || failure.Span != span || runner.resultSpan.HasLocation() {
				t.Fatalf("failed assignment changed local or result: %+v %+v, error %v", local, result, err)
			}
		})
	}
}
