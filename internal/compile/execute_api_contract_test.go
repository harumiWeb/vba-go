package compile

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestExecuteFunctionTypedArguments(t *testing.T) {
	input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: `Option Explicit
Public Function Echo(ByVal value As Long) As Long
Echo = value
End Function
`}
	result, err := ExecuteFunction(t.Context(), input, "Echo", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 42}}, 100, ExecutionCheckRuntime)
	if err != nil || result.Value.Type != "Long" || result.Value.Long != 42 {
		t.Fatalf("typed Long call = %+v, %v; want Long 42", result, err)
	}

	stringInput := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: `Option Explicit
Public Function Echo(ByVal value As String) As String
Echo = value
End Function
`}
	got, err := ExecuteFunction(t.Context(), stringInput, "Echo", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "A😀B"}}, 100, ExecutionCheckBasic)
	if err != nil || got.Value.Type != "String" || got.Value.String != "A😀B" {
		t.Fatalf("typed String call = %+v, %v; want UTF-8 A😀B", got, err)
	}

	pairInput := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: `Option Explicit
Public Function Measure(ByVal value As String, ByVal count As Long) As Long
Measure = Len(value) + count
End Function
`}
	got, err = ExecuteFunction(t.Context(), pairInput, "Measure", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "😀"}, {Kind: ExecutionArgumentLong, Long: 40}}, 100, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 42 {
		t.Fatalf("typed String/Long call = %+v, %v; want Long 42", got, err)
	}
}

func TestExecuteFunctionTwoLongArguments(t *testing.T) {
	input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: `Option Explicit
Public Function Sum2(ByVal a As Long, ByVal b As Long) As Long
Sum2 = a + b
End Function
Public Function Weighted(ByVal a As Long, ByVal b As Long) As Long
Weighted = a * 100 + b
End Function
`}
	for _, tc := range []struct {
		name string
		a, b int32
		want int32
	}{
		{name: "positive", a: 20, b: 22, want: 42},
		{name: "negative", a: -20, b: 2, want: -18},
		{name: "minimum boundary", a: -2147483648, b: 0, want: -2147483648},
		{name: "maximum boundary", a: 0, b: 2147483647, want: 2147483647},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
				got, err := ExecuteFunction(t.Context(), input, "Sum2", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: tc.a}, {Kind: ExecutionArgumentLong, Long: tc.b}}, 100, mode)
				if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
					t.Fatalf("mode %v: typed Long/Long call = %+v, %v; want Long %d", mode, got, err, tc.want)
				}
			}
		})
	}
	ordered, err := ExecuteFunction(t.Context(), input, "Weighted", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 7}, {Kind: ExecutionArgumentLong, Long: 35}}, 100, ExecutionCheckRuntime)
	if err != nil || ordered.Value.Type != "Long" || ordered.Value.Long != 735 {
		t.Fatalf("positional Long/Long order = %+v, %v; want Long 735", ordered, err)
	}

	unsupportedInput := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: `Option Explicit
Public Function Sum2(ByRef a As Long, ByVal b As Long) As Long
Sum2 = a + b
End Function
`}
	_, err = ExecuteFunction(t.Context(), unsupportedInput, "Sum2", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 20}, {Kind: ExecutionArgumentLong, Long: 22}}, 100, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionUnsupported {
		t.Fatalf("unsupported ByRef signature = %v; want unsupported execution", err)
	}
}

func TestExecuteFunctionTwoLongPreservesFailureContracts(t *testing.T) {
	const text = `Option Explicit
Public Function Sum2(ByVal a As Long, ByVal b As Long) As Long
Sum2 = a + b
End Function
`
	input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: text}
	arguments := []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 2147483647}, {Kind: ExecutionArgumentLong, Long: 1}}
	_, err := ExecuteFunction(t.Context(), input, "Sum2", arguments, 100, ExecutionCheckRuntime)
	spanStart := strings.Index(text, "+")
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionOverflow || !executionErr.Span.HasLocation() {
		t.Fatalf("overflow = %v; want guest Long overflow with source span", err)
	} else if start, end := executionErr.Span.Bounds(); start != spanStart || end != spanStart+len("+") {
		t.Fatalf("overflow span = [%d,%d); want [%d,%d)", start, end, spanStart, spanStart+len("+"))
	}

	_, err = ExecuteFunction(t.Context(), input, "Sum2", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 20}, {Kind: ExecutionArgumentLong, Long: 22}}, 1, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("budget = %v; want execution budget error", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ExecuteFunction(cancelled, input, "Sum2", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 20}, {Kind: ExecutionArgumentLong, Long: 22}}, 100, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionCancelled {
		t.Fatalf("cancellation = %v; want cancellation error", err)
	}

	for _, tc := range []struct {
		name string
		args []ExecutionArgument
		want ExecutionErrorCode
	}{
		{name: "wrong arity", args: []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 1}}, want: ExecutionUnsupported},
		{name: "unsupported order", args: []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 1}, {Kind: ExecutionArgumentString, String: "2"}}, want: ExecutionInvalidInput},
		{name: "wrong formal types", args: []ExecutionArgument{{Kind: ExecutionArgumentString, String: "1"}, {Kind: ExecutionArgumentLong, Long: 2}}, want: ExecutionUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExecuteFunction(t.Context(), input, "Sum2", tc.args, 100, ExecutionCheckRuntime)
			if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != tc.want {
				t.Fatalf("arguments %+v: got %v; want %s", tc.args, err, tc.want)
			}
		})
	}
}

func TestExecuteParameterlessFunctionTypedResult(t *testing.T) {
	data, err := os.ReadFile("testdata/answer-noarg.bas")
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: string(data)}
	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		result, err := ExecuteFunction(t.Context(), input, "Answer", nil, 100, mode)
		if err != nil || result.Value.Type != "Long" || result.Value.Long != 42 {
			t.Fatalf("mode %v: got %+v, %v; want typed Long 42", mode, result, err)
		}
	}

	const sumTo = `Option Explicit
Public Function SumTo(ByVal n As Long) As Long
Dim i As Long
Dim total As Long
For i = 1 To n
total = total + i
Next i
SumTo = total
End Function
`
	result, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: sumTo}, "SumTo", 100, 10000)
	if err != nil || result.Value.Type != "Long" || result.Value.Long != 5050 {
		t.Fatalf("existing Long wrapper: got %+v, %v; want Long 5050", result, err)
	}
}

func TestExecuteParameterlessFunctionPreservesCoverageArityAndEntryRules(t *testing.T) {
	data, err := os.ReadFile("testdata/answer-noarg.bas")
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: source}
	for _, tc := range []struct {
		name  string
		entry string
		args  []ExecutionArgument
	}{
		{name: "wrong arity", entry: "Answer", args: []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 1}}},
		{name: "unknown entry", entry: "Missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExecuteFunction(t.Context(), input, tc.entry, tc.args, 100, ExecutionCheckRuntime)
			if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionUnsupported {
				t.Fatalf("got %v; want unsupported entry/arity", err)
			}
		})
	}

	withUnsupportedUnreachableProcedure := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: source + `
Public Function Unused() As Long
Unused = UnverifiedIntrinsic(1)
End Function
`}
	_, err = ExecuteFunction(t.Context(), withUnsupportedUnreachableProcedure, "Answer", nil, 100, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionUnsupported {
		t.Fatalf("module-wide coverage gate returned %v; want unsupported", err)
	}

	zeroArgumentCallee := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: `Option Explicit
Public Function Answer() As Long
Answer = Helper()
End Function
Public Function Helper() As Long
Helper = 7
End Function
`}
	_, err = ExecuteFunction(t.Context(), zeroArgumentCallee, "Answer", nil, 100, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionUnsupported {
		t.Fatalf("called zero-argument Public Function returned %v; want unsupported", err)
	}
}

func TestExecuteParameterlessFunctionPreservesRuntimeSpanBudgetAndCancellation(t *testing.T) {
	const errorSource = `Option Explicit
Public Function Answer() As Long
Dim values(0 To 1) As Long
Answer = values(2)
End Function
`
	input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: errorSource}
	_, err := ExecuteFunction(t.Context(), input, "Answer", nil, 100, ExecutionCheckRuntime)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	start := strings.Index(errorSource, "values(2)")
	if !ok || executionErr.Code != ExecutionSubscriptOutOfRange || !executionErr.Span.HasLocation() {
		t.Fatalf("out-of-range access = %v; want guest runtime error with source span", err)
	}
	spanStart, spanEnd := executionErr.Span.Bounds()
	if executionErr.Span.Source().Text() != errorSource || spanStart != start || spanEnd != start+len("values(2)") {
		t.Fatalf("runtime span = [%d,%d); want [%d,%d)", spanStart, spanEnd, start, start+len("values(2)"))
	}

	_, err = ExecuteFunction(t.Context(), input, "Answer", nil, 1, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("budget result = %v; want budget error", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ExecuteFunction(cancelled, input, "Answer", nil, 100, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionCancelled {
		t.Fatalf("cancel result = %v; want cancelled", err)
	}
}

func TestExecuteFunctionCheckModePreservesLegacyProfiles(t *testing.T) {
	input := Input{ProjectName: "P", ModuleName: "M", AttributesKnownEmpty: true, Text: `Option Explicit
Public Function Measure(ByVal mode As Long) As Long
Dim value As Variant
If mode = 0 Then
Measure = VarType(value)
Else
value = ""
Measure = VarType(value)
End If
End Function
`}
	argument := []ExecutionArgument{{Kind: ExecutionArgumentLong}}
	for _, test := range []struct {
		name        string
		mode        ExecutionCheckMode
		want        ExecutionErrorCode
		wantSuccess bool
	}{
		{name: "basic Check", mode: ExecutionCheckBasic, want: ExecutionUnsupported},
		{name: "runtime check", mode: ExecutionCheckRuntime, wantSuccess: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := ExecuteFunction(t.Context(), input, "Measure", argument, 100, test.mode)
			if !test.wantSuccess {
				if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != test.want {
					t.Fatalf("mode %v returned result=%+v err=%v; want %s", test.mode, result, err, test.want)
				}
				return
			}
			if err != nil || result.Value.Type != "Long" || result.Value.Long != 0 {
				t.Fatalf("runtime mode returned result=%+v err=%v; want Long 0", result, err)
			}
		})
	}
}

func TestExecuteFunctionValidatesStringBeforeSource(t *testing.T) {
	input := Input{ProjectName: "P", ModuleName: "M", Text: "Option Explicit\nPublic Function", AttributesKnownEmpty: true}
	_, err := ExecuteFunction(t.Context(), input, "Missing", []ExecutionArgument{{Kind: ExecutionArgumentString, String: string([]byte{0xff})}}, 100, ExecutionCheckBasic)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionInvalidInput {
		t.Fatalf("invalid UTF-8 returned %v; want invalid-input before source diagnosis", err)
	}

	_, err = ExecuteFunction(t.Context(), input, "Missing", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "😀"}}, 1, ExecutionCheckBasic)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("String conversion budget returned %v; want budget before source diagnosis", err)
	}
}

func TestExecuteFunctionRejectsUnsupportedTypedArgumentLists(t *testing.T) {
	for _, arguments := range [][]ExecutionArgument{
		{{Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentString}},
		{{Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}},
		{{Kind: ExecutionArgumentString}, {Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}},
		{{Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentString}, {Kind: ExecutionArgumentLong}},
		{{Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentString}},
		{{Kind: ExecutionArgumentString}, {Kind: ExecutionArgumentString}, {Kind: ExecutionArgumentString}},
		{{Kind: 99}},
	} {
		_, err := ExecuteFunction(t.Context(), Input{}, "Entry", arguments, 100, ExecutionCheckRuntime)
		if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionInvalidInput {
			t.Errorf("arguments %+v returned %v; want invalid-input", arguments, err)
		}
	}
}

func TestExecuteFunctionRejectsEmptySourceWithStringPair(t *testing.T) {
	arguments := []ExecutionArgument{{Kind: ExecutionArgumentString}, {Kind: ExecutionArgumentString}}
	got, err := ExecuteFunction(t.Context(), Input{}, "Entry", arguments, 100, ExecutionCheckRuntime)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if got != (ExecutionResult{}) || !ok || executionErr.Code != ExecutionUnsupported ||
		executionErr.Err.Error() != "source has incomplete bound facts" {
		t.Fatalf("empty source with String pair: result=%+v error=%v", got, err)
	}
	start, end := executionErr.Span.Bounds()
	if !executionErr.Span.HasLocation() || start != 0 || end != 0 {
		t.Fatalf("empty source diagnostic span: %v", executionErr.Span)
	}
	t.Logf("code=%s class=%s message=%q span=[%d,%d) used=%d", executionErr.Code, executionErr.Code, executionErr.Err, start, end, got.Instructions)
}
