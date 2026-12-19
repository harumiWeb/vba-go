package compile

import (
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestIssue45OptionalLongCalleeFrameMapping(t *testing.T) {
	for _, tc := range []struct {
		name, call string
		mapping    []uint32
		defaulted  bool
	}{
		{name: "omitted", call: "WithFee(amount)", mapping: []uint32{0, 1}, defaulted: true},
		{name: "explicit named reverse", call: "WithFee(fee:=500, amount:=amount)", mapping: []uint32{1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "Option Explicit\n" +
				"Public Function Main(ByVal amount As Long) As Long\n" +
				"    Main = " + tc.call + "\n" +
				"End Function\n" +
				"Private Function WithFee(ByVal amount As Long, Optional ByVal fee As Long = 500) As Long\n" +
				"    WithFee = amount * 100 + fee\n" +
				"End Function\n"
			checked, err := Check(Input{ProjectName: "Issue45", ModuleName: "FeeModule", Text: text, AttributesKnownEmpty: true})
			if err != nil || checked.ir == nil || len(checked.Violations) != 0 || len(checked.Gaps) != 0 {
				t.Fatalf("Check = ir %v, violations %+v, gaps %+v, err %v", checked.ir != nil, checked.Violations, checked.Gaps, err)
			}
			programs, entry, err := prepareCallableModule(checked.ir, "Main")
			if err != nil {
				t.Fatal(err)
			}
			main, exists := programs[entry]
			if !exists {
				t.Fatal("prepared entry procedure is missing")
			}
			var call *vm.Instruction
			for i := range main.Code {
				for j := range main.Code[i].Value {
					if main.Code[i].Value[j].Op == vm.CallFunction {
						call = &main.Code[i].Value[j]
					}
				}
			}
			if call == nil || len(call.Arguments) != 2 || !slices.Equal(call.ArgumentParameters, tc.mapping) {
				t.Fatalf("call arguments and formal mapping = %+v; want mapping %v", call, tc.mapping)
			}
			callee, exists := programs[call.CallTarget]
			if !exists || len(callee.Parameters) != 2 {
				t.Fatalf("callee parameters = %+v, exists %t; want two formal slots", callee.Parameters, exists)
			}
			calleeBound := &checked.ir.procedures[call.CallTarget-1]
			if len(calleeBound.parameters) != 2 {
				t.Fatalf("callee bound formal order = %+v; want amount, fee", calleeBound.parameters)
			}
			for formal, wantName := range []string{"amount", "fee"} {
				symbol := checked.ir.symbols[calleeBound.parameters[formal]]
				if symbol.name.Text != wantName || symbol.typ.Text != "Long" {
					t.Fatalf("callee formal %d = %s As %s; want %s As Long", formal, symbol.name.Text, symbol.typ.Text, wantName)
				}
			}
			for formal, slot := range callee.Parameters {
				if value, ok := callee.Slots[slot]; !ok || value.Kind != vm.ValueKindLong {
					t.Fatalf("callee formal %d slot %d = %+v, exists %t; want Long frame slot", formal, slot, value, ok)
				}
			}
			result, err := vm.ExecuteFunctionValues(t.Context(), programs, entry, []vm.Value{{Kind: vm.ValueKindLong, Number: 3600}}, 1_000_000, 32)
			if err != nil || result.Value.Kind != vm.ValueKindLong || result.Value.Number != 360500 {
				t.Fatalf("prepared VM call result = %+v, %v; want Long 360500", result.Value, err)
			}
			if tc.defaulted {
				defaultArgument := call.Arguments[1]
				if len(defaultArgument) != 2 || defaultArgument[0].Op != vm.PushInteger || defaultArgument[0].Integer != 500 || defaultArgument[0].Type != "Integer" || defaultArgument[1].Op != vm.Convert || defaultArgument[1].From != "Integer" || defaultArgument[1].To != "Long" {
					t.Fatalf("omitted Optional frame argument = %+v; want Integer 500 converted to Long in formal slot 1", defaultArgument)
				}
			} else {
				feeArgument := call.Arguments[0]
				if len(feeArgument) != 2 || feeArgument[0].Op != vm.PushInteger || feeArgument[0].Integer != 500 || feeArgument[0].Type != "Integer" || feeArgument[1].Op != vm.Convert || feeArgument[1].From != "Integer" || feeArgument[1].To != "Long" || call.ArgumentParameters[0] != 1 {
					t.Fatalf("explicit named fee argument = %+v; want Integer 500 converted to Long and mapped to formal slot 1", feeArgument)
				}
			}
		})
	}
}
