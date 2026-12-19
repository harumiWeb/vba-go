package compile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const issue64Grace = `Option Explicit
Public Function Main(ByVal days As Long) As Long
    If days > GraceDays() Then
        Main = 1
    Else
        Main = 0
    End If
End Function
Private Function GraceDays() As Long
    GraceDays = 7
End Function
`

func TestIssue64ParameterlessPrivateLong(t *testing.T) {
	input := Input{ProjectName: "Issue64", ModuleName: "Grace", AttributesKnownEmpty: true, Text: issue64Grace}
	for _, tc := range []struct{ days, want int32 }{
		{-1, 0}, {0, 0}, {1, 0}, {7, 0}, {8, 1}, {2147483647, 1},
	} {
		got, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: tc.days}}, 1000, ExecutionCheckRuntime)
		if err != nil || got.Value.Long != tc.want {
			t.Fatalf("Main(%d) = %+v, %v; want %d", tc.days, got, err, tc.want)
		}
	}
}

func TestIssue64ParameterlessCallBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"public helper", "Private Function", "Public Function"},
		{"bare identifier", "days > GraceDays()", "days > GraceDays"},
		{"wrong arity", "days > GraceDays()", "days > GraceDays(1)"},
		{"non-Long result", "Function GraceDays() As Long", "Function GraceDays() As Boolean"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := Input{ProjectName: "Issue64", ModuleName: "Grace", AttributesKnownEmpty: true, Text: strings.Replace(issue64Grace, tc.old, tc.replacement, 1)}
			_, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 8}}, 1000, ExecutionCheckRuntime)
			if err == nil {
				t.Fatal("unsupported call was accepted")
			}
		})
	}
}

func TestIssue64ParameterlessCallFramesAndLimits(t *testing.T) {
	const body = `Option Explicit
Public Function Main() As Long
    Main = StepOnce() + StepOnce()
End Function
Private Function StepOnce() As Long
    Dim n As Long
    n = n + 1
    StepOnce = n
End Function
`
	input := Input{ProjectName: "Issue64", ModuleName: "Frame", AttributesKnownEmpty: true, Text: body}
	got, err := ExecuteFunction(t.Context(), input, "Main", nil, 1000, ExecutionCheckRuntime)
	if err != nil || got.Value.Long != 2 {
		t.Fatalf("two fresh frames = %+v, %v; want Long 2", got, err)
	}
	fail := func(ctx context.Context, text string, budget uint64, want ExecutionErrorCode, span string) {
		t.Helper()
		input.Text = text
		_, err := ExecuteFunction(ctx, input, "Main", nil, budget, ExecutionCheckRuntime)
		executionErr, ok := errors.AsType[*ExecutionError](err)
		if !ok || executionErr.Code != want {
			t.Fatalf("got %v; want %v", err, want)
		}
		if span != "" && mustSpanText(t, executionErr.Span) != span {
			t.Fatalf("got span %v; want %q", executionErr.Span, span)
		}
	}
	fail(t.Context(), body, 1, ExecutionBudget, "")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	fail(cancelled, body, 1000, ExecutionCancelled, "")
	var chain strings.Builder
	chain.WriteString("Option Explicit\nPublic Function Main() As Long\nMain = Helper0()\nEnd Function\n")
	for i := range 130 {
		fmt.Fprintf(&chain, "Private Function Helper%d() As Long\nHelper%d = Helper%d()\nEnd Function\n", i, i, i+1)
	}
	chain.WriteString("Private Function Helper130() As Long\nHelper130 = 1\nEnd Function\n")
	fail(t.Context(), chain.String(), 100000, ExecutionCallDepthLimit, "")
	fail(t.Context(), strings.Replace(body, "n = n + 1", "n = 10000\n    n = n * 10000\n    n = n * 10000", 1), 1000, ExecutionOverflow, "*")
}
