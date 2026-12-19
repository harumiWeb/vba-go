package compile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const issue60AttendanceSHA256 = "4edb9827ca13b5712f5267d037464c812dee281ff81392e5e3a4c12ab3a5fafb"

func issue60AttendanceInput(t *testing.T) Input {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("testdata", "issue60-attendance.bas"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(source)); got != issue60AttendanceSHA256 {
		t.Fatalf("Issue #60 original source SHA-256 = %s; want %s", got, issue60AttendanceSHA256)
	}
	return Input{ProjectName: "Issue60", ModuleName: "Attendance", Text: string(source), AttributesKnownEmpty: true}
}

func TestIssue60AttendanceTypedRuntime(t *testing.T) {
	input := issue60AttendanceInput(t)
	for _, tc := range []struct {
		row  string
		want int32
	}{
		{"", 0}, {"P", 0}, {"L", 1}, {"A", 3}, {"PLALP", 5},
		{"LLL", 3}, {"?", -1}, {"LP?A", -1}, {"A L", -1},
	} {
		t.Run(fmt.Sprintf("row_%q", tc.row), func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.row}}, 10_000, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
				t.Fatalf("Main(%q) = %+v, %v; want Long %d", tc.row, got.Value, err, tc.want)
			}
		})
	}
	if _, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "PLALP"}}, 1, ExecutionCheckRuntime); err == nil {
		t.Fatal("low execution budget was ignored")
	} else if runtimeErr, ok := errors.AsType[*ExecutionError](err); !ok || runtimeErr.Code != ExecutionBudget {
		t.Fatalf("low-budget attendance run = %v; want execution budget error", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ExecuteFunction(cancelled, input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "PLALP"}}, 10_000, ExecutionCheckRuntime); err == nil {
		t.Fatal("cancelled attendance execution succeeded")
	} else if runtimeErr, ok := errors.AsType[*ExecutionError](err); !ok || runtimeErr.Code != ExecutionCancelled {
		t.Fatalf("cancelled attendance run = %v; want cancellation error", err)
	}
}

func TestIssue60ElseIfOrderExitTargetsAndOverflowSpan(t *testing.T) {
	const forExit = `Option Explicit
Public Function Probe() As Long
Dim i As Long
Dim j As Long
Dim total As Long
For i = 1 To 2
For j = 1 To 2
If j = 1 Then
total = total + 1
ElseIf j = 2 Then
Exit For
End If
total = total + 10
Next j
total = total + 100
Next i
Probe = total
End Function
`
	got, err := ExecuteFunction(t.Context(), Input{ProjectName: "Issue60", ModuleName: "ExitFor", Text: forExit, AttributesKnownEmpty: true}, "Probe", nil, 10_000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 222 {
		t.Fatalf("nested ElseIf Exit For = %+v, %v; want Long 222 with only the nearest loop exited", got.Value, err)
	}

	const skipsLater = `Option Explicit
Public Function Probe() As Long
Dim i As Long
Dim total As Long
For i = 1 To 1
If i = 1 Then
total = total + 1
ElseIf i * 32767 * 32767 * 3 > 0 Then
total = total + 100
Else
total = total + 1000
total = total + 10000
End If
total = total + 10
Next i
Probe = total
End Function
`
	got, err = ExecuteFunction(t.Context(), Input{ProjectName: "Issue60", ModuleName: "Order", Text: skipsLater, AttributesKnownEmpty: true}, "Probe", nil, 10_000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 11 {
		t.Fatalf("first true ElseIf branch evaluated a later condition/body: %+v, %v; want Long 11", got.Value, err)
	}

	const functionExit = `Option Explicit
Public Function Probe(ByVal row As String) As Long
Dim i As Long
Dim total As Long
For i = 1 To Len(row)
If Mid$(row, i, 1) = "L" Then
total = total + 1
ElseIf Mid$(row, i, 1) = "?" Then
Probe = 42
Exit Function
Else
total = total + 100
End If
total = total + 10
Next i
Probe = total
End Function
`
	input := Input{ProjectName: "Issue60", ModuleName: "ExitFunction", Text: functionExit, AttributesKnownEmpty: true}
	got, err = ExecuteFunction(t.Context(), input, "Probe", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "L?L"}}, 10_000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 42 {
		t.Fatalf("ElseIf Exit Function = %+v, %v; want Long 42", got.Value, err)
	}

	const overflow = `Option Explicit
Public Function Probe(ByVal n As Long, ByVal m As Long) As Long
Dim i As Long
For i = 1 To 1
If n < 0 Then
Probe = 1
ElseIf m = 1 Then
Probe = n + m
End If
Next i
End Function
`
	overflowInput := Input{ProjectName: "Issue60", ModuleName: "Overflow", Text: overflow, AttributesKnownEmpty: true}
	_, err = ExecuteFunction(t.Context(), overflowInput, "Probe", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 1<<31 - 1}, {Kind: ExecutionArgumentLong, Long: 1}}, 10_000, ExecutionCheckRuntime)
	runtimeErr, ok := errors.AsType[*ExecutionError](err)
	start := strings.Index(overflow, "n + m") + 2
	if !ok || runtimeErr.Code != ExecutionOverflow || runtimeErr.Span.Source().Text() != overflow {
		checked, checkErr := Check(overflowInput)
		t.Fatalf("ElseIf overflow = %v; want guest Error 6 in source (check err=%v gaps=%+v violations=%+v)", err, checkErr, checked.Gaps, checked.Violations)
	}
	spanStart, spanEnd := runtimeErr.Span.Bounds()
	if spanStart != start || spanEnd != start+1 || overflow[spanStart:spanEnd] != "+" {
		t.Fatalf("ElseIf overflow span [%d,%d) = %q; want original +", spanStart, spanEnd, overflow[spanStart:spanEnd])
	}
}

func TestIssue60ChecksUnselectedBranchesAndRejectsOtherPlacements(t *testing.T) {
	const checkedBranches = `Option Explicit
Public Function Probe(ByVal n As Long) As Long
Dim i As Long
For i = 1 To 1
If True Then
Probe = Calc(1, 2)
ElseIf n = 1 Then
Probe = Calc(3, 4)
Else
Probe = Calc(5, 6)
End If
Next i
End Function
Private Function Calc(ByVal value As Long) As Long
Calc = value
End Function
`
	r := checked(t, checkedBranches)
	if len(r.Violations) != 3 || r.ir.coverage.complete() {
		t.Fatalf("unselected ElseIf branches were pruned: violations=%v gaps=%v", r.Violations, r.Gaps)
	}
	for i, call := range []string{"Calc(1, 2)", "Calc(3, 4)", "Calc(5, 6)"} {
		start, end := r.Violations[i].Span.Bounds()
		if r.Violations[i].Code != "compile.argument-count" || checkedBranches[start:end] != call {
			t.Fatalf("branch diagnostic %d = %+v, want %s", i, r.Violations[i], call)
		}
	}

	for _, tc := range []struct{ name, text string }{
		{"direct Do", "Option Explicit\nPublic Function Probe() As Long\nDim i As Long\nDo While i < 1\nIf i = 0 Then\nProbe = 1\nElseIf i = 1 Then\nProbe = 2\nEnd If\nLoop\nEnd Function\n"},
		{"nested If", "Option Explicit\nPublic Function Probe() As Long\nDim i As Long\nFor i = 1 To 1\nIf True Then\nIf False Then\nProbe = 1\nElseIf i = 0 Then\nProbe = 2\nEnd If\nEnd If\nNext i\nEnd Function\n"},
		{"Else after ElseIf", "Option Explicit\nPublic Function Probe() As Long\nDim i As Long\nFor i = 1 To 1\nIf True Then\nProbe = 1\nElse\nProbe = 2\nElseIf False Then\nProbe = 3\nEnd If\nNext i\nEnd Function\n"},
		{"colon body", "Option Explicit\nPublic Function Probe() As Long\nDim i As Long\nFor i = 1 To 1\nIf True Then\nProbe = 1 : Probe = 2\nElseIf False Then\nProbe = 3\nEnd If\nNext i\nEnd Function\n"},
		{"continued header", "Option Explicit\nPublic Function Probe() As Long\nDim i As Long\nFor i = 1 To 1\nIf i = _\n0 Then\nProbe = 1\nElseIf False Then\nProbe = 3\nEnd If\nNext i\nEnd Function\n"},
		{"malformed ElseIf", "Option Explicit\nPublic Function Probe() As Long\nDim i As Long\nFor i = 1 To 1\nIf True Then\nProbe = 1\nElseIf Then\nProbe = 2\nEnd If\nNext i\nEnd Function\n"},
		{"missing End If", "Option Explicit\nPublic Function Probe() As Long\nDim i As Long\nFor i = 1 To 1\nIf True Then\nProbe = 1\nElseIf False Then\nProbe = 2\nNext i\nEnd Function\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExecuteFunction(t.Context(), Input{ProjectName: "Issue60", ModuleName: "Unsupported", Text: tc.text, AttributesKnownEmpty: true}, "Probe", nil, 10_000, ExecutionCheckRuntime)
			if runtimeErr, ok := errors.AsType[*ExecutionError](err); !ok || runtimeErr.Code != ExecutionUnsupported {
				t.Fatalf("unsupported placement executed or lost classification: %v", err)
			}
		})
	}

	const wrongExit = "Option Explicit\nSub Probe()\nDim i As Long\nFor i = 1 To 1\nIf i = 0 Then\nExit For\nElseIf i = 1 Then\nExit Function\nEnd If\nNext i\nEnd Sub\n"
	r = checked(t, wrongExit)
	if !slices.Contains(codes(r), "compile.exit-procedure-mismatch") {
		t.Fatalf("wrong procedure Exit in ElseIf was not diagnosed: %v", codes(r))
	}
}
