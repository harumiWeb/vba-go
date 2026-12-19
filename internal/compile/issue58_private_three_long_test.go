package compile

import (
	"errors"
	"strings"
	"testing"
)

const issue58LeaveBalanceSource = `Option Explicit
Public Function Main(ByVal actual As Long, ByVal expected As Long) As Long
    Main = Balance(actual, 12, expected)
End Function
Private Function Balance(ByVal brought As Long, ByVal earned As Long, ByVal used As Long) As Long
    Balance = brought + earned - used
End Function
`

func TestIssue58PrivateThreeLongCallExecutesPositionally(t *testing.T) {
	input := Input{ProjectName: "Issue58", ModuleName: "LeaveModule", Text: issue58LeaveBalanceSource, AttributesKnownEmpty: true}
	result, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{
		{Kind: ExecutionArgumentLong, Long: 4}, {Kind: ExecutionArgumentLong, Long: 7},
	}, 10000, ExecutionCheckRuntime)
	if err != nil || result.Value.Type != "Long" || result.Value.Long != 9 {
		t.Fatalf("leave calculation = %+v, %v; want Long 9", result, err)
	}

	for _, tc := range []struct {
		name, expression string
		want             int32
	}{
		{"position-order", "Encode(1, 2, 3)", 123},
		{"swap-first-two", "Encode(2, 1, 3)", 213},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := `Option Explicit
Public Function Main(ByVal unused As Long, ByVal other As Long) As Long
    Main = ` + tc.expression + `
End Function
Private Function Encode(ByVal hundreds As Long, ByVal tens As Long, ByVal ones As Long) As Long
    Encode = hundreds * 100 + tens * 10 + ones
End Function
`
			got, err := ExecuteFunction(t.Context(), Input{ProjectName: "Issue58", ModuleName: "OrderModule", Text: text, AttributesKnownEmpty: true}, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}}, 10000, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
				t.Fatalf("positional result = %+v, %v; want Long %d", got, err, tc.want)
			}
		})
	}
}

func TestIssue58PrivateThreeLongArgumentsAreByVal(t *testing.T) {
	text := `Option Explicit
Public Function Main(ByVal incoming As Long, ByVal unused As Long) As Long
Dim callerValue As Long
Dim ignored As Long
callerValue = incoming
ignored = Change(callerValue, 20, 30)
Main = callerValue
End Function
Private Function Change(ByVal first As Long, ByVal second As Long, ByVal third As Long) As Long
first = 100
second = 200
third = 300
Change = first + second + third
End Function
`
	got, err := ExecuteFunction(t.Context(), Input{ProjectName: "Issue58", ModuleName: "ByValModule", Text: text, AttributesKnownEmpty: true}, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 5}, {Kind: ExecutionArgumentLong}}, 10000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 5 {
		t.Fatalf("caller value after helper assignment = %+v, %v; want unchanged Long 5", got, err)
	}
}

func TestIssue58RejectsUnsupportedThreeLongCallShapes(t *testing.T) {
	base := `Option Explicit
Public Function Main(ByVal first As Long, ByVal second As Long) As Long
    Main = Balance(ACTUALS)
End Function
PRIVATE_DECL
    Balance = a + b - c
End Function
`
	for _, tc := range []struct {
		name, actuals, declaration string
		want                       ExecutionErrorCode
	}{
		{"missing", "first, second", "Private Function Balance(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long", ExecutionInvalidInput},
		{"extra", "first, second, 1, 2", "Private Function Balance(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long", ExecutionInvalidInput},
		{"named", "c:=second, a:=first, b:=1", "Private Function Balance(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long", ExecutionUnsupported},
		{"wrong-type", `first, "x", second`, "Private Function Balance(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long", ExecutionUnsupported},
		{"byref-formal", "first, 1, second", "Private Function Balance(ByVal a As Long, ByRef b As Long, ByVal c As Long) As Long", ExecutionUnsupported},
		{"optional-formal", "first, 1, second", "Private Function Balance(ByVal a As Long, Optional ByVal b As Long = 0, ByVal c As Long) As Long", ExecutionUnsupported},
		{"array-formal", "first, 1, second", "Private Function Balance(ByVal a As Long, ByVal b() As Long, ByVal c As Long) As Long", ExecutionUnsupported},
		{"public-helper", "first, 1, second", "Public Function Balance(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long", ExecutionUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.ReplaceAll(base, "ACTUALS", tc.actuals)
			text = strings.ReplaceAll(text, "PRIVATE_DECL", tc.declaration)
			input := Input{ProjectName: "Issue58", ModuleName: "BoundaryModule", Text: text, AttributesKnownEmpty: true}
			_, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 4}, {Kind: ExecutionArgumentLong, Long: 7}}, 10000, ExecutionCheckRuntime)
			var executionErr *ExecutionError
			if !errors.As(err, &executionErr) || executionErr.Code != tc.want {
				t.Fatalf("unsupported shape error = %v; want %s", err, tc.want)
			}
		})
	}
}

func TestIssue58OverflowUsesHelperOperatorSpan(t *testing.T) {
	text := `Option Explicit
Public Function Main(ByVal value As Long, ByVal unused As Long) As Long
    Main = Balance(value, 1, 0)
End Function
Private Function Balance(ByVal brought As Long, ByVal earned As Long, ByVal used As Long) As Long
    Balance = brought + earned - used
End Function
`
	_, err := ExecuteFunction(t.Context(), Input{ProjectName: "Issue58", ModuleName: "OverflowModule", Text: text, AttributesKnownEmpty: true}, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 2147483647}, {Kind: ExecutionArgumentLong}}, 10000, ExecutionCheckRuntime)
	var executionErr *ExecutionError
	operator := strings.Index(text, "+")
	if !errors.As(err, &executionErr) || executionErr.Code != ExecutionOverflow || !executionErr.Span.HasLocation() {
		t.Fatalf("helper overflow = %v; want guest overflow with source location", err)
	}
	start, end := executionErr.Span.Bounds()
	if executionErr.Span.Source().Text()[start:end] != "+" || start != operator {
		t.Fatalf("overflow location = [%d,%d), source %q; want helper + at %d", start, end, executionErr.Span.Source().Text()[start:end], operator)
	}
}

// Issue 67 admits this former upper-bound control as a selected entry.
func TestIssue58PublicThreeLongSourceExecutesAsEntry(t *testing.T) {
	input := Input{ProjectName: "Issue58", ModuleName: "PublicModule", AttributesKnownEmpty: true, Text: `Option Explicit
Public Function Main(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long
Main = a + b + c
End Function
`}
	got, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{
		{Kind: ExecutionArgumentLong, Long: 1}, {Kind: ExecutionArgumentLong, Long: 2}, {Kind: ExecutionArgumentLong, Long: 3},
	}, 1000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 6 {
		t.Fatalf("three public inputs = %+v, %v; want Long 6", got, err)
	}
}

func TestIssue58PrivateThreeLongFunctionIsNotVisibleAcrossModules(t *testing.T) {
	project, err := NewProjectWithReferenceNames("Issue58", []ModuleInput{
		{Name: "Consumer", AttributesKnownEmpty: true, Text: `Option Explicit
Public Function Main(ByVal first As Long, ByVal second As Long) As Long
    Main = Provider.Balance(first, 12, second)
End Function
`},
		{Name: "Provider", AttributesKnownEmpty: true, Text: `Option Explicit
Private Function Balance(ByVal brought As Long, ByVal earned As Long, ByVal used As Long) As Long
    Balance = brought + earned - used
End Function
`},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := CheckProject(project)
	if err != nil || len(checked.Modules) != 2 {
		t.Fatalf("CheckProject = %+v, %v", checked, err)
	}
	consumer := checked.Modules[0].Result
	if len(consumer.Calls) != 0 || len(consumer.Violations) != 0 {
		t.Fatalf("cross-module Private target gained a checked call or violation: %+v", consumer)
	}
	for _, gap := range consumer.Gaps {
		if gap.Code == "compile.call-lookup-unverified" && strings.Contains(gap.Message, "Private procedure is not accessible") {
			return
		}
	}
	t.Fatalf("cross-module Private call lacks its access boundary gap: %+v", consumer.Gaps)
}
