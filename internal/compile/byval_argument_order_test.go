package compile

import (
	"errors"
	"testing"
)

func TestItem220NamedByValArgumentsEvaluateInFormalOrder(t *testing.T) {
	for _, test := range []struct {
		name, actuals string
		wantCode      ExecutionErrorCode
		wantSpan      string
	}{
		{"source-reversed-overflow-first-formal", "Pair(second:=values(9), first:=unused + 1)", ExecutionOverflow, "+"},
		{"source-reversed-subscript-first-formal", "Pair(second:=unused + 1, first:=values(9))", ExecutionSubscriptOutOfRange, "values(9)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			text := `Option Explicit
Public Function Entry(ByVal unused As Long) As Long
Dim values(0 To 1) As Long
Entry = ` + test.actuals + `
End Function
Private Function Pair(ByVal first As Long, ByVal second As Long) As Long
Pair = first + second
End Function
`
			checked, checkErr := Check(Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: text, AttributesKnownEmpty: true})
			if checkErr != nil || checked.ir == nil || !checked.ir.coverage.complete() {
				t.Fatalf("reproducer does not have complete bound facts: gaps=%+v violations=%+v err=%v", checked.Gaps, checked.Violations, checkErr)
			}
			_, err := runSumTo(t, text, "Entry", int32(1<<31-1), 10_000)
			executionErr, ok := errors.AsType[*ExecutionError](err)
			if !ok || executionErr.Code != test.wantCode || mustSpanText(t, executionErr.Span) != test.wantSpan {
				t.Fatalf("named ByVal actuals must evaluate in formal order: %v", err)
			}
		})
	}
}

func TestItem220NamedAndPositionalByValAssociations(t *testing.T) {
	for _, test := range []struct {
		name, actuals string
		want          int32
	}{
		{"positional", "Pair(3, 9)", 39},
		{"named-reversed", "Pair(second:=9, first:=3)", 39},
	} {
		t.Run(test.name, func(t *testing.T) {
			text := `Option Explicit
Public Function Entry(ByVal unused As Long) As Long
Entry = ` + test.actuals + `
End Function
Private Function Pair(ByVal first As Long, ByVal second As Long) As Long
Pair = first * 10 + second
End Function
`
			result, err := runSumTo(t, text, "Entry", 0, 10_000)
			if err != nil || result.Value.Long != test.want {
				t.Fatalf("%s actual association: result=%+v err=%v; want %d", test.name, result, err, test.want)
			}
		})
	}
}
