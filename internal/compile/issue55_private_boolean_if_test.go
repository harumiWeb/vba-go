package compile

import (
	"context"
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func issue55Input(t *testing.T, text string) Input {
	t.Helper()
	if text == "" {
		data, err := os.ReadFile("testdata/shift.bas")
		if err != nil {
			t.Fatal(err)
		}
		text = string(data)
	}
	return Input{ProjectName: "Issue55", ModuleName: "Payroll", Text: text, AttributesKnownEmpty: true}
}

func TestIssue55PrivateBooleanFunctionDirectBlockIf(t *testing.T) {
	input := issue55Input(t, "")
	checked, err := checkRuntime(input)
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() || len(checked.Violations) != 0 {
		t.Fatalf("runtime check incomplete: ir=%t coverage=%+v violations=%+v gaps=%+v err=%v", checked.ir != nil, checked.ir.coverage, checked.Violations, checked.Gaps, err)
	}
	branch := checked.ir.procedures[0].operations[0].branch
	if branch == nil || branch.condition.typ != "Boolean" || branch.conversion == nil || branch.conversion.from != "Boolean" || branch.conversion.to != "Boolean" || branch.condition.call == nil {
		t.Fatalf("Block If condition = %+v; want retained Boolean call and identity conversion", branch)
	}
	call := branch.condition.call
	if len(checked.Calls) != 1 || call.fact.Span != checked.Calls[0].Span || call.fact.ProcedureKind != syntax.Function || !call.fact.ArgumentsChecked || len(call.arguments) != 1 || len(call.fact.associations) != 1 {
		t.Fatalf("condition call facts = checked %+v calls %+v; want one checked positional actual/formal association", call, checked.Calls)
	}
	callee := checked.ir.symbols[call.target]
	resultSymbol := checked.ir.symbols[call.result]
	formal := checked.ir.symbols[call.arguments[0].parameter.id]
	if !callee.private || callee.kind != syntax.Function || resultSymbol.typ.Text != "Boolean" || formal.typ.Text != "Long" || call.arguments[0].passingMode != syntax.ByVal {
		t.Fatalf("bound target/result/formal = %+v / %+v / %+v", callee, resultSymbol, formal)
	}
	callStart, callEnd := call.fact.Span.Bounds()
	if got := call.fact.Span.Source().Text()[callStart:callEnd]; got != "Extra(minutes)" {
		t.Fatalf("call source span covers %q; want Extra(minutes)", got)
	}
	if call.arguments[0].value.typ != "Long" || call.arguments[0].fact.Expression.Text != "minutes" || call.arguments[0].parameter.site.Text != "n" {
		t.Fatalf("checked argument association = %+v; want Long minutes -> ByVal Long n", call.arguments[0])
	}
	if len(branch.condition.call.arguments) != 1 || branch.condition.call.target.declaration != callee.name.Span || branch.condition.call.result.declaration != resultSymbol.name.Span {
		t.Fatal("bound call target/result declaration identity was not retained")
	}

	programs, entry, err := prepareCallableModule(checked.ir, "Pay")
	if err != nil {
		t.Fatal(err)
	}
	main := programs[entry]
	if countCallFunctionInstructions(main.Code) != 1 {
		t.Fatalf("lowered Pay has %d CallFunction instructions, want exactly one", countCallFunctionInstructions(main.Code))
	}
	for _, tc := range []struct {
		argument int32
		want     int32
	}{{479, 0}, {480, 0}, {481, 2}, {510, 60}} {
		for run := 0; run < 2; run++ {
			result, err := ExecuteFunction(context.Background(), input, "pAy", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: tc.argument}}, 1_000_000, ExecutionCheckRuntime)
			if err != nil || result.Value.Type != "Long" || result.Value.Long != tc.want {
				t.Fatalf("Pay(%d) run %d = %+v, %v; want Long %d", tc.argument, run, result.Value, err, tc.want)
			}
		}
	}

	mixed := strings.Replace(input.Text, "If Extra(", "If eXtRa(", 1)
	result, err := ExecuteFunction(context.Background(), issue55Input(t, mixed), "PAY", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 510}}, 1_000_000, ExecutionCheckRuntime)
	if err != nil || result.Value.Type != "Long" || result.Value.Long != 60 {
		t.Fatalf("case-insensitive entry and helper names = %+v, %v; want Long 60", result.Value, err)
	}
}

func TestIssue55CalleeOverflowBudgetAndCancellation(t *testing.T) {
	input := issue55Input(t, "")
	input.Text = strings.Replace(input.Text, "Extra = n > 480", "Extra = (n + 1) > 480", 1)
	_, err := ExecuteFunction(t.Context(), input, "Pay", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: math.MaxInt32}}, 1_000_000, ExecutionCheckRuntime)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	operator := strings.Index(input.Text, "n + 1") + 2
	if !ok || executionErr.Code != ExecutionOverflow || !executionErr.Span.HasLocation() {
		t.Fatalf("callee overflow = %v; want guest overflow at the helper addition", err)
	}
	start, end := executionErr.Span.Bounds()
	if executionErr.Span.Source().Text() != input.Text || start != operator || end != operator+1 || input.Text[start:end] != "+" {
		t.Fatalf("callee overflow span [%d,%d) = %q; want original '+' at %d", start, end, input.Text[start:end], operator)
	}
	_, err = ExecuteFunction(t.Context(), issue55Input(t, ""), "Pay", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 510}}, 1, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok || executionErr.Code != ExecutionBudget {
		t.Fatalf("low-budget call = %v; want budget exhaustion", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ExecuteFunction(cancelled, issue55Input(t, ""), "Pay", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 510}}, 1_000, ExecutionCheckRuntime)
	if executionErr, ok := errors.AsType[*ExecutionError](err); !ok {
		t.Fatalf("cancelled call = %v; want cancellation", err)
	} else if executionErr.Code != ExecutionCancelled {
		t.Fatalf("cancelled call code = %v; want cancellation", executionErr.Code)
	}
}

func TestIssue55DoesNotBroadenBooleanCallContexts(t *testing.T) {
	base, err := os.ReadFile("testdata/shift.bas")
	if err != nil {
		t.Fatal(err)
	}
	// Logical operands moved to positive coverage in Issue #66.
	for _, tc := range []struct{ name, from, to, code string }{
		{"local Boolean", "If Extra(minutes) Then", "Dim eligible As Boolean\neligible = Extra(minutes)\nIf eligible Then", "compile.value-assignment-unverified"},
		{"Do While", "If Extra(minutes) Then", "Do While Extra(minutes)\nExit Do\nLoop\nIf False Then", "compile.do-while-condition-unverified"},
		{"Do Until", "If Extra(minutes) Then", "Do Until Extra(minutes)\nExit Do\nLoop\nIf False Then", "compile.do-until-condition-unverified"},
		{"Boolean arithmetic", "Pay = (minutes - 480) * 2", "Pay = Extra(minutes) + 1", "compile.call-return-unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := strings.ReplaceAll(string(base), "\r\n", "\n")
			text := original
			text = strings.Replace(text, tc.from, tc.to, 1)
			if text == original {
				t.Fatal("context fixture did not change")
			}
			result, checkErr := Check(issue55Input(t, text))
			if checkErr != nil {
				t.Fatal(checkErr)
			}
			found := false
			for _, gap := range result.Gaps {
				if string(gap.Code) == tc.code && gap.Kind == diagnostic.Incomplete {
					found = true
					start, end := gap.Span.Bounds()
					contextStart := strings.Index(text, tc.to)
					if !gap.Span.HasLocation() || gap.Span.Source().Text() != text || contextStart < 0 || start < contextStart || end > contextStart+len(tc.to) || text[start:end] == "" {
						t.Fatalf("%s diagnostic has no original source location: %+v", tc.code, gap)
					}
				}
			}
			if !found {
				t.Fatalf("missing static incomplete diagnostic %s; gaps=%+v violations=%+v", tc.code, result.Gaps, result.Violations)
			}
			_, runtimeErr := ExecuteFunction(t.Context(), issue55Input(t, text), "Pay", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 510}}, 1_000_000, ExecutionCheckRuntime)
			execution, ok := errors.AsType[*ExecutionError](runtimeErr)
			contextStart := strings.Index(text, tc.to)
			if !ok || execution.Code != ExecutionUnsupported || !execution.Span.HasLocation() || execution.Span.Source().Text() != text {
				t.Fatalf("runtime boundary error = %v; want unsupported at original source", runtimeErr)
			}
			start, end := execution.Span.Bounds()
			if contextStart < 0 || start < contextStart || end > contextStart+len(tc.to) || text[start:end] == "" {
				t.Fatalf("runtime unsupported span [%d,%d) = %q; want location in %q", start, end, text[start:end], tc.to)
			}
		})
	}
}

func TestIssue55RejectsUnsupportedPrivateBooleanHelperSignatures(t *testing.T) {
	data, err := os.ReadFile("testdata/shift.bas")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, code, span string
		reason           diagnostic.Reason
	}{
		{"Sub", "compile.call-lookup-unverified", "Extra(minutes)", diagnostic.Unclassified},
		{"ByRef", "compile.call-arguments-unverified", "Extra(minutes)", diagnostic.Unsupported},
		{"Optional", "compile.unsupported", "Private Function Extra", diagnostic.Unsupported},
		{"String return", "compile.unsupported", "Private Function Extra", diagnostic.Unsupported},
		{"Public", "compile.call-return-unverified", "Extra(minutes)", diagnostic.Unclassified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := strings.ReplaceAll(string(data), "\r\n", "\n")
			text := original
			switch tc.name {
			case "Sub":
				text = strings.Replace(text, "Private Function Extra(ByVal n As Long) As Boolean\n    Extra = n > 480\nEnd Function", "Private Sub Extra(ByVal n As Long)\nEnd Sub", 1)
			case "ByRef":
				text = strings.Replace(text, "Private Function Extra(ByVal n As Long) As Boolean", "Private Function Extra(ByRef n As Long) As Boolean", 1)
			case "Optional":
				text = strings.Replace(text, "Private Function Extra(ByVal n As Long) As Boolean", "Private Function Extra(Optional ByVal n As Long) As Boolean", 1)
			case "String return":
				text = strings.Replace(text, "Private Function Extra(ByVal n As Long) As Boolean", "Private Function Extra(ByVal n As Long) As String", 1)
			case "Public":
				text = strings.Replace(text, "Private Function Extra(ByVal n As Long) As Boolean", "Public Function Extra(ByVal n As Long) As Boolean", 1)
			}
			if text == original {
				t.Fatal("signature fixture did not change")
			}
			result, err := Check(issue55Input(t, text))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, gap := range result.Gaps {
				if string(gap.Code) == tc.code && gap.Kind == diagnostic.Incomplete {
					found = true
					start, end := gap.Span.Bounds()
					if !gap.Span.HasLocation() || gap.Span.Source().Text() != text || !strings.Contains(text[start:end], tc.span) {
						t.Fatalf("%s incomplete diagnostic location = %q; want original source site containing %q", tc.code, text[start:end], tc.span)
					}
					if gap.Reason != tc.reason {
						t.Fatalf("%s reason = %q; want %q", tc.code, gap.Reason, tc.reason)
					}
				}
			}
			if !found {
				t.Fatalf("missing expected static incomplete classification %s; violations=%+v gaps=%+v", tc.code, result.Violations, result.Gaps)
			}
		})
	}
}

func TestIssue55StringPrivateBooleanFormalAcceptsOnlyMatchingStringActual(t *testing.T) {
	for _, tc := range []struct {
		name, actual string
		wantValid    bool
	}{
		{"matching String actual", `"extra"`, true},
		{"Long actual", "minutes", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := `Option Explicit
Public Function Pay(ByVal minutes As Long) As Long
    If Extra(` + tc.actual + `) Then
        Pay = 1
    Else
        Pay = 0
    End If
End Function
Private Function Extra(ByVal n As String) As Boolean
    Extra = (n = "extra")
End Function
`
			result, err := Check(issue55Input(t, text))
			if err != nil {
				t.Fatal(err)
			}
			call := "Extra(" + tc.actual + ")"
			if tc.wantValid {
				if len(result.Violations) != 0 || len(result.Gaps) != 0 || result.ir == nil || !result.ir.coverage.complete() {
					t.Fatalf("matching String actual/formal is not fully checked: violations=%+v gaps=%+v", result.Violations, result.Gaps)
				}
				got, runErr := ExecuteLongFunction(t.Context(), issue55Input(t, text), "Pay", 0, 10000)
				if runErr != nil || got.Value.Type != "Long" || got.Value.Long != 1 {
					t.Fatalf("matching String actual result = %+v, %v; want Long 1", got, runErr)
				}
				return
			}
			if len(result.Violations) != 1 || result.Violations[0].Code != "compile.argument-type" {
				t.Fatalf("Long actual at String formal = %+v; want explicit type mismatch", result.Violations)
			}
			start, end := result.Violations[0].Span.Bounds()
			if text[start:end] != "minutes" {
				t.Fatalf("type mismatch span = %q; want the Long actual", text[start:end])
			}
			foundIfGap := false
			for _, gap := range result.Gaps {
				if gap.Code != "compile.if-condition-unverified" {
					continue
				}
				foundIfGap = true
				start, end := gap.Span.Bounds()
				if !gap.Span.HasLocation() || gap.Span.Source().Text() != text || text[start:end] != call {
					t.Fatalf("condition gap location = %+v at %q; want %q", gap, text[start:end], call)
				}
			}
			if !foundIfGap {
				t.Fatalf("type mismatch lost incomplete If context: %+v", result.Gaps)
			}
		})
	}
}

func TestIssue55BoundPrivateBooleanIfSignature(t *testing.T) {
	for _, tc := range []struct {
		typ  string
		want bool
	}{{"Long", true}, {"String", true}} {
		t.Run(tc.typ, func(t *testing.T) {
			// Bind with a Long result so both argument types pass the ordinary
			// call checker. Then supply a Boolean result to the bound If guard.
			text := `Option Explicit
Public Function Pay() As Long
    Dim actual As ` + tc.typ + `
    If Extra(actual) Then
        Pay = 1
    End If
End Function
Private Function Extra(ByVal n As ` + tc.typ + `) As Long
    Extra = 0
End Function
`
			snapshot, err := source.NewSnapshot(text)
			if err != nil {
				t.Fatal(err)
			}
			module, err := parseSource(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			checked := checkWithRuntime(issue55Input(t, text), module, true)
			if len(checked.Calls) != 1 || !checked.Calls[0].ArgumentsChecked || !checked.Calls[0].argumentsAssociated {
				t.Fatalf("fixture needs one checked call with associated arguments: calls=%+v gaps=%+v", checked.Calls, checked.Gaps)
			}
			fact := checked.Calls[0]
			symbols := boundSymbols(module)
			// The projected result is synthetic. Target, formal, actual and
			// their associations retain their original declaration identities.
			fact.ReturnType = syntax.Atom{Text: "Boolean"}
			for _, role := range []boundRole{boundProcedureRole, boundResultRole} {
				id := boundID{fact.Declaration.Span, role}
				symbol, ok := symbols[id]
				if !ok || symbol.typ.Text != "Long" || symbol.kind != syntax.Function {
					t.Fatalf("fixture needs a Long Function symbol for role %v: %+v", role, symbol)
				}
				symbol.typ = fact.ReturnType
				symbols[id] = symbol
			}
			call := makeBoundCall(&fact, symbols, false)
			if call == nil || !symbols[call.target].private || symbols[call.result].typ.Text != "Boolean" || len(call.arguments) != 1 {
				t.Fatalf("fixture needs a bound Private Boolean helper with one argument: %+v", call)
			}
			arg := call.arguments[0]
			if arg.passingMode != syntax.ByVal || arg.parameter.typ != tc.typ || arg.value.typ != tc.typ || arg.value.declaration == (boundID{}) {
				t.Fatalf("fixture needs a checked %s local associated with a ByVal %s formal: %+v", tc.typ, tc.typ, arg)
			}
			if got := supportedPrivateBooleanIfCall(call, symbols); got != tc.want {
				t.Fatalf("bound Private Boolean helper with ByVal %s formal accepted = %t; want %t", tc.typ, got, tc.want)
			}
		})
	}
}

func TestIssue55PublicBooleanLongFunctionIsNotASelectedEntry(t *testing.T) {
	text := `Option Explicit
Public Function Extra(ByVal n As Long) As Boolean
    Extra = n > 480
End Function
`
	input := issue55Input(t, text)
	checked, err := Check(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(checked.Violations) != 0 || len(checked.Gaps) != 0 {
		t.Fatalf("Public Boolean(Long) static compile unexpectedly has errors or incomplete checks: violations=%+v gaps=%+v", checked.Violations, checked.Gaps)
	}
	_, err = ExecuteFunction(t.Context(), input, "Extra", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 510}}, 1_000_000, ExecutionCheckRuntime)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	want := "Function result type is outside the selected entry or private helper signature"
	if !ok || executionErr.Code != ExecutionUnsupported || executionErr.Err.Error() != want || !executionErr.Span.HasLocation() || executionErr.Span.Source().Text() != text {
		t.Fatalf("Public Boolean(Long) typed entry error = %v; want runtime unsupported %q with original Boolean result span", err, want)
	}
	start, end := executionErr.Span.Bounds()
	if start < 0 || end < start || end > len(text) {
		t.Fatalf("Public Boolean(Long) entry unsupported span [%d,%d) is outside the source", start, end)
	}
	if text[start:end] != "Boolean" || start != strings.Index(text, "Boolean") {
		t.Fatalf("Public Boolean(Long) entry unsupported span [%d,%d) = %q; want the Boolean result type", start, end, text[start:end])
	}
}

func TestIssue55PreservesWrongArityAndShadowing(t *testing.T) {
	data, err := os.ReadFile("testdata/shift.bas")
	if err != nil {
		t.Fatal(err)
	}
	wrongArity := strings.Replace(string(data), "Extra(minutes)", "Extra(minutes, 1)", 1)
	checked, err := Check(issue55Input(t, wrongArity))
	if err != nil {
		t.Fatal(err)
	}
	foundArity := false
	for _, violation := range checked.Violations {
		foundArity = foundArity || violation.Code == "compile.argument-count"
	}
	if !foundArity {
		t.Fatalf("wrong-arity call lost its argument-count diagnostic: %+v", checked)
	}

	shadowed := strings.Replace(string(data), "    If Extra(minutes) Then", "    Dim Extra As Long\n    If Extra(minutes) Then", 1)
	checked, err = Check(issue55Input(t, shadowed))
	if err != nil {
		t.Fatal(err)
	}
	if len(checked.Calls) != 0 || len(checked.Gaps) == 0 || checked.ir == nil || checked.ir.coverage.complete() {
		t.Fatalf("shadowed helper name became a procedure call: calls=%+v gaps=%+v coverage=%+v", checked.Calls, checked.Gaps, checked.ir.coverage)
	}
}
