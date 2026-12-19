package compile

import (
	"errors"
	"strings"
	"testing"
)

func TestExecuteExitForSentinelAndAfterNext(t *testing.T) {
	const program = `Option Explicit
Public Function Scan(ByVal limit As Long) As Long
Dim i As Long
Dim total As Long
For i = 1 To limit
If i = 3 Then
Exit For
End If
total = total + i
Next i
Scan = total + 1000
End Function
`
	for _, tc := range []struct{ limit, want int32 }{{5, 1003}, {1, 1001}, {0, 1000}} {
		got, err := runSumTo(t, program, "Scan", tc.limit, 1_000)
		if err != nil || got.Value.Long != tc.want {
			t.Fatalf("Scan(%d) = %+v, %v; want %d", tc.limit, got, err, tc.want)
		}
	}
	full := strings.Replace(program, "If i = 3 Then\nExit For\nEnd If\n", "", 1)
	got, err := runSumTo(t, full, "Scan", 5, 1_000)
	if err != nil || got.Value.Long != 1015 {
		t.Fatalf("full scan after Next = %+v, %v; want 1015", got, err)
	}
}

func TestExecuteExitForOnlyLeavesInnermostLoop(t *testing.T) {
	const program = `Option Explicit
Public Function Nested(ByVal unused As Long) As Long
Dim outer As Long
Dim inner As Long
Dim total As Long
For outer = 1 To 3
For inner = 1 To 3
If inner = 2 Then
Exit For
End If
total = total + 1
Next inner
total = total + 10
Next outer
Nested = total
End Function
`
	got, err := runSumTo(t, program, "Nested", 0, 1_000)
	if err != nil || got.Value.Long != 33 {
		t.Fatalf("nested Exit For = %+v, %v; want 33", got, err)
	}
}

func TestExecuteExitForPreservesExitFunctionAndBudget(t *testing.T) {
	const program = `Option Explicit
Public Function StopOrLoop(ByVal limit As Long) As Long
Dim i As Long
If limit = 0 Then
StopOrLoop = 7
Exit Function
End If
For i = 1 To limit
If i = 2 Then
Exit For
End If
Next i
StopOrLoop = 9
End Function
`
	got, err := runSumTo(t, program, "StopOrLoop", 0, 100)
	if err != nil || got.Value.Long != 7 {
		t.Fatalf("Exit Function = %+v, %v; want 7", got, err)
	}
	_, err = runSumTo(t, program, "StopOrLoop", 9, 3)
	var executionErr *ExecutionError
	if !errors.As(err, &executionErr) || executionErr.Code != ExecutionBudget || !executionErr.Span.HasLocation() {
		t.Fatalf("Exit For path must retain bounded shared budget: %v", err)
	}
}
