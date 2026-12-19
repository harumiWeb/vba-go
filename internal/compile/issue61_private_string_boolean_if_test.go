package compile

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const issue61BlankFieldSource = `Option Explicit
Public Function Main(ByVal row As String) As Long
    If BlankField(row) Then
        Main = 1
    Else
        Main = 0
    End If
End Function
Private Function BlankField(ByVal token As String) As Boolean
    BlankField = Len(Trim$(token)) = 0
End Function
`

// Expectations follow the pinned MS-VBAL Revision 3.0 contract for parameter
// declarations, invocation arguments, argument lists, and If statements
// (5.3.1.5, 5.3.1.11, 5.4.2.8, 5.6.13, 5.6.13.1, 5.6.13.2). The existing
// Len/Trim runtime slice is reused; these internal results are not Office observations.

func issue61Input(text string) Input {
	return Input{ProjectName: "Issue61", ModuleName: "BlankFieldModule", Text: text, AttributesKnownEmpty: true}
}

func TestIssue61PrivateStringBooleanIfTypedExecutionAndBinding(t *testing.T) {
	input := issue61Input(issue61BlankFieldSource)
	checked, err := checkRuntime(input)
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() || len(checked.Gaps) != 0 || len(checked.Violations) != 0 {
		t.Fatalf("runtime check incomplete: violations=%+v gaps=%+v err=%v", checked.Violations, checked.Gaps, err)
	}
	branch := checked.ir.procedures[0].operations[0].branch
	if branch == nil || branch.condition.typ != "Boolean" || branch.condition.call == nil || branch.conversion == nil || branch.conversion.from != "Boolean" {
		t.Fatalf("Block If did not retain the checked Boolean call: %+v", branch)
	}
	call := branch.condition.call
	formal := checked.ir.symbols[call.arguments[0].parameter.id]
	if !checked.ir.symbols[call.target].private || formal.typ.Text != "String" || formal.passingMode != syntax.ByVal || call.arguments[0].value.typ != "String" || call.arguments[0].fact.SourceType != "String" || call.arguments[0].parameter.site.Text != "token" {
		t.Fatalf("bound String call formal/actual = %+v; want positional String ByVal", call.arguments[0])
	}
	for _, tc := range []struct {
		name string
		span interface {
			Bounds() (int, int)
			HasLocation() bool
		}
		want string
	}{
		{"call", call.fact.Span, "BlankField(row)"},
		{"actual", call.arguments[0].fact.Expression.Span, "row"},
		{"formal", call.arguments[0].parameter.site.Span, "token"},
	} {
		start, end := tc.span.Bounds()
		if !tc.span.HasLocation() || input.Text[start:end] != tc.want {
			t.Fatalf("%s span = [%d,%d) %q, want %q", tc.name, start, end, input.Text[start:end], tc.want)
		}
	}
	programs, entry, err := prepareCallableModule(checked.ir, "Main")
	if err != nil {
		t.Fatal(err)
	}
	if countCallFunctionInstructions(programs[entry].Code) != 1 {
		t.Fatal("expected exactly one lowered helper call")
	}
	for _, tc := range []struct {
		value string
		want  int32
	}{{"", 1}, {"   ", 1}, {" A ", 0}, {"0", 0}, {"日本語", 0}} {
		for repeat := 0; repeat < 2; repeat++ {
			got, runErr := ExecuteStringRuntimeFunction(t.Context(), input, "Main", tc.value, 10000)
			if runErr != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
				t.Fatalf("Main(%q) = %+v, %v; want Long %d", tc.value, got.Value, runErr, tc.want)
			}
		}
	}
}

func TestIssue61LongActualAtStringFormalIsATypeMismatch(t *testing.T) {
	text := `Option Explicit
Public Function Main(ByVal count As Long) As Long
    If BlankField(count) Then
        Main = 1
    End If
End Function
Private Function BlankField(ByVal token As String) As Boolean
    BlankField = (token = "")
End Function
`
	result, err := Check(issue61Input(text))
	if err != nil || len(result.Violations) != 1 || result.Violations[0].Code != "compile.argument-type" || len(result.Calls) != 1 {
		t.Fatalf("Long actual/String formal check = %+v, %v; want explicit type mismatch", result, err)
	}
	start, end := result.Violations[0].Span.Bounds()
	if text[start:end] != "count" {
		t.Fatalf("type mismatch span = %q, want count", text[start:end])
	}
}

func TestIssue61PrivateStringBooleanHelperBoundariesAndErrors(t *testing.T) {
	// Not with a checked String helper has positive coverage in Issue #66.
	for _, tc := range []struct {
		name, header, call string
		wantCode           diagnostic.Code
	}{
		{"byref", "Private Function BlankField(ByRef token As String) As Boolean", `BlankField(row)`, "compile.unsupported"},
		{"optional", "Private Function BlankField(Optional ByVal token As String) As Boolean", `BlankField(row)`, "compile.unsupported"},
		{"public", "Public Function BlankField(ByVal token As String) As Boolean", `BlankField(row)`, "compile.call-arguments-unverified"},
		{"named", "Private Function BlankField(ByVal token As String) As Boolean", `BlankField(token:=row)`, "compile.if-condition-unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(issue61BlankFieldSource, "If BlankField(row) Then", "If "+tc.call+" Then", 1)
			text = strings.Replace(text, "Private Function BlankField(ByVal token As String) As Boolean", tc.header, 1)
			checked, err := Check(issue61Input(text))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, gap := range checked.Gaps {
				if gap.Code == tc.wantCode {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing boundary %s: gaps=%+v violations=%+v", tc.wantCode, checked.Gaps, checked.Violations)
			}
			_, runErr := ExecuteStringRuntimeFunction(t.Context(), issue61Input(text), "Main", "", 10000)
			var execution *ExecutionError
			if !errors.As(runErr, &execution) || execution.Code != ExecutionUnsupported {
				t.Fatalf("boundary execution error = %v; want unsupported", runErr)
			}
		})
	}
	for _, tc := range []struct {
		name, body string
	}{
		{"call-statement", "    Call BlankField(row)\n    Main = 0"},
		{"value-assignment", "    Main = BlankField(row)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(issue61BlankFieldSource, "    If BlankField(row) Then\n        Main = 1\n    Else\n        Main = 0\n    End If", tc.body, 1)
			checked, err := Check(issue61Input(text))
			if err != nil {
				t.Fatal(err)
			}
			if checked.ir == nil || checked.ir.coverage.complete() || len(checked.Gaps) == 0 {
				t.Fatalf("%s context became complete: coverage=%+v gaps=%+v", tc.name, checked.ir, checked.Gaps)
			}
			_, runErr := ExecuteStringRuntimeFunction(t.Context(), issue61Input(text), "Main", "", 10000)
			var execution *ExecutionError
			if !errors.As(runErr, &execution) || execution.Code != ExecutionUnsupported {
				t.Fatalf("%s execution error = %v; want unsupported", tc.name, runErr)
			}
		})
	}
	input := issue61Input(issue61BlankFieldSource)
	_, err := ExecuteStringRuntimeFunction(t.Context(), input, "Main", "", 1)
	var execution *ExecutionError
	if !errors.As(err, &execution) || execution.Code != ExecutionBudget {
		t.Fatalf("budget error = %v; want resource exhaustion", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ExecuteStringRuntimeFunction(cancelled, input, "Main", "", 10000)
	if !errors.As(err, &execution) || execution.Code != ExecutionCancelled {
		t.Fatalf("cancel error = %v; want cancellation", err)
	}
	guest := issue61Input(strings.Replace(issue61BlankFieldSource, "Len(Trim$(token)) = 0", "Len(token) * Len(token) > 0", 1))
	_, err = ExecuteStringRuntimeFunction(t.Context(), guest, "Main", strings.Repeat("x", 50000), 1_000_000)
	if !errors.As(err, &execution) || execution.Code != ExecutionOverflow {
		t.Fatalf("guest runtime error = %v; want Long overflow", err)
	}
}
