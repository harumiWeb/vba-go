package compile

import (
	"context"
	"errors"
	"testing"
)

func TestDoUntilPreconditionReevaluationAndSpans(t *testing.T) {
	text := "Option Explicit\nPublic Function CountUntil(ByVal limit As Long) As Long\nDim i As Long\nDo Until i >= limit\ni = i + 1\nLoop\nCountUntil = i\nEnd Function\n"
	while := "Option Explicit\nPublic Function CountWhile(ByVal limit As Long) As Long\nDim i As Long\nDo While i < limit\ni = i + 1\nLoop\nCountWhile = i\nEnd Function\n"
	for _, tc := range []struct{ limit, want int32 }{{0, 0}, {1, 1}, {4, 4}} {
		got, err := runSumTo(t, text, "CountUntil", tc.limit, 1000)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Fatalf("CountUntil(%d) = %+v, %v; want %d", tc.limit, got, err, tc.want)
		}
		baseline, err := runSumTo(t, while, "CountWhile", tc.limit, 1000)
		if err != nil || baseline.Instructions != got.Instructions {
			t.Fatalf("Do Until charged a different number of instructions than equivalent Do While: until=%d while=%d err=%v", got.Instructions, baseline.Instructions, err)
		}
	}
	r := checked(t, text)
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
		t.Fatalf("Boolean Do Until binding incomplete: gaps=%v violations=%v", r.Gaps, r.Violations)
	}
	loop := r.ir.procedures[0].operations[0]
	if loop.doWhile == nil || !loop.doWhile.until || loop.doWhile.condition.typ != "Boolean" {
		t.Fatalf("Do Until predicate polarity not retained: %+v", loop)
	}
	start, end := loop.span.Bounds()
	if loop.span.Source() != r.ir.source || text[start:end] != "Do Until i >= limit\ni = i + 1\nLoop" {
		t.Fatalf("bound Until loop span detached: %q", text[start:end])
	}
	condition := loop.doWhile.condition.site.Span
	start, end = condition.Bounds()
	if condition.Source() != r.ir.source || text[start:end] != "i >= limit" {
		t.Fatalf("bound Until condition span detached: %q", text[start:end])
	}
}

func TestDoUntilBudgetCancellationAndUnsupportedForms(t *testing.T) {
	spin := "Option Explicit\nPublic Function SpinUntilFalse(ByVal unused As Long) As Long\nDo Until False\nLoop\nSpinUntilFalse = 1\nEnd Function\n"
	_, err := runSumTo(t, spin, "SpinUntilFalse", 0, 30)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionBudget || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != spin {
		t.Fatalf("Do Until budget/source span changed: %v", err)
	}
	start, end := executionErr.Span.Bounds()
	if spin[start:end] != "False" {
		t.Fatalf("budget span = %q, want original condition", spin[start:end])
	}
	text := "Option Explicit\nPublic Function CountUntil(ByVal limit As Long) As Long\nDim i As Long\nDo Until i >= limit\ni = i + 1\nLoop\nCountUntil = i\nEnd Function\n"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ExecuteLongFunction(ctx, Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true}, "CountUntil", 2, 100)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionCancelled || string(executionErr.Class()) != "cancellation" {
		t.Fatalf("Do Until cancellation classification changed: %v", err)
	}
	for _, form := range []string{"Do\nLoop Until True\n", "Do Until True\nLoop While False\n", "Do Until 1\nLoop\n", "Do Until Null\nLoop\n"} {
		result := checked(t, "Dim i As Long\n"+form)
		if result.ir.coverage.complete() || len(result.Violations) != 0 || len(result.Gaps) == 0 {
			t.Fatalf("unsupported Until form accepted or definitely rejected: %q %+v", form, result)
		}
	}
}

func TestDoUntilExitDoAndExistingExitTargets(t *testing.T) {
	text := "Option Explicit\nPublic Function StopAtSentinel(ByVal limit As Long) As Long\nDim i As Long\nDo Until i >= limit\nIf i = 2 Then\nExit Do\nEnd If\ni = i + 1\nLoop\nStopAtSentinel = i\nEnd Function\n"
	for _, tc := range []struct{ limit, want int32 }{{0, 0}, {1, 1}, {5, 2}} {
		got, err := runSumTo(t, text, "StopAtSentinel", tc.limit, 1000)
		if err != nil || got.Value.Long != tc.want {
			t.Fatalf("StopAtSentinel(%d) = %+v, %v; want %d", tc.limit, got, err, tc.want)
		}
	}
	throughFor := "Option Explicit\nPublic Function ExitUntilThroughFor(ByVal unused As Long) As Long\nDim i As Long\nDim j As Long\nDo Until i >= 3\nFor j = 1 To 2\nExit Do\nNext j\ni = i + 100\nLoop\nExitUntilThroughFor = i\nEnd Function\n"
	got, err := runSumTo(t, throughFor, "ExitUntilThroughFor", 0, 1000)
	if err != nil || got.Value.Long != 0 {
		t.Fatalf("Exit Do inside For did not target Do Until: %+v, %v", got, err)
	}
	exitSub := "Option Explicit\nPublic Sub StopUntil(ByRef result As Long)\nDo Until False\nresult = 7\nExit Sub\nLoop\nresult = 99\nEnd Sub\nPublic Function CallStopUntil(ByVal unused As Long) As Long\nDim result As Long\nCall StopUntil(result)\nCallStopUntil = result\nEnd Function\n"
	got, err = runSumTo(t, exitSub, "CallStopUntil", 0, 1000)
	if err != nil || got.Value.Long != 7 {
		t.Fatalf("Exit Sub through Do Until changed target: %+v, %v", got, err)
	}
}
