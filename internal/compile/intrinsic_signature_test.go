package compile

import (
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestIntrinsicSignaturePreservesMidConversionOrderAndSpans(t *testing.T) {
	const text = `Option Explicit
Public Function Probe(ByVal text As String) As Long
Probe = Len(Mid$(text, 2, 1))
End Function
`
	result, err := Check(input(text))
	if err != nil || result.ir == nil || !result.ir.coverage.complete() {
		t.Fatalf("Check = coverage %+v, err=%v", result.ir, err)
	}
	program, _, _, err := prepareLongFunction(result.ir, "Probe")
	if err != nil || len(program) != 1 {
		t.Fatalf("lower = %v, err=%v", program, err)
	}
	var expression []vm.Instruction
	var flatten func([]vm.Instruction)
	flatten = func(instructions []vm.Instruction) {
		for _, instruction := range instructions {
			expression = append(expression, instruction)
			flatten(instruction.Value)
		}
	}
	flatten(program)
	wantOps := []vm.Op{vm.AssignLong, vm.LoadString, vm.PushInteger, vm.Convert, vm.PushInteger, vm.Convert, vm.CallIntrinsic, vm.CallIntrinsic}
	gotOps := make([]vm.Op, len(expression))
	for i, instruction := range expression {
		gotOps[i] = instruction.Op
	}
	if !slices.Equal(gotOps, wantOps) {
		t.Fatalf("lowered instruction order/count = %v, want %v", gotOps, wantOps)
	}
	var conversions []vm.Instruction
	var calls []intrinsic.ID
	for _, instruction := range expression {
		if instruction.Op == vm.Convert && instruction.From == "Integer" {
			conversions = append(conversions, instruction)
		}
		if instruction.Op == vm.CallIntrinsic {
			calls = append(calls, instruction.Intrinsic)
		}
	}
	if len(conversions) != 2 || conversions[0].To != "Long" || conversions[1].To != "Long" {
		t.Fatalf("Integer conversions = %+v, want two Integer-to-Long conversions", conversions)
	}
	if !slices.Equal(calls, []intrinsic.ID{intrinsic.MidString, intrinsic.Len}) {
		t.Fatalf("intrinsic evaluation order = %v", calls)
	}
	for i, literal := range []string{"2", "1"} {
		if start, end := conversions[i].Span.Bounds(); text[start:end] != literal {
			t.Errorf("conversion %d span = %q, want literal %q", i, text[start:end], literal)
		}
	}
}
