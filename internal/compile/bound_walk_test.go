package compile

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestBoundOperationWalkerVisitsNestedExpressionChildren(t *testing.T) {
	makeCall := func() *boundCall { return &boundCall{} }
	calls := []*boundCall{makeCall(), makeCall(), makeCall(), makeCall(), makeCall(), makeCall(), makeCall(), makeCall(), makeCall(), makeCall()}
	callExpression := func(call *boundCall) boundValue { return boundValue{call: call} }
	arrayExpression := func(call *boundCall) boundValue {
		return boundValue{array: &boundArrayElement{index: callExpression(call)}}
	}
	operation := boundOperation{
		assignment: &boundAssignment{
			target: boundLocation{array: &boundArrayElement{index: callExpression(calls[0])}},
			value:  boundValue{intrinsic: intrinsic.MidString, arguments: []boundValue{callExpression(calls[1]), arrayExpression(calls[2])}},
		},
		call: calls[3],
		branch: &boundIf{
			condition: callExpression(calls[5]),
			then:      []boundOperation{{assignment: &boundAssignment{value: callExpression(calls[6])}}},
			otherwise: []boundOperation{{call: calls[7]}},
		},
		loop: &boundFor{
			start: boundForExpression{value: callExpression(calls[9])},
		},
	}
	operation.call.arguments = []boundArgument{{value: arrayExpression(calls[4]), passingMode: syntax.ByRef}}
	calls[7].arguments = []boundArgument{{value: callExpression(calls[8])}}
	got := operationCalls(operation)
	if !slices.Equal(got, calls) {
		t.Fatalf("walked calls = %v; want every IR child in traversal order %v", got, calls)
	}
}

func TestBoundCallGraphIncludesCallsInNestedExpressionChildren(t *testing.T) {
	for _, test := range []struct {
		name, source string
		entry        string
		argument     int32
		stringInput  string
		want         int32
		supported    bool
	}{
		{
			name: "Mid start argument inside Len",
			source: `Option Explicit
Public Function Entry(ByVal value As String) As Long
Entry = Len(Mid$(value, StartAt(1), 1))
End Function
Private Function StartAt(ByVal position As Long) As Long
StartAt = position
End Function
`,
			entry: "Entry", stringInput: "abc", want: 1, supported: true,
		},
		{
			name: "array read and assignment indices",
			source: `Option Explicit
Public Function Entry(ByVal value As Long) As Long
Dim values(0 To 1) As Long
values(StartAt(0)) = value
Entry = values(StartAt(0))
End Function
Private Function StartAt(ByVal index As Long) As Long
StartAt = index
End Function
`,
			entry: "Entry", argument: 17, want: 17, supported: true,
		},
		{
			name: "ByRef array actual index",
			source: `Option Explicit
Public Function Entry(ByVal value As Long) As Long
Dim values(0 To 1) As Long
values(0) = value
Call Touch(values(StartAt(0)))
Entry = values(0)
End Function
Private Function StartAt(ByVal index As Long) As Long
StartAt = index
End Function
Private Sub Touch(ByRef target As Long)
target = target + 1
End Sub
`,
			entry: "Entry", argument: 40, want: 41,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: test.source, AttributesKnownEmpty: true}
			checked, err := Check(input)
			if err != nil || checked.ir == nil {
				t.Fatalf("nested call case lacks complete bound facts: gaps=%+v violations=%+v err=%v", checked.Gaps, checked.Violations, err)
			}
			if !test.supported {
				if checked.ir.coverage.complete() {
					t.Fatal("unsupported ByRef array index expression was silently promoted")
				}
				_, err := runSumTo(t, test.source, test.entry, test.argument, 10_000)
				executionErr, ok := errors.AsType[*ExecutionError](err)
				if !ok || executionErr.Code != ExecutionUnsupported || !executionErr.Span.HasLocation() {
					t.Fatalf("unsupported ByRef index did not remain explicitly incomplete: %v", err)
				}
				return
			}
			if !checked.ir.coverage.complete() {
				t.Fatalf("supported nested call case has incomplete bound facts: gaps=%+v violations=%+v holes=%+v", checked.Gaps, checked.Violations, checked.ir.coverage.holes)
			}
			var got ExecutionResult
			if test.stringInput != "" {
				got, err = ExecuteStringLongFunction(context.Background(), input, test.entry, test.stringInput, 10_000)
			} else {
				got, err = runSumTo(t, test.source, test.entry, test.argument, 10_000)
			}
			if err != nil || got.Value.Long != test.want {
				t.Fatalf("nested call did not execute through the call graph: result=%+v err=%v; want %d", got, err, test.want)
			}
		})
	}
}
