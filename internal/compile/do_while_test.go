package compile

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// MS-VBAL 3.0 §5.4.2.6 specifies that a condition immediately after Do is
// evaluated before the body and again before every subsequent iteration.
func TestExecuteDoWhilePreconditionAndReevaluation(t *testing.T) {
	program, err := os.ReadFile("../../conformance/fixtures/item320-do-while/count.bas")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ limit, want int32 }{{0, 0}, {1, 1}, {4, 4}} {
		got, err := runSumTo(t, string(program), "Count", tc.limit, 1000)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Fatalf("Count(%d) = %+v, %v; want Long %d", tc.limit, got, err, tc.want)
		}
	}
}

func TestExecuteDoWhileEmptyBodyUsesBudgetAndSpan(t *testing.T) {
	const program = `Option Explicit
Public Function Spin(ByVal unused As Long) As Long
Do While True
Loop
Spin = 1
End Function
`
	checkedSpin := checked(t, program)
	if !checkedSpin.ir.coverage.complete() || len(checkedSpin.Gaps) != 0 {
		t.Fatalf("Spin bound facts: gaps=%v coverage=%+v", checkedSpin.Gaps, checkedSpin.ir.coverage)
	}
	_, err := runSumTo(t, program, "Spin", 0, 30)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionBudget || !executionErr.Span.HasLocation() {
		t.Fatalf("empty Do While must stop on budget with source location: %v", err)
	}
	start, end := executionErr.Span.Bounds()
	loopStart, loopEnd := checkedSpin.ir.procedures[0].operations[0].span.Bounds()
	if executionErr.Span.Source().Text() != program || start < loopStart || end > loopEnd || executionErr.Span.Source().Text()[start:end] != "True" {
		t.Fatalf("budget span = %q, want the original condition within Do While", executionErr.Span.Source().Text()[start:end])
	}
}

func TestExecuteDoWhilePropagatesProcedureExitAndForExit(t *testing.T) {
	const exitFunction = `Option Explicit
Public Function StopNow(ByVal unused As Long) As Long
Do While True
StopNow = 17
Exit Function
Loop
StopNow = 99
End Function
`
	got, err := runSumTo(t, exitFunction, "StopNow", 0, 100)
	if err != nil || got.Value.Long != 17 {
		t.Fatalf("Exit Function through Do While = %+v, %v; want 17", got, err)
	}
	const exitSub = `Option Explicit
Public Function CallStop(ByVal unused As Long) As Long
Dim result As Long
Call StopAt(result)
CallStop = result + 10
End Function
Private Sub StopAt(ByRef result As Long)
Do While True
result = 7
Exit Sub
Loop
result = 99
End Sub
`
	got, err = runSumTo(t, exitSub, "CallStop", 0, 100)
	if err != nil || got.Value.Long != 17 {
		t.Fatalf("Exit Sub through Do While = %+v, %v; want caller to resume with 17", got, err)
	}
	const exitFor = `Option Explicit
Public Function StopFor(ByVal unused As Long) As Long
Dim i As Long
For i = 1 To 3
Do While True
Exit For
Loop
Next i
StopFor = i
End Function
`
	got, err = runSumTo(t, exitFor, "StopFor", 0, 100)
	if err != nil || got.Value.Long != 1 {
		t.Fatalf("Exit For through Do While = %+v, %v; want 1", got, err)
	}
}

func TestDoWhileExitSubAndNestedForTargets(t *testing.T) {
	text := `Option Explicit
Sub Work()
Dim i As Long
Dim j As Long
For i = 1 To 3
Do While True
Exit For
Loop
Next i
Do While True
For j = 1 To 2
Exit For
Next j
Exit Sub
Loop
End Sub
`
	r := checked(t, text)
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() || len(r.exits) != 3 {
		t.Fatalf("Do While Exit targets: exits=%d gaps=%v violations=%v", len(r.exits), r.Gaps, r.Violations)
	}
	if r.exits[0].kind != syntax.ExitFor || r.exits[0].loop != r.ir.procedures[0].operations[0].span || r.exits[1].kind != syntax.ExitFor || r.exits[1].loop == r.exits[0].loop || r.exits[2].kind != syntax.ExitSub || r.exits[2].procedure.Span != r.ir.procedures[0].id.declaration {
		t.Fatalf("nested loop/procedure exit target identities lost: %+v", r.exits)
	}
}

func TestDoWhileDoesNotSatisfyExitForTarget(t *testing.T) {
	r := checked(t, "Option Explicit\nSub Work()\nDo While True\nExit For\nLoop\nEnd Sub\n")
	if !slices.Contains(codes(r), "compile.exit-for-without-loop") || len(r.exits) != 0 {
		t.Fatalf("Do While was incorrectly treated as an Exit For target: codes=%v exits=%v", codes(r), r.exits)
	}
}

func TestDoWhileRuntimeGuestErrorsAndCancellationRemainClassified(t *testing.T) {
	const overflow = `Option Explicit
Public Function OverflowInLoop(ByVal limit As Long) As Long
Dim i As Long
Do While i < limit
i = limit + 1
Loop
OverflowInLoop = i
End Function
`
	_, err := runSumTo(t, overflow, "OverflowInLoop", int32(2147483647), 100)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionOverflow || string(executionErr.Class()) != "guest_runtime_error" {
		t.Fatalf("loop arithmetic overflow must remain a guest runtime error: %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ExecuteLongFunction(canceled, Input{ProjectName: "P", ModuleName: "M", Text: `Option Explicit
Public Function Count(ByVal limit As Long) As Long
Dim i As Long
Do While i < limit
i = i + 1
Loop
Count = i
End Function
`, AttributesKnownEmpty: true}, "Count", 5, 100)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionCancelled || string(executionErr.Class()) != "cancellation" {
		t.Fatalf("loop cancellation must remain distinct from guest errors: %v", err)
	}
}

func TestDoWhileUnsupportedFormsRemainUnverified(t *testing.T) {
	for _, loop := range []string{
		"Do\nLoop\n",
		"Do\ni = i + 1\nLoop While i < limit\n",
		"Do While i < limit\nLoop Until i >= limit\n",
		"Do While i < limit\nLoop While i < limit\n",
	} {
		r := checked(t, "Dim i As Long\nDim limit As Long\n"+loop)
		if r.ir.coverage.complete() || len(r.Violations) != 0 || len(r.Gaps) == 0 || len(r.exits) != 0 {
			t.Fatalf("unsupported Do form was accepted or rejected as a proven error: %q %+v", loop, r)
		}
	}
}

func TestDoWhileConditionUsesExistingBooleanBinding(t *testing.T) {
	boolean := checked(t, "Option Explicit\nSub Work()\nDim ready As Boolean\nDo While ready\nLoop\nEnd Sub\n")
	if len(boolean.Gaps) != 0 || len(boolean.Violations) != 0 || !boolean.ir.coverage.complete() || boolean.ir.procedures[0].operations[0].doWhile.conversion == nil {
		t.Fatalf("declared Boolean condition did not reuse checked Boolean binding: gaps=%v", boolean.Gaps)
	}
	numeric := checked(t, "Option Explicit\nSub Work()\nDim counter As Long\nDo While counter\nLoop\nEnd Sub\n")
	if numeric.ir.coverage.complete() || len(numeric.Violations) != 0 || !slices.Contains(gapCodes(numeric), "compile.do-while-condition-unverified") {
		t.Fatalf("Long condition acquired an implicit Boolean conversion: %+v", numeric)
	}
}

func TestDoWhileBodyKeepsLoopSpanAndBoundCondition(t *testing.T) {
	const text = `Option Explicit
Public Function Count(ByVal limit As Long) As Long
Dim i As Long
Do While i < limit
i = i + 1
Loop
Count = i
End Function
`
	r := checked(t, text)
	if len(r.Gaps) != 0 || !r.ir.coverage.complete() {
		t.Fatalf("valid bounded Do While did not bind: gaps=%v", r.Gaps)
	}
	loop := r.ir.procedures[0].operations[0].doWhile
	if loop == nil || loop.condition.typ != "Boolean" || len(loop.body) != 1 {
		t.Fatalf("bound loop/condition/body incomplete: %+v", r.ir.procedures[0].operations)
	}
	start, end := r.ir.procedures[0].operations[0].span.Bounds()
	if text[start:end] != "Do While i < limit\ni = i + 1\nLoop" || loop.condition.site.Span.Source() != r.ir.source {
		t.Fatalf("bound loop span or source identity lost: %q", text[start:end])
	}
	if strings.Contains(text[start:end], "Do Until") {
		t.Fatal("unsupported Until form entered the bound loop")
	}
}
