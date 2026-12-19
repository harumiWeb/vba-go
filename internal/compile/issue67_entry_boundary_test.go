package compile

import (
	"errors"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
)

const issue67BoundaryFunction = `Public Function Combine(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long
    Combine = a * 100 + b * 10 + c
End Function
`

func TestIssue67EntryAndPrivateByValCall(t *testing.T) {
	args := [3]ExecutionArgument{
		{Kind: ExecutionArgumentLong, Long: 2},
		{Kind: ExecutionArgumentLong, Long: 3},
		{Kind: ExecutionArgumentLong, Long: 4},
	}
	const caller = `Public Function Transform(ByVal first As Long, ByVal second As Long, ByVal third As Long) As Long
    Dim resultValue As Long
    resultValue = UpdateValues(first, first, third)
    Transform = first * 1000 + second * 100 + third * 10 + resultValue
End Function
Private Function UpdateValues(ByVal x As Long, ByVal y As Long, ByVal z As Long) As Long
    x = 9
    y = y + 1
    z = z + 2
    UpdateValues = x + y * 10 + z
End Function
`
	for _, tc := range []struct {
		entry, body string
		want        int32
	}{
		{"Combine", issue67BoundaryFunction, 234},
		{"Transform", caller, 2385}, // Caller retains 2340, callee returns 9 + 30 + 6.
	} {
		t.Run(tc.entry, func(t *testing.T) {
			input := Input{ProjectName: "Boundary", ModuleName: "Provider", Text: "Option Explicit\n" + tc.body, AttributesKnownEmpty: true}
			values := args
			got, err := ExecuteFunction(t.Context(), input, tc.entry, values[:], 1000, ExecutionCheckRuntime)
			if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: tc.want}) || got.Instructions == 0 || values != args {
				t.Fatalf("%s = %+v, %v, inputs %+v; want Long %d and unchanged arguments", tc.entry, got, err, values, tc.want)
			}
		})
	}
}

func TestIssue67EntryOnlyCallCoverage(t *testing.T) {
	const prefix = `Option Explicit
Public Function Main(ByVal first As Long, ByVal second As Long) As Long
    Dim answer As Long
    answer = `
	const suffix = "\n    Main = answer\nEnd Function\n"
	args := []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 1}, {Kind: ExecutionArgumentLong, Long: 2}}
	for _, tc := range []struct{ name, actuals string }{
		{"positional", "first, second, 3"},
		{"missing", "first, second"},
		{"extra", "first, second, 3, 4"},
		{"named", "c:=3, b:=second, a:=first"},
		{"unknown label", "first, second, other:=3"},
		{"string", `first, "x", 3`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := "Combine(" + tc.actuals + ")"
			input := Input{ProjectName: "Boundary", ModuleName: "Consumer", Text: prefix + call + suffix + issue67BoundaryFunction, AttributesKnownEmpty: true}
			local, err := Check(input)
			if err != nil {
				t.Fatal(err)
			}
			requireIssue67PendingCall(t, local, local.ir.source, local.ir.source, call)
			got, err := ExecuteFunction(t.Context(), input, "Main", args, 1, ExecutionCheckRuntime)
			execution, ok := errors.AsType[*ExecutionError](err)
			if !ok || execution.Code != ExecutionUnsupported || got != (ExecutionResult{}) {
				t.Fatalf("%s = %+v, %v; want unsupported before execution", call, got, err)
			}
			start, end := execution.Span.Bounds()
			if !execution.Span.HasLocation() || execution.Span.Source().Text() != input.Text || start != len(prefix) || end != start+len(call) {
				t.Fatalf("execution span [%d,%d); want original %s", start, end, call)
			}

			qualified := "Provider." + call
			project, err := NewProjectWithReferenceNames("Boundary", []ModuleInput{
				{Name: "Consumer", Text: prefix + qualified + suffix, AttributesKnownEmpty: true},
				{Name: "Provider", Text: "Option Explicit\n" + issue67BoundaryFunction, AttributesKnownEmpty: true},
			}, []string{"VBA"})
			if err != nil {
				t.Fatal(err)
			}
			checked, err := CheckProject(project)
			if err != nil || len(checked.Modules) != 2 || len(checked.Violations) != 0 {
				t.Fatalf("CheckProject = %+v, %v", checked, err)
			}
			consumer, provider := checked.Modules[0], checked.Modules[1]
			requireIssue67PendingCall(t, consumer.Result, consumer.Source, provider.Source, qualified)
			if !provider.Result.ir.coverage.complete() || len(consumer.Result.ValueAssignments) != 1 || !consumer.Result.ValueAssignments[0].FunctionResult {
				t.Fatalf("unexpected provider coverage or checked consumer assignment: %+v", checked)
			}
		})
	}
}

func requireIssue67PendingCall(t *testing.T, r Result, caller, target source.Snapshot, expression string) {
	t.Helper()
	if len(r.Violations) != 0 || len(r.Calls) != 1 || r.ir.coverage.complete() || len(r.ir.coverage.holes) == 0 {
		t.Fatalf("want one resolved but incomplete call and no proved violation: %+v", r)
	}
	call := r.Calls[0]
	start, end := call.Span.Bounds()
	if call.Member.Text != "Combine" || call.Declaration.Span.Source() != target || call.Span.Source() != caller ||
		start != strings.Index(caller.Text(), expression) || end != start+len(expression) || len(call.parameters) != 3 ||
		call.ArgumentsChecked || call.argumentsAssociated || len(call.Arguments) != 0 || len(call.associations) != 0 {
		t.Fatalf("unexpected declaration, call span or argument evidence for %s: %+v", expression, call)
	}
	for _, gap := range r.Gaps {
		if gap.Kind == diagnostic.Incomplete && gap.Reason == diagnostic.Unsupported && gap.Span == call.Span {
			return
		}
	}
	t.Fatalf("missing unsupported gap at %s: %+v", expression, r.Gaps)
}

func TestIssue67EntryOnlySelfCallSpan(t *testing.T) {
	const header = "Option Explicit\nPublic Function Combine(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long\n"
	args := []ExecutionArgument{{Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}, {Kind: ExecutionArgumentLong}}
	for _, expression := range []string{"Combine()", "Combine(a, b)", "Combine(a, b, c, 4)"} {
		t.Run(expression, func(t *testing.T) {
			const prefix = header + "    Combine = "
			input := Input{ProjectName: "Boundary", ModuleName: "Provider", Text: prefix + expression + "\nEnd Function\n", AttributesKnownEmpty: true}
			got, err := ExecuteFunction(t.Context(), input, "Combine", args, 1, ExecutionCheckRuntime)
			execution, ok := errors.AsType[*ExecutionError](err)
			if !ok || execution.Code != ExecutionUnsupported || got != (ExecutionResult{}) {
				t.Fatalf("%s = %+v, %v; want unsupported without execution", expression, got, err)
			}
			start, end := execution.Span.Bounds()
			if !execution.Span.HasLocation() || execution.Span.Source().Text() != input.Text || start != len(prefix) || end != start+len(expression) {
				t.Fatalf("self call span [%d,%d); want original %s", start, end, expression)
			}
		})
	}
}

func TestIssue67EntryOnlyCallPreservesEarlierFailure(t *testing.T) {
	const prefix = "Option Explicit\nPublic Function Main() As Long\n    Dim answer As Long\n    "
	const first = "answer = UnknownValue(1)"
	const suffix = "\n    Main = Combine(1, 2)\nEnd Function\n" + issue67BoundaryFunction
	input := Input{ProjectName: "Boundary", ModuleName: "Consumer", Text: prefix + first + suffix, AttributesKnownEmpty: true}
	got, err := ExecuteNoArgumentEntry(t.Context(), input, "Main", 1000)
	execution, ok := errors.AsType[*ExecutionError](err)
	if !ok || execution.Code != ExecutionUnsupported || got != nil {
		t.Fatalf("earlier incomplete assignment = %+v, %v", got, err)
	}
	start, end := execution.Span.Bounds()
	if start != len(prefix) || end != start+len(first) || execution.Span.Source().Text() != input.Text {
		t.Fatalf("earlier assignment lost priority: [%d,%d)", start, end)
	}

	input.Text = prefix + "Dim answer As Long" + suffix
	got, err = ExecuteNoArgumentEntry(t.Context(), input, "Main", 1000)
	if execution, ok := errors.AsType[*ExecutionError](err); !ok || execution.Code != ExecutionInvalidInput || got != nil {
		t.Fatalf("independent duplicate local = %+v, %v; want invalid input", got, err)
	}
}
