package vm

import (
	"errors"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
)

func TestInvoiceNetDoubleLocalFrame(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Procedure)
	}{
		{"valid", nil},
		{"unused-cell", func(p *Procedure) { p.Slots[4] = Value{Kind: ValueKindDouble} }},
		{"nonzero-cell", func(p *Procedure) { p.Slots[3] = Value{Kind: ValueKindDouble, Double: 1} }},
		{"payload", func(p *Procedure) { p.Slots[3] = Value{Kind: ValueKindDouble, String: []uint16{1}} }},
		{"first-read", func(p *Procedure) { p.Code[0].Value[0].Location = 3 }},
		{"result-read", func(p *Procedure) { p.Code[1].Value[0].Location = 2 }},
		{"formal-store", func(p *Procedure) { p.Code[0].Location = 1 }},
		{"no-result-store", func(p *Procedure) { p.Code[1].Location = 3 }},
		{"precision", func(p *Procedure) { p.Code[0].Value[1].Integer = 3 }},
		{"conversion", func(p *Procedure) { p.Code[0].Value[2].From = "Double" }},
		{"extra-stack-value", func(p *Procedure) { p.Code[1].Value = append(p.Code[1].Value, p.Code[1].Value[0]) }},
		{"extra-instruction-payload", func(p *Procedure) { p.Code[1].Value[0].CallTarget = 1 }},
		{"array-frame", func(p *Procedure) { p.Arrays = map[Location]ArraySpec{4: {}} }},
		{"alias", func(p *Procedure) { p.Parameters[1] = p.Parameters[0] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Procedure{
				Slots: Storage{
					0: {Kind: ValueKindDouble}, 1: {Kind: ValueKindDouble},
					2: {Kind: ValueKindDouble}, 3: {Kind: ValueKindDouble},
				},
				Parameters: []Location{0, 1}, Result: 2,
				Code: []Instruction{
					{Op: AssignDouble, Location: 3, Type: "Double", Value: []Instruction{
						{Op: LoadDouble, Location: 0, Type: "Double"},
						{Op: PushInteger, Integer: 2, Type: "Integer"},
						{Op: Convert, From: "Integer", To: "Long"},
						{Op: CallIntrinsic, Intrinsic: intrinsic.RoundDoubleTwoPlaces},
					}},
					{Op: AssignDouble, Location: 2, Type: "Double", Value: []Instruction{
						{Op: LoadDouble, Location: 3, Type: "Double"},
					}},
				},
			}
			if tc.mutate != nil {
				tc.mutate(&p)
			}
			args := []Value{{Kind: ValueKindDouble, Double: 10.125}, {Kind: ValueKindDouble}}
			got, err := ExecuteFunctionValues(t.Context(), map[uint32]Procedure{1: p}, 1, args, 7, 10)
			if tc.mutate == nil {
				if err != nil || got.Used != 7 || got.Value.Kind != ValueKindDouble || got.Value.Double != 10.12 {
					t.Fatalf("valid Double local frame: %+v, %v", got, err)
				}
				return
			}
			if failure, ok := errors.AsType[*ExecutionError](err); !ok || failure.Code != ErrorUnsupported || got.Value.Kind != ValueKindUnknown {
				t.Fatalf("malformed Double local frame: %+v, %v", got, err)
			}
		})
	}
}
