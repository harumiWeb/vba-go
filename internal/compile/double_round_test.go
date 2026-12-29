package compile

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const roundedGrossSource = `Option Explicit
Public Function RoundedGross(ByVal amount As Double, ByVal rate As Double) As Double
    RoundedGross = Round(amount * (1 + rate), 2)
End Function
`

func roundedGrossRHS(rhs string) string {
	return strings.Replace(roundedGrossSource, "Round(amount * (1 + rate), 2)", rhs, 1)
}

func TestDoubleRoundComposition(t *testing.T) {
	for _, tc := range []struct {
		rhs  string
		want float64
	}{
		{"Round(amount, 2)", 10.12},
		{"(Round(amount, 2))", 10.12},
		{"rate + Round(amount, 2)", 12.12},
		{"Round(amount, 2) + rate", 12.12},
		{"rate * Round(amount, 2)", 20.24},
		{"(rOuNd(((amount)), 2))", 10.12},
		{"Round(((amount)), 2)", 10.12},
		{"Round((amount * rate), 2)", 20.25},
		{"Round(amount, 2) + Round(rate, 2)", 12.12},
		{"Round(amount * (1 + rate), 2)\n    Let RoundedGross = (rate * Round(amount, 2))", 20.24},
		{"Round(amount, 2) + rate * 2", 14.12},
	} {
		t.Run(tc.rhs, func(t *testing.T) {
			text := strings.NewReplacer("RoundedGross", "Charge", "amount", "a", "rate", "tax").Replace(roundedGrossRHS(tc.rhs))
			value, err := ExecuteFunction(t.Context(), doubleInput(text), "Charge", doubleArguments(10.125, 2), 100, ExecutionCheckRuntime)
			if err != nil || value.Value.Type != "Double" || value.Value.Double != tc.want {
				t.Fatalf("composition: %+v, %v, want %v", value, err, tc.want)
			}
		})
	}
	for _, tc := range []struct{ rhs, operator string }{
		{"Round(amount * (32767 + 1), 2)", "+ 1"},
		{"(32767 + 1) * Round(amount * 2, 2)", "+ 1"},
		{"Round(amount * 2, 2) * (32767 + 1)", "* 2"},
	} {
		t.Run(tc.rhs, func(t *testing.T) {
			text := roundedGrossRHS(tc.rhs)
			_, err := ExecuteFunction(t.Context(), doubleInput(text), "RoundedGross", doubleArguments(math.MaxFloat64, 0), 100, ExecutionCheckRuntime)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ExecutionOverflow {
				t.Fatalf("expected overflow: %v", err)
			}
			number, guest := failure.Number()
			lo, hi := failure.Span.Bounds()
			if !guest || number != 6 || lo != strings.Index(text, tc.operator) || hi != lo+1 {
				t.Fatalf("guest=%d (%t), bytes=[%d,%d)", number, guest, lo, hi)
			}
		})
	}
}

func TestDoubleRoundUnsupportedSource(t *testing.T) {
	for _, rhs := range []string{
		"Round()", "Round(amount)", "Round(amount, 2, 2)", "Round(, 2)",
		"Round(number:=amount, 2)", "Round(amount, decimals:=2)", "VBA.Round(amount, 2)",
		"Round(1 + 2, 2)", "Round(\"1\", 2)", "Round(missing, 2)",
		"Round(amount, 0)", "Round(amount, 3)", "Round(amount, -2)", "Round(amount, 02)",
		"Round(amount, 2&)", "Round(amount, (2))", "Round(amount, 1+1)", "Round(amount, rate)",
		"Round(Round(amount, 2), 2)", "Round(amount + Round(rate, 2), 2)",
	} {
		t.Run(rhs, func(t *testing.T) { requireUnsupportedRound(t, roundedGrossRHS(rhs), "RoundedGross") })
	}
	for _, tc := range []struct{ name, text, entry string }{
		{"formal-shadow", strings.Replace(roundedGrossSource, "ByVal rate", "ByVal rOuNd", 1), "RoundedGross"},
		{"result-shadow", strings.ReplaceAll(roundedGrossSource, "RoundedGross", "Round"), "Round"},
		{"byref", strings.Replace(roundedGrossSource, "ByVal amount", "ByRef amount", 1), "RoundedGross"},
		{"local", strings.Replace(roundedGrossSource, "    RoundedGross", "    Dim x As Double\n    RoundedGross", 1), "RoundedGross"},
		{"callee", roundedGrossSource + "Private Function Helper() As Long\nEnd Function\n", "RoundedGross"},
	} {
		t.Run(tc.name, func(t *testing.T) { requireUnsupportedRound(t, tc.text, tc.entry) })
	}
	// An unused entry or parameter name does not reserve the intrinsic's name.
	for _, text := range []string{
		strings.Replace(roundedGrossRHS("amount"), "ByVal rate", "ByVal Round", 1),
		roundedGrossRHS("rOuNd"),
	} {
		text = strings.ReplaceAll(text, "ByVal rate", "ByVal Round")
		value, err := ExecuteFunction(t.Context(), doubleInput(text), "RoundedGross", doubleArguments(1, 1), 100, ExecutionCheckRuntime)
		if err != nil || value.Value.Double != 1 {
			t.Fatalf("bare formal with unused intrinsic name: %+v, %v", value, err)
		}
	}
	text := strings.ReplaceAll(roundedGrossRHS("amount"), "RoundedGross", "Round")
	if got, err := ExecuteFunction(t.Context(), doubleInput(text), "Round", doubleArguments(1, 0), 100, ExecutionCheckRuntime); err != nil || got.Value.Double != 1 {
		t.Fatalf("own result named Round: %+v, %v", got, err)
	}
}

func requireUnsupportedRound(t *testing.T, text, entry string) {
	t.Helper()
	got, err := ExecuteFunction(t.Context(), doubleInput(text), entry, doubleArguments(10.125, 0), 100, ExecutionCheckRuntime)
	failure, ok := errors.AsType[*ExecutionError](err)
	if !ok || failure.Code != ExecutionUnsupported || got.Value.Type != "" || got.Instructions != 0 {
		t.Fatalf("expected pre-execution unsupported source: %+v, %v", got, err)
	}
	if _, hasGuest := failure.Number(); hasGuest {
		t.Fatalf("source rejection carried a guest number: %v", failure)
	}
}

func TestDoubleRoundBudget(t *testing.T) {
	for _, budget := range []uint64{0, 12, 13} {
		got, err := ExecuteFunction(t.Context(), doubleInput(roundedGrossSource), "RoundedGross", doubleArguments(10.125, 0), budget, ExecutionCheckRuntime)
		failure, ok := errors.AsType[*ExecutionError](err)
		switch budget {
		case 0:
			if !ok || failure.Code != ExecutionInvalidInput {
				t.Fatalf("zero budget: %+v %v", got, err)
			}
		case 12:
			if !ok || failure.Code != ExecutionBudget {
				t.Fatalf("call budget: %+v %v", got, err)
			}
			lo, hi := failure.Span.Bounds()
			if lo != 120 || hi != 149 {
				t.Fatalf("budget bytes=[%d,%d)", lo, hi)
			}
		case 13:
			if err != nil || got.Instructions != 13 || got.Value.Double != 10.12 {
				t.Fatalf("exact budget: %+v %v", got, err)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := ExecuteFunction(ctx, doubleInput(roundedGrossSource), "RoundedGross", doubleArguments(10.125, 0), 12, ExecutionCheckRuntime)
	if failure, ok := errors.AsType[*ExecutionError](err); !ok || failure.Code != ExecutionCancelled {
		t.Fatalf("pre-cancelled: %v", err)
	}
}

func TestDoubleRoundSourceAndBoundMutations(t *testing.T) {
	for _, tc := range []struct {
		name    string
		raw     func(*syntax.Expression)
		checked func(*checkedExpression)
		bound   func(*boundValue, *boundProcedure)
	}{
		{name: "qualifier", raw: func(e *syntax.Expression) { e.Call.Qualifier = e.Call.Name }},
		{name: "label", raw: func(e *syntax.Expression) { e.Call.Arguments[0].Label = e.Call.Name }},
		{name: "omitted", raw: func(e *syntax.Expression) { e.Call.Arguments[0].Omitted = e.Call.Name }},
		{name: "group", raw: func(e *syntax.Expression) { e.Call.Arguments[0].Group = e }},
		{name: "array-indices-missing", raw: func(e *syntax.Expression) { e.ArrayIndices = nil }},
		{name: "array-indices-replaced", raw: func(e *syntax.Expression) { e.ArrayIndices[0] = e.ArrayIndices[1] }},
		{name: "array-indices-cycle", raw: func(e *syntax.Expression) { e.ArrayIndices[0] = e }},
		{name: "argument-cycle", raw: func(e *syntax.Expression) { e.Call.Arguments[0].Expression.Left = e.Call.Arguments[0].Expression }},
		{name: "forbidden-cycle", raw: func(e *syntax.Expression) { e.Left = e }},
		{name: "argument-order", raw: func(e *syntax.Expression) { a := e.Call.Arguments; a[0], a[1] = a[1], a[0] }},
		{name: "foreign-snapshot", raw: func(e *syntax.Expression) {
			a := &e.Call.Arguments[1].Value
			foreign, _ := source.NewSnapshot(a.Span.Source().Text())
			lo, hi := a.Span.Bounds()
			a.Span, _ = foreign.Span(lo, hi)
		}},
		{name: "checked-intrinsic", checked: func(e *checkedExpression) { e.intrinsic = intrinsic.CDbl }},
		{name: "checked-type", checked: func(e *checkedExpression) { e.arguments[1].typ = "Long" }},
		{name: "checked-cycle", checked: func(e *checkedExpression) { e.arguments[0] = e }},
		{name: "checked-array", checked: func(e *checkedExpression) { e.array = &checkedArrayElement{index: e} }},
		{name: "bound-argument-order", bound: func(v *boundValue, _ *boundProcedure) { a := v.arguments; a[0], a[1] = a[1], a[0] }},
		{name: "bound-cycle", bound: func(v *boundValue, _ *boundProcedure) { v.arguments[0] = *v }},
		{name: "bound-forbidden-cycle", bound: func(v *boundValue, _ *boundProcedure) { v.unary = v }},
		{name: "bound-role", bound: func(v *boundValue, p *boundProcedure) { v.arguments[0].binary.left.declaration = p.result }},
		{name: "bound-conversion", bound: func(v *boundValue, _ *boundProcedure) { v.arguments[0].binary.rightConversion = letConversion{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkRuntime(doubleInput(roundedGrossRHS("Round(amount * (1 + rate), 2) + rate")))
			if err != nil || got.ir == nil || !got.ir.coverage.complete() {
				t.Fatalf("control: gaps=%v err=%v", got.Gaps, err)
			}
			m := got.ir
			p := &m.procedures[0]
			if tc.raw != nil {
				tc.raw(m.original.module.Items[1].Body[0].Arithmetic.Left)
			}
			if tc.checked != nil {
				tc.checked(m.original.checks.ValueAssignments[0].expression.left)
			}
			if tc.bound != nil {
				tc.bound(&p.operations[0].assignment.value.binary.left, p)
			}
			requireDoublePreparationRejection(t, m, "RoundedGross")
			if tc.bound == nil {
				rebuilt := buildBoundModule(m.original.module, &m.original.checks, m.symbols)
				if rebuilt.coverage.complete() {
					t.Fatal("damaged Round had complete coverage")
				}
			}
		})
	}
}

func TestDoubleRoundStaticAndUserFunctionIsolation(t *testing.T) {
	const userRound = `Option Explicit
Public Function Round(ByVal value As Long, ByVal places As Long) As Long
    Round = value + places
End Function
`
	for _, tc := range []struct {
		text, member string
		visible      bool
	}{
		{roundedGrossSource, "RoundedGross", false},
		{userRound, "Round", true},
	} {
		t.Run(tc.member, func(t *testing.T) {
			consumer := "Option Explicit\nSub Entry()\n    Call Provider." + tc.member + "(1, 2)\nEnd Sub\n"
			project, err := NewProjectWithReferenceNames("ReviewProject", []ModuleInput{
				{Name: "Provider", Text: tc.text, AttributesKnownEmpty: true},
				{Name: "Consumer", Text: consumer, AttributesKnownEmpty: true},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			result, err := CheckProject(project)
			if err != nil {
				t.Fatal(err)
			}
			local, err := Check(doubleInput(tc.text))
			if err != nil {
				t.Fatal(err)
			}
			provider := result.Modules[0].Result
			for _, checks := range []Result{local, provider} {
				if checks.moduleNames.complete != tc.visible || (len(checks.moduleNames.procedures[strings.ToLower(tc.member)]) == 1) != tc.visible {
					t.Fatalf("provider visibility of %s: %+v", tc.member, checks.moduleNames)
				}
			}
			got := result.Modules[1].Result
			if tc.visible {
				if len(got.Calls) != 1 || !got.Calls[0].ArgumentsChecked || got.Calls[0].Declaration.Text != "Round" {
					t.Fatalf("user Round call: %+v, gaps=%+v", got.Calls, got.Gaps)
				}
			} else if len(got.Calls) != 0 || len(got.Gaps) != 1 || got.Gaps[0].Code != "compile.call-lookup-unverified" {
				t.Fatalf("Double call resolved: %+v, gaps=%+v", got.Calls, got.Gaps)
			}
		})
	}
	asLong := `Option Explicit
Public Function Main(ByVal n As Long) As Long
    Main = Round(n, 2)
End Function
`
	args := []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 10}}
	if got, err := ExecuteFunction(t.Context(), doubleInput(asLong), "Main", args, 100, ExecutionCheckRuntime); err == nil || got.Value.Type != "" {
		t.Fatalf("Round leaked into Long: %+v, %v", got, err)
	}
	withUserRound := asLong + strings.Replace(strings.TrimPrefix(userRound, "Option Explicit\n"), "Public Function", "Private Function", 1)
	if got, err := ExecuteFunction(t.Context(), doubleInput(withUserRound), "Main", args, 100, ExecutionCheckRuntime); err != nil || got.Value.Type != "Long" || got.Value.Long != 12 {
		t.Fatalf("Long user Round: %+v, %v", got, err)
	}
}

func TestRejectRoundDirectCallProjectedAsArithmeticAssignment(t *testing.T) {
	const text = `Option Explicit
Public Function Fee(ByVal a As Double, ByVal b As Double) As Double
    Fee = Round(a, 2)
End Function
`
	checked, err := checkRuntime(doubleInput(text))
	if err != nil || checked.ir == nil || !checked.ir.coverage.complete() {
		t.Fatalf("invalid control: %v", err)
	}
	m := checked.ir
	stmt := &m.original.module.Items[1].Body[0]
	if stmt.Kind != syntax.ValueAssignment || stmt.Expression == nil {
		t.Fatal("expected the whole-RHS call to be a ValueAssignment")
	}
	call := stmt.Expression
	stmt.Kind = syntax.ArithmeticAssignment
	stmt.Expression = nil
	stmt.Arithmetic = &syntax.Expression{
		Kind: syntax.FunctionCallExpression, Site: stmt.Value, Call: call,
		ArrayIndices: []*syntax.Expression{
			{Kind: syntax.NameExpression, Site: call.Arguments[0].Value},
			{Kind: syntax.NumberExpression, Site: call.Arguments[1].Value},
		},
	}

	if ok, err := m.validateDoubleEntry(&m.procedures[0], false); ok || err == nil {
		t.Fatalf("accepted a parser-impossible whole-RHS shape: %t, %v", ok, err)
	}
	requireDoublePreparationRejection(t, m, "Fee")
	if buildBoundModule(m.original.module, &m.original.checks, m.symbols).coverage.complete() {
		t.Fatal("raw representation mismatch left coverage complete")
	}
}
