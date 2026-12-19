package compile

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestSumToStaticEvidenceIsSeparateFromExecutionSupport(t *testing.T) {
	const text = "Option Explicit\n" +
		"Public Function SumTo(ByVal n As Long) As Long\n" +
		"    Dim i As Long\n" +
		"    Dim total As Long\n\n" +
		"    For i = 1 To n\n" +
		"        total = total + i\n" +
		"    Next i\n\n" +
		"SumTo = total\n" +
		"End Function\n"
	r := checked(t, text)
	if len(r.Violations) != 0 || len(r.Gaps) != 0 || r.ir == nil || !r.ir.coverage.complete() {
		t.Fatalf("SumTo static check incomplete: violations=%v gaps=%v", codes(r), gapCodes(r))
	}
	if r.ir.execution.state != boundExecutionNotImplemented {
		t.Fatalf("static completeness implied runtime support: %+v", r.ir.execution)
	}
	if len(r.ir.procedures) != 1 {
		t.Fatalf("procedure count=%d", len(r.ir.procedures))
	}
	p := r.ir.procedures[0]
	if p.execution.state != boundExecutionNotImplemented || len(p.parameters) != 1 || len(p.operations) != 2 {
		t.Fatalf("procedure binding/execution state: %+v", p)
	}
	if r.ir.symbols[p.parameters[0]].passingMode != syntax.ByVal {
		t.Fatal("ByVal parameter mode was not preserved")
	}
	loop := p.operations[0].loop
	if loop == nil || loop.counter.id == (boundID{}) || loop.next != loop.counter.id || len(loop.body) != 1 {
		t.Fatalf("For/Next storage association: %+v", loop)
	}
	bodyAssignment := loop.body[0].assignment
	if bodyAssignment == nil || bodyAssignment.value.binary == nil {
		t.Fatalf("loop body assignment was not represented: %+v", loop.body)
	}
	if bodyAssignment.target.typ != "Long" || bodyAssignment.value.binary.left.declaration != bodyAssignment.target.id || bodyAssignment.value.binary.right.declaration != loop.counter.id {
		t.Fatalf("Long locations in shared arithmetic binding differ: %+v", bodyAssignment)
	}
	if p.operations[1].assignment == nil || p.operations[1].assignment.target.id != p.result || p.operations[1].assignment.value.declaration != bodyAssignment.target.id {
		t.Fatal("Function result and Long local declarations were not linked")
	}
}

func TestByRefLongLocationIsStaticEvidenceOnly(t *testing.T) {
	r := byvalProject(t, body("Dim local As Long\nCall Provider.Work(local)\n"), "ByRef value As Long").Modules[0].Result
	if len(r.Violations) != 0 || len(r.Gaps) != 0 || r.ir == nil || !r.ir.coverage.complete() {
		t.Fatalf("ByRef Long static association incomplete: violations=%v gaps=%v", codes(r), gapCodes(r))
	}
	if len(r.ir.byrefArguments) != 1 {
		t.Fatalf("ByRef static location count=%d", len(r.ir.byrefArguments))
	}
	if len(r.Calls) != 1 || !r.Calls[0].byrefStaticComplete || r.Calls[0].ArgumentsChecked || len(r.Calls[0].Arguments) != 0 || len(r.ir.procedures[0].operations) != 1 || r.ir.procedures[0].operations[0].call == nil || len(r.ir.execution.unavailable) != 1 {
		t.Fatalf("static ByRef association did not become an unavailable call operation: %+v", r)
	}
	binding := r.ir.byrefArguments[0]
	if binding.actual.typ != "Long" || binding.parameter.typ != "Long" || binding.passingMode != syntax.ByRef || binding.actual.id == (boundID{}) || binding.parameter.id == (boundID{}) {
		t.Fatalf("ByRef static locations/mode: %+v", binding)
	}
	call := r.ir.procedures[0].operations[0].call
	if call.fact != &r.Calls[0] || r.ir.execution.unavailable[0] != call.fact.Span || r.ir.procedures[0].operations[0].span != call.fact.Span || len(call.arguments) != 1 || call.arguments[0].value.declaration != binding.actual.id || call.arguments[0].parameter.id != binding.parameter.id || call.arguments[0].passingMode != syntax.ByRef {
		t.Fatalf("call operation lost bound locations or passing mode: %+v", call)
	}
	if _, err := lowerOperations(r.ir.procedures[0].operations, r.ir.procedures[0].id, source.Span{}, source.Span{}, nil, nil); err == nil {
		t.Fatal("lowering accepted a ByRef call without alias/storage support")
	} else if executionErr, ok := err.(*ExecutionError); !ok || executionErr.Code != ExecutionUnsupported {
		t.Fatalf("lowering did not classify ByRef call as unsupported: %v", err)
	}
	for _, proc := range r.ir.procedures {
		if proc.execution.state != boundExecutionNotImplemented {
			t.Fatalf("static ByRef evidence implied execution support: %+v", proc.execution)
		}
	}
}

func TestByRefCallOperationPreservesSourceOrderAndNamedAssociation(t *testing.T) {
	consumer := body("Dim left As Long\nDim right As Long\nleft = 1\nCall Provider.Work(rightArg:=right, leftArg:=left)\nright = 2\n")
	r := byvalProject(t, consumer, "ByRef leftArg As Long, ByRef rightArg As Long")
	result := r.Modules[0].Result
	if len(result.Violations) != 0 || len(result.Gaps) != 0 || !result.ir.coverage.complete() {
		t.Fatalf("complete direct ByRef call changed static result: violations=%v gaps=%v", codes(result), gapCodes(result))
	}
	ops := result.ir.procedures[0].operations
	if len(ops) != 3 || ops[0].assignment == nil || ops[1].call == nil || ops[2].assignment == nil {
		t.Fatalf("call did not preserve surrounding operation order: %+v", ops)
	}
	call := ops[1].call
	if len(call.arguments) != 2 || call.arguments[0].fact.Expression.Text != "right" || call.arguments[0].fact.Parameter.Text != "rightArg" || call.arguments[1].fact.Expression.Text != "left" || call.arguments[1].fact.Parameter.Text != "leftArg" {
		t.Fatalf("named actual order or formal mapping changed: %+v", call.arguments)
	}
	for i, want := range []boundID{result.ir.byrefArguments[0].parameter.id, result.ir.byrefArguments[1].parameter.id} {
		arg := call.arguments[i]
		if arg.passingMode != syntax.ByRef || arg.parameter.id != want || arg.value.declaration == (boundID{}) || arg.fact.Expression.Span.Source() != result.ir.source {
			t.Fatalf("call argument %d lost source/mode/target identity: %+v", i, arg)
		}
	}
	if _, err := lowerOperations(ops, result.ir.procedures[0].id, source.Span{}, source.Span{}, nil, nil); err == nil {
		t.Fatal("lowering accepted direct ByRef operation")
	} else if executionErr, ok := err.(*ExecutionError); !ok || executionErr.Code != ExecutionUnsupported {
		t.Fatalf("unsupported operation returned wrong lowering error: %v", err)
	}
}
