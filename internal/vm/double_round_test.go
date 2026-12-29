package vm

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
)

func TestDoubleRoundBytecode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Procedure, *[]Instruction)
		want   ErrorCode
	}{
		{name: "valid"},
		{name: "missing", mutate: func(_ *Procedure, code *[]Instruction) { *code = (*code)[1:] }, want: ErrorUnsupported},
		{name: "unknown-id", mutate: func(_ *Procedure, code *[]Instruction) { (*code)[2].Intrinsic = 255 }, want: ErrorUnsupported},
		{name: "integer-precision", mutate: func(_ *Procedure, code *[]Instruction) { (*code)[1].Op = PushInteger }, want: ErrorUnsupported},
		{name: "wrong-precision", mutate: func(_ *Procedure, code *[]Instruction) { (*code)[1].Integer = 3 }, want: ErrorUnsupported},
		{name: "wrong-operand-kind", mutate: func(_ *Procedure, code *[]Instruction) { (*code)[0] = Instruction{Op: PushLong, Integer: 1} }, want: ErrorUnsupported},
		{name: "extra-storage", mutate: func(p *Procedure, _ *[]Instruction) {
			p.Slots[3] = Value{Kind: ValueKindDouble}
		}, want: ErrorUnsupported},
		{name: "duplicate-parameter", mutate: func(p *Procedure, _ *[]Instruction) { p.Parameters[1] = p.Parameters[0] }, want: ErrorUnsupported},
		{name: "byref", mutate: func(p *Procedure, _ *[]Instruction) { p.ByRef = []bool{true, false} }, want: ErrorUnsupported},
		{name: "result-is-formal", mutate: func(p *Procedure, _ *[]Instruction) { p.Result = p.Parameters[0] }, want: ErrorUnsupported},
		{name: "wrong-store", mutate: func(p *Procedure, _ *[]Instruction) { p.Code[0].Op = AssignLong }, want: ErrorUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expression := []Instruction{
				{Op: LoadDouble, Location: 0},
				{Op: PushLong, Integer: 2},
				{Op: CallIntrinsic, Intrinsic: intrinsic.RoundDoubleTwoPlaces},
			}
			p := Procedure{
				Slots:      Storage{0: {Kind: ValueKindDouble}, 1: {Kind: ValueKindDouble}, 2: {Kind: ValueKindDouble}},
				Parameters: []Location{0, 1}, Result: 2,
				Code: []Instruction{{Op: AssignDouble, Location: 2}},
			}
			if tc.mutate != nil {
				tc.mutate(&p, &expression)
			}
			p.Code[0].Value = expression
			args := []Value{{Kind: ValueKindDouble, Double: 10.125}, {Kind: ValueKindDouble}}
			got, err := ExecuteFunctionValues(t.Context(), map[uint32]Procedure{1: p}, 1, args, 4, 10)
			if tc.want == "" {
				if err != nil || got.Value.Kind != ValueKindDouble || got.Value.Double != 10.12 || got.Used != 4 {
					t.Fatalf("valid Round bytecode: %+v, %v", got, err)
				}
				return
			}
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != tc.want {
				t.Fatalf("damaged bytecode: %+v, %v", got, err)
			}
		})
	}
}

func TestDoubleRoundTickAndProfile(t *testing.T) {
	args := []Value{{Kind: ValueKindDouble, Double: 10.125}, {Kind: ValueKindLong, Number: 2}}
	instruction := Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.RoundDoubleTwoPlaces}
	for _, frame := range []interpreter{{depth: 1}, {depth: 2, doubleEntry: true}} {
		_, err := frame.evaluateIntrinsic(instruction, args)
		if failure, ok := errors.AsType[*ExecutionError](err); !ok || failure.Code != ErrorUnsupported {
			t.Fatalf("Round in another frame: %v", err)
		}
	}
	for _, x := range []float64{math.Inf(1), math.Inf(-1), math.NaN()} {
		args[0].Double = x
		frame := interpreter{depth: 1, doubleEntry: true}
		_, err := frame.evaluateIntrinsic(instruction, args)
		if failure, ok := errors.AsType[*ExecutionError](err); !ok || failure.Code != ErrorUnsupported {
			t.Fatalf("Round accepted nonfinite operand %v: %v", x, err)
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		want ErrorCode
	}{
		{t.Context(), ErrorBudget},
		{cancelled, ErrorCancelled},
	} {
		runner := interpreter{ctx: tc.ctx, budget: 1, used: 1, depth: 1, doubleEntry: true}
		_, err := runner.evaluate([]Instruction{instruction})
		if failure, ok := errors.AsType[*ExecutionError](err); !ok || failure.Code != tc.want || runner.used != 1 {
			t.Fatalf("Round at exhausted tick: %v, used=%d", err, runner.used)
		}
	}
}
