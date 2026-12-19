package compile

import (
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Issue 49 expectations follow the pinned MS-VBAL 3.0 §§5.3.1.5, 5.3.1.11,
// 5.5.1.1, 5.6.10, and 5.6.13.1. These are specification-derived internal
// checks, not Microsoft VBA observations.
func TestIssue49InternalByValStringArgumentsAreTypedAndMapped(t *testing.T) {
	text := "Option Explicit\n" +
		"Public Function Main(ByVal sourceText As String) As Long\n" +
		"    Main = ReadText(sourceText)\n" +
		"End Function\n" +
		"Private Function ReadText(ByVal text As String) As Long\n" +
		"    ReadText = Len(text)\n" +
		"End Function\n"
	checked, err := checkRuntime(Input{ProjectName: "Issue49", ModuleName: "TextModule", Text: text, AttributesKnownEmpty: true})
	callIndex := slices.IndexFunc(checked.Calls, func(call Call) bool { return call.Declaration.Text == "ReadText" })
	if err != nil || checked.ir == nil || len(checked.Gaps) != 0 || len(checked.Violations) != 0 || callIndex < 0 {
		t.Fatalf("Check = %+v, %v; want one complete same-module Function call", checked, err)
	}
	call := checked.Calls[callIndex]
	if call.ProcedureKind != syntax.Function || !call.ArgumentsChecked || !call.argumentsAssociated || len(call.Arguments) != 1 {
		t.Fatalf("call facts = %+v; want a checked Function argument", call)
	}
	argument := call.Arguments[0]
	if argument.SourceType != "String" || argument.Expression.Text != "sourceText" || argument.Parameter.Text != "text" || argument.Declaration.Text != "sourceText" {
		t.Fatalf("typed formal/actual mapping = %+v; want sourceText String -> text String", argument)
	}
	for _, atom := range []syntax.Atom{argument.Expression, argument.Parameter, argument.Declaration} {
		start, end := atom.Span.Bounds()
		if !atom.Span.HasLocation() || atom.Span.Source().Text()[start:end] != atom.Text {
			t.Fatalf("source location was not preserved: %+v", atom)
		}
	}
	bound := checked.ir.procedures[0].operations[0].assignment.value.call
	if bound == nil || len(bound.arguments) != 1 || bound.arguments[0].parameter.typ != "String" || bound.arguments[0].value.typ != "String" {
		t.Fatalf("bound String call = %+v; want String formal and value", bound)
	}
}

func TestIssue49InternalByValStringArgumentFailuresStayExplicit(t *testing.T) {
	for _, tc := range []struct {
		name, formal, actual string
		violation            diagnostic.Code
	}{
		{name: "missing", formal: "ByVal value As String", actual: "Reader()", violation: "compile.argument-count"},
		{name: "extra", formal: "ByVal value As String", actual: "Reader(sourceText, number)", violation: "compile.argument-count"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := issue49CheckCall(t, tc.formal, tc.actual)
			if !slices.Equal(codes(result), []diagnostic.Code{tc.violation}) || len(result.Calls) != 1 || result.Calls[0].ArgumentsChecked {
				t.Fatalf("arity case: codes=%v gaps=%+v calls=%+v; want %s and no checked arguments", codes(result), result.Gaps, result.Calls, tc.violation)
			}
			v := result.Violations[0]
			if !v.Span.HasLocation() || !v.Previous.HasLocation() || v.Span.Source() != result.Calls[0].Span.Source() {
				t.Fatalf("arity diagnostic lost call/declaration positions: %+v", v)
			}
		})
	}
	for _, tc := range []struct {
		name, formal, actual string
	}{
		{name: "Long actual", formal: "ByVal value As String", actual: "Reader(number)"},
		{name: "String actual to Long formal", formal: "ByVal value As Long", actual: "Reader(sourceText)"},
		{name: "unresolved actual", formal: "ByVal value As String", actual: "Reader(absent)"},
		{name: "unresolved callee", formal: "ByVal value As String", actual: "Missing(sourceText)"},
		{name: "ByRef String", formal: "ByRef value As String", actual: "Reader(sourceText)"},
		{name: "optional String", formal: "Optional ByVal value As String", actual: "Reader(sourceText)"},
		{name: "reversed Long/String", formal: "ByVal count As Long, ByVal value As String", actual: "Reader(number, sourceText)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := issue49CheckCall(t, tc.formal, tc.actual)
			if len(result.Violations) != 0 || len(result.Gaps) == 0 {
				t.Fatalf("unsupported/coercion case became accepted or invalid: %+v", result)
			}
			for _, call := range result.Calls {
				if call.ArgumentsChecked || len(call.Arguments) != 0 {
					t.Fatalf("partial argument result escaped: %+v", call)
				}
			}
		})
	}
}

func TestIssue49ByValStringFunctionResultAndEntryBoundaries(t *testing.T) {
	// Issue 65 admits the required Private ByVal String -> String signature.
	text := "Option Explicit\nPrivate Function Reader(ByVal text As String) As String\nReader = text\nEnd Function\n"
	checked, err := checkRuntime(Input{ProjectName: "Issue49", ModuleName: "TextModule", Text: text, AttributesKnownEmpty: true})
	if err != nil || checked.ir == nil || len(checked.Gaps) != 0 {
		t.Fatalf("String-return internal Function was not checked: %+v, %v", checked, err)
	}

	// No new public entry shape is inferred from private-function support.
	input := Input{ProjectName: "Issue49", ModuleName: "TextModule", Text: "Option Explicit\nPublic Function Main(ByVal text As String, ByVal other As String) As Long\nMain = 1\nEnd Function\n", AttributesKnownEmpty: true}
	checked, err = checkRuntime(input)
	if err != nil || checked.ir == nil {
		t.Fatalf("Check entry source = ir %v, err %v", checked.ir != nil, err)
	}
	_, _, _, err = prepareFunctionWithTargets(checked.ir, "Main", map[boundID]uint32{}, false)
	if err == nil {
		t.Fatal("unsupported two-parameter public entry was accepted")
	}
}

func TestIssue49ShadowedStringFunctionNameRemainsUnresolved(t *testing.T) {
	result := issue49CheckCallWithLocals(t, "ByVal value As String", "Reader(sourceText)", "Dim number As Long\nDim Reader As Long\n")
	if len(result.Violations) != 0 || len(result.Gaps) == 0 || len(result.Calls) != 0 {
		t.Fatalf("shadowed String Function name = violations=%v gaps=%+v calls=%+v; want unresolved", result.Violations, result.Gaps, result.Calls)
	}
}

func issue49CheckCall(t *testing.T, formal, actual string) Result {
	return issue49CheckCallWithLocals(t, formal, actual, "Dim number As Long\n")
}

func issue49CheckCallWithLocals(t *testing.T, formal, actual, locals string) Result {
	t.Helper()
	text := "Option Explicit\n" +
		"Public Function Main(ByVal sourceText As String) As Long\n" +
		locals +
		"    Main = " + actual + "\n" +
		"End Function\n" +
		"Private Function Reader(" + formal + ") As Long\n" +
		"    Reader = 1\n" +
		"End Function\n"
	checked, err := checkRuntime(Input{ProjectName: "Issue49", ModuleName: "TextModule", Text: text, AttributesKnownEmpty: true})
	if err != nil {
		t.Fatal(err)
	}
	return checked
}
