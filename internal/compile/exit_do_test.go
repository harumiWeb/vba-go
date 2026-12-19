package compile

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestExitDoBindsNearestDoAcrossIfAndFor(t *testing.T) {
	const text = `Option Explicit
Sub Work()
Dim i As Long
Do While True
If True Then
Exit Do
End If
For i = 1 To 2
Exit Do
Next i
Do While True
Exit Do
Loop
Exit Sub
Loop
End Sub
`
	r := checked(t, text)
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.exits) != 4 || !r.ir.coverage.complete() {
		t.Fatalf("ED01/02 checked exits: exits=%d gaps=%v violations=%v", len(r.exits), r.Gaps, r.Violations)
	}
	outer := r.ir.procedures[0].operations[0]
	if outer.doWhile == nil || len(outer.doWhile.body) != 4 {
		t.Fatalf("outer Do body missing: %+v", outer)
	}
	wantOuter := outer.span
	first := outer.doWhile.body[0].branch.then[0].exit
	if first == nil || first.kind != syntax.ExitDo || first.doLoop != wantOuter {
		t.Fatalf("Exit Do in If targets %+v, want outer Do %v", first, wantOuter)
	}
	throughFor := outer.doWhile.body[1].loop.body[0].exit
	if throughFor == nil || throughFor.doLoop != wantOuter || throughFor.loop.HasLocation() {
		t.Fatalf("Exit Do through For targets %+v, want only Do=%v", throughFor, wantOuter)
	}
	inner := outer.doWhile.body[2]
	if inner.doWhile == nil || len(inner.doWhile.body) != 1 || inner.doWhile.body[0].exit == nil || inner.doWhile.body[0].exit.doLoop != inner.span {
		t.Fatalf("nested Exit Do did not target nearest Do: %+v", inner)
	}
	if outer.doWhile.body[3].exit == nil || outer.doWhile.body[3].exit.kind != syntax.ExitSub {
		t.Fatalf("procedure exit changed target: %+v", outer.doWhile.body[3])
	}
}

func TestExitDoOutsideLoopIsDefiniteWithOriginalSpan(t *testing.T) {
	for _, sourceText := range []string{
		"Option Explicit\nSub Work()\nExit Do\nEnd Sub\n",
		"Option Explicit\nSub Work()\nDim i As Long\nFor i = 1 To 1\nExit Do\nNext i\nEnd Sub\n",
	} {
		r := checked(t, sourceText)
		if len(r.Violations) != 1 || r.Violations[0].Code != "compile.exit-do-without-loop" || len(r.exits) != 0 {
			t.Fatalf("Exit Do without Do not proven: violations=%v exits=%v gaps=%v", r.Violations, r.exits, r.Gaps)
		}
		a, b := r.Violations[0].Span.Bounds()
		if r.Violations[0].Span.Source() != r.ir.source || sourceText[a:b] != "Exit Do" {
			t.Fatalf("diagnostic lost original Exit Do span: %q", sourceText[a:b])
		}
	}
}

func TestExecuteExitDoContinuesOrResumesAtNearestLoop(t *testing.T) {
	const continued = `Option Explicit
Public Function ContinueDo(ByVal limit As Long) As Long
Dim i As Long
Do While i < limit
If i = 99 Then
Exit Do
End If
i = i + 1
Loop
ContinueDo = i
End Function
`
	for _, tc := range []struct{ limit, want int32 }{{0, 0}, {4, 4}} {
		got, err := runSumTo(t, continued, "ContinueDo", tc.limit, 1000)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Fatalf("untaken Exit Do ContinueDo(%d) = %+v, %v; want %d", tc.limit, got, err, tc.want)
		}
	}
	const taken = `Option Explicit
Public Function StopDo(ByVal unused As Long) As Long
Dim i As Long
Do While True
i = unused
Exit Do
i = i + 1
Loop
StopDo = i
End Function
`
	got, err := runSumTo(t, taken, "StopDo", 2147483647, 1000)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 2147483647 {
		t.Fatalf("taken Exit Do must skip later overflow and resume after Loop: %+v, %v", got, err)
	}
}

func TestExecuteExitDoTargetsNearestAndPassesThroughFor(t *testing.T) {
	const nested = `Option Explicit
Public Function Nearest(ByVal unused As Long) As Long
Dim outer As Long
Dim inner As Long
Do While outer < 3
Do While inner < 1
inner = inner + 1
Exit Do
inner = 99
Loop
outer = outer + 1
Loop
Nearest = outer * 10 + inner
End Function
`
	got, err := runSumTo(t, nested, "Nearest", 0, 1000)
	if err != nil || got.Value.Long != 31 {
		t.Fatalf("nested Exit Do must leave only the nearest Do: %+v, %v; want 31", got, err)
	}
	const throughFor = `Option Explicit
Public Function ThroughFor(ByVal unused As Long) As Long
Dim i As Long
Dim j As Long
Do While i < 3
For j = 1 To 2
Exit Do
Next j
i = i + 100
Loop
ThroughFor = i * 10 + j
End Function
`
	got, err = runSumTo(t, throughFor, "ThroughFor", 0, 1000)
	if err != nil || got.Value.Long != 1 {
		t.Fatalf("Exit Do must pass through For and resume after Do: %+v, %v; want 1", got, err)
	}
}

func TestExitDoPreservesBudgetCancellationAndSourceSpans(t *testing.T) {
	const spinning = `Option Explicit
Public Function Spin(ByVal unused As Long) As Long
Do While True
If False Then
Exit Do
End If
Loop
Spin = 1
End Function
`
	_, err := runSumTo(t, spinning, "Spin", 0, 30)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionBudget || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != spinning {
		t.Fatalf("Do While budget classification/source lost: %v", err)
	}
	const canceledSource = `Option Explicit
Public Function Cancelled(ByVal unused As Long) As Long
Do While True
If True Then
Exit Do
End If
Loop
Cancelled = 1
End Function
`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ExecuteLongFunction(ctx, Input{ProjectName: "P", ModuleName: "M", Text: canceledSource, AttributesKnownEmpty: true}, "Cancelled", 0, 100)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ExecutionCancelled || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != canceledSource {
		t.Fatalf("cancellation classification/source lost: %v", err)
	}
	if !strings.Contains(executionErr.Span.Source().Text(), "Exit Do") {
		t.Fatalf("cancellation span detached from source: %v", executionErr.Span)
	}
}

func TestExitDoDoesNotPromoteUnsupportedDoShapes(t *testing.T) {
	for _, text := range []string{
		"Sub Work()\nDo While True: Exit Do: Loop\nEnd Sub\n",
		"Sub Work()\nDo While True\nIf True Then Exit Do\nLoop\nEnd Sub\n",
	} {
		r := checked(t, text)
		if r.ir.coverage.complete() || len(r.exits) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("unsupported Exit Do shape was accepted or given a proven error: %q %+v", text, r)
		}
	}
}
