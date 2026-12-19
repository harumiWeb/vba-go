package compile

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func issue66Input(text string) Input {
	return Input{ProjectName: "Issue66", ModuleName: "Checks", Text: text, AttributesKnownEmpty: true}
}

func issue66Fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/issue66-boolean-expression.bas")
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func assertIssue66Span(t *testing.T, span source.Span, text, token string) {
	t.Helper()
	start, end := span.Bounds()
	want := strings.Index(text, token)
	if want < 0 || !span.HasLocation() || span.Source().Text() != text || start != want || end != want+len(token) {
		t.Fatalf("span [%d,%d), want original %q [%d,%d)", start, end, token, want, want+len(token))
	}
}

func TestIssue66CompoundIfBindingAndExecution(t *testing.T) {
	text := issue66Fixture(t)
	input := issue66Input(text)
	checked, err := Check(input)
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("static check: gaps=%+v violations=%+v err=%v", checked.Gaps, checked.Violations, err)
	}

	main := checked.ir.procedures[0]
	branch := main.operations[0].branch
	if branch == nil || branch.condition.typ != "Boolean" || branch.conversion == nil ||
		*branch.conversion != (letConversion{"Boolean", "Boolean"}) || branch.condition.binary == nil {
		t.Fatalf("If condition did not retain Boolean expression: %+v", branch)
	}
	binary := branch.condition.binary
	if binary.operator.Text != "Or" || binary.left.call == nil || binary.right.call == nil {
		t.Fatalf("If condition did not retain both call operands: %+v", binary)
	}
	calls := operationCalls(main.operations[0])
	if len(calls) != 2 || calls[0] != binary.left.call || calls[1] != binary.right.call {
		t.Fatalf("expression traversal did not find both helper calls: %+v", calls)
	}
	for i, want := range []string{"IsZero(n)", "IsPositive(n)"} {
		call := calls[i]
		if call.fact == nil || !call.fact.ArgumentsChecked || len(call.arguments) != 1 || len(call.fact.associations) != 1 {
			t.Fatalf("missing checked association for %s: %+v", want, call)
		}
		actual := call.arguments[0]
		target, result, formal := checked.ir.symbols[call.target], checked.ir.symbols[call.result], checked.ir.symbols[actual.parameter.id]
		if !target.private || result.typ.Text != "Boolean" || formal.owner != call.target || formal.typ.Text != "Long" ||
			actual.value.declaration != main.parameters[0] || actual.value.typ != "Long" ||
			actual.parameter.typ != "Long" || actual.passingMode != syntax.ByVal || actual.formalIndex != 0 ||
			call.fact.associations[0].parameter.Name.Span != formal.name.Span {
			t.Fatalf("wrong target, result or argument association for %s: %+v", want, call)
		}
		assertIssue66Span(t, call.fact.Span, text, want)
	}
	programs, entry, err := prepareCallableModule(checked.ir, "Main")
	if err != nil {
		t.Fatal(err)
	}
	if got := countCallFunctionInstructions(programs[entry].Code); got != 2 || len(programs) != 3 {
		t.Fatalf("lowered Main has %d calls and %d reachable procedures, want 2 and 3", got, len(programs))
	}

	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		for _, entry := range []string{"Main", "InlineCheck", "DirectCheck"} {
			for _, tc := range []struct{ input, want int32 }{{-1, 0}, {0, 1}, {1, 1}} {
				args := []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: tc.input}}
				got, err := ExecuteFunction(t.Context(), input, entry, args, 10000, mode)
				if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
					t.Fatalf("%s(%d), mode %v = %+v, %v; want Long %d", entry, tc.input, mode, got, err, tc.want)
				}
			}
		}
	}
}

func TestIssue66OperatorsAndResultAssignments(t *testing.T) {
	base := issue66Fixture(t)
	for _, tc := range []struct {
		condition string
		want      [3]int32 // Inputs -1, 0, 1.
	}{
		{"IsNonnegative(n) And IsPositive(n)", [3]int32{0, 0, 1}},
		{"Not IsPositive(n)", [3]int32{1, 1, 0}},
		{"(IsPositive(n))", [3]int32{0, 0, 1}},
		{"(Not IsPositive(n))", [3]int32{1, 1, 0}},
		{"IsZero(n) Or IsPositive(n) And False", [3]int32{0, 1, 0}},
		{"(IsZero(n) Or IsPositive(n)) And False", [3]int32{0, 0, 0}},
		{"Not IsZero(n) And IsPositive(n)", [3]int32{0, 0, 1}},
		{"Not (IsZero(n) Or IsPositive(n))", [3]int32{1, 0, 0}},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			text := strings.Replace(base, "If IsZero(n) Or IsPositive(n) Then", "If "+tc.condition+" Then", 1)
			for i, want := range tc.want {
				n := int32(i) - 1
				got, err := ExecuteLongFunction(t.Context(), issue66Input(text), "Main", n, 10000)
				if err != nil || got.Value.Type != "Long" || got.Value.Long != want {
					t.Fatalf("Main(%d) = %+v, %v; want Long %d", n, got, err, want)
				}
			}
		})
	}

	for _, tc := range []struct {
		expression string
		want       bool
	}{
		{"Not IsPositive(n) And (IsZero(n) Or False)", true},
		{"Not IsZero(n)", false},
		{"(IsZero(n) Or IsPositive(n)) And False", false},
	} {
		text := strings.Replace(base, "BooleanResult = Not IsPositive(n) And (IsZero(n) Or False)", "BooleanResult = "+tc.expression, 1)
		got, err := ExecuteFunction(t.Context(), issue66Input(text), "BooleanResult", nil, 10000, ExecutionCheckRuntime)
		if err != nil || got.Value.Type != "Boolean" || got.Value.Boolean != tc.want {
			t.Fatalf("BooleanResult with %q = %+v, %v; want Boolean %t", tc.expression, got, err, tc.want)
		}
	}

	// Boolean locals have checked assignment facts in this slice.
	text := strings.Replace(base, "BooleanResult = Not IsPositive(n) And (IsZero(n) Or False)", "Dim flag As Boolean\n    flag = IsZero(n) Or Not IsPositive(n)\n    BooleanResult = False", 1)
	checked, err := Check(issue66Input(text))
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("static local assignment: gaps=%+v violations=%+v err=%v", checked.Gaps, checked.Violations, err)
	}
	for _, a := range checked.ValueAssignments {
		if a.Target.Text == "flag" && a.SourceType == "Boolean" && !a.FunctionResult && a.expression != nil {
			return
		}
	}
	t.Fatal("Boolean local has no checked logical assignment")
}

func TestIssue66StringHelperAndByValIsolation(t *testing.T) {
	input := issue66Input(issue66Fixture(t))
	for _, tc := range []struct {
		input string
		want  int32
	}{{"", 0}, {"   ", 0}, {"日本語", 1}} {
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.input}}
			got, err := ExecuteFunction(t.Context(), input, "StringCheck", args, 10000, mode)
			if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
				t.Fatalf("StringCheck(%q), mode %v = %+v, %v; want Long %d", tc.input, mode, got, err, tc.want)
			}
		}
	}

	text := strings.Replace(input.Text, "If IsZero(n) Or IsPositive(n) Then\n        Main = 1",
		"If IsZero(n) And IsPositive(n) Then\n        Main = n", 1)
	text = strings.Replace(text, "    IsZero = (n = 0)", "    n = 0\n    IsZero = (n = 0)", 1)
	got, err := ExecuteLongFunction(t.Context(), issue66Input(text), "Main", 7, 10000)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 7 {
		t.Fatalf("ByVal write in IsZero changed caller storage or skipped the callee: %+v, %v; want Long 7", got, err)
	}
}

func TestIssue66CallBoundaries(t *testing.T) {
	const condition = "If IsZero(n) Or IsPositive(n) Then"
	const declaration = "Private Function IsZero(ByVal n As Long) As Boolean"
	base := issue66Fixture(t)
	for _, tc := range []struct {
		name, from, to string
		code           ExecutionErrorCode
	}{
		{"public", declaration, "Public Function IsZero(ByVal n As Long) As Boolean", ExecutionUnsupported},
		{"byref", declaration, "Private Function IsZero(ByRef n As Long) As Boolean", ExecutionUnsupported},
		{"optional", declaration, "Private Function IsZero(Optional ByVal n As Long) As Boolean", ExecutionUnsupported},
		{"named", condition, "If IsZero(n:=n) Or IsPositive(n) Then", ExecutionUnsupported},
		{"grouped actual", condition, "If IsZero((n)) Or IsPositive(n) Then", ExecutionUnsupported},
		{"integer actual", condition, "If IsZero(0) Or IsPositive(n) Then", ExecutionUnsupported},
		{"unknown", condition, "If Absent(n) Or IsPositive(n) Then", ExecutionUnsupported},
		{"shadowed", condition, "Dim IsZero As Long\n    " + condition, ExecutionUnsupported},
		{"wrong arity", condition, "If IsZero(n, n) Or IsPositive(n) Then", ExecutionInvalidInput},
		{"Long at String formal", condition, "If BlankField(n) Or IsPositive(n) Then", ExecutionInvalidInput},
		{"qualified", condition, "If OtherModule.IsZero(n) Or IsPositive(n) Then", ExecutionUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(base, tc.from, tc.to, 1)
			_, err := ExecuteLongFunction(t.Context(), issue66Input(text), "Main", 7, 10000)
			execution, ok := errors.AsType[*ExecutionError](err)
			if !ok || execution.Code != tc.code {
				t.Fatalf("boundary error = %v; want %v", err, tc.code)
			}
		})
	}

	text := strings.Replace(base, condition, "If BlankField(n) Or IsPositive(n) Then", 1)
	checked, err := Check(issue66Input(text))
	if err != nil || len(checked.Violations) != 1 || checked.Violations[0].Code != "compile.argument-type" {
		t.Fatalf("Long at String formal: violations=%+v err=%v", checked.Violations, err)
	}
	actual := checked.Violations[0].Span
	start, end := actual.Bounds()
	want := strings.Index(text, "BlankField(n)") + len("BlankField(")
	if !actual.HasLocation() || actual.Source().Text() != text || start != want || end != want+1 {
		t.Fatalf("type violation span [%d,%d), want original actual [%d,%d)", start, end, want, want+1)
	}
}

func issue66FailureSource(condition string) string {
	return "Option Explicit\nPublic Function Main(ByVal n As Long) As Long\n" +
		"    If " + condition + " Then\n        Main = 1\n    Else\n        Main = 0\n    End If\nEnd Function\n" +
		"Private Function Failing(ByVal n As Long) As Boolean\n    Failing = (n + 1) > 0\nEnd Function\n"
}

func TestIssue66RightOperandOverflowPreservesGuestError(t *testing.T) {
	control := issue66FailureSource("Failing(n)")
	got, err := ExecuteLongFunction(t.Context(), issue66Input(control), "Main", 0, 10000)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 1 {
		t.Fatalf("standalone helper success control = %+v, %v; want Long 1", got, err)
	}
	assertOverflow := func(t *testing.T, text string) {
		t.Helper()
		_, err := ExecuteFunction(t.Context(), issue66Input(text), "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: math.MaxInt32}}, 10000, ExecutionCheckRuntime)
		execution, ok := errors.AsType[*ExecutionError](err)
		if !ok || execution.Code != ExecutionOverflow || execution.Class() != vm.ErrorClassGuestRuntime {
			t.Fatalf("wanted original guest overflow, got %v", err)
		}
		if number, known := execution.Number(); !known || number != 6 {
			t.Fatalf("wanted VBA error 6, got %d (known=%t)", number, known)
		}
		assertIssue66Span(t, execution.Span, text, "+")
	}
	assertOverflow(t, control)
	for _, condition := range []string{"True Or Failing(n)", "False And Failing(n)"} {
		t.Run(condition, func(t *testing.T) { assertOverflow(t, issue66FailureSource(condition)) })
	}
}

// Cancel at the first nested call instruction without a timer or goroutine.
type issue66CancelOnThirdCheck struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (c *issue66CancelOnThirdCheck) Err() error {
	c.checks++
	if c.checks == 3 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestIssue66BudgetCancellationAndCallDepthSpans(t *testing.T) {
	text := issue66FailureSource("True Or Failing(n)")
	assertFailure := func(err error, code ExecutionErrorCode, class vm.ErrorClass, text, token string) {
		t.Helper()
		execution, ok := errors.AsType[*ExecutionError](err)
		if !ok || execution.Code != code || execution.Class() != class {
			t.Fatalf("error = %v; want %s (%s)", err, code, class)
		}
		if number, known := execution.Number(); known {
			t.Fatalf("non-guest error acquired VBA number %d", number)
		}
		assertIssue66Span(t, execution.Span, text, token)
	}
	// Two instruction ticks permit If and the left literal. The third tick
	// belongs to CallFunction and must use the original right call span.
	_, err := ExecuteLongFunction(t.Context(), issue66Input(text), "Main", 0, 2)
	assertFailure(err, ExecutionBudget, vm.ErrorClassResourceLimit, text, "Failing(n)")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = ExecuteLongFunction(&issue66CancelOnThirdCheck{Context: ctx, cancel: cancel}, issue66Input(text), "Main", 0, 10000)
	assertFailure(err, ExecutionCancelled, vm.ErrorClassCancellation, text, "Failing(n)")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation cause = %v; want context.Canceled", err)
	}

	var chain strings.Builder
	chain.WriteString("Option Explicit\nPublic Function Main(ByVal n As Long) As Long\nIf True Or F0(n) Then\nMain = 1\nEnd If\nEnd Function\n")
	for i := 0; i < 128; i++ {
		fmt.Fprintf(&chain, "Private Function F%d(ByVal n As Long) As Boolean\nF%d = True And F%d(n)\nEnd Function\n", i, i, i+1)
	}
	chain.WriteString("Private Function F128(ByVal n As Long) As Boolean\nF128 = True\nEnd Function\n")
	text = chain.String()
	_, err = ExecuteLongFunction(t.Context(), issue66Input(text), "Main", 0, 100000)
	assertFailure(err, ExecutionCallDepthLimit, vm.ErrorClassResourceLimit, text, "F127(n)")
}
