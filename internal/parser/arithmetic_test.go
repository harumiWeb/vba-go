package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestDetachedArithmetic(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nFunction Calculate(ByVal a As Long) As Long\nCalculate = (a + 2) * 10\nEnd Function\n", "\n", newline)
		d := parse(t, text)
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 1 {
			t.Fatalf("normalize: %+v %v", m, err)
		}
		item := m.Items[1].Body[0]
		e := item.Arithmetic
		if item.Kind != syntax.ArithmeticAssignment || e == nil || e.Kind != syntax.BinaryExpression || e.Operator.Text != "*" || e.Left.Kind != syntax.GroupExpression || e.Left.Left.Kind != syntax.BinaryExpression || e.Left.Left.Operator.Text != "+" || e.Left.Left.Left.Kind != syntax.NameExpression || e.Right.Kind != syntax.NumberExpression {
			t.Fatalf("AR03 CST structure lost: %+v", e)
		}
		// Fixed input offsets, including parenthesis and operator sites, after Close.
		for _, atom := range []syntax.Atom{e.Site, e.Operator, e.Left.Site, e.Left.Left.Site, e.Left.Left.Operator, e.Left.Left.Left.Site, e.Left.Left.Right.Site, e.Right.Site} {
			start, end := atom.Span.Bounds()
			want := strings.Index(text, atom.Text)
			// Parameter 'a' also occurs earlier, so locate the RHS explicitly.
			if atom.Text == "a" {
				want = strings.Index(text, "(a +") + 1
			}
			if atom.Span.Source() != m.Source || start != want || end != want+len(atom.Text) {
				t.Fatalf("AR07 detached span: %+v want %d", atom, want)
			}
		}
	}
}

func TestUnsupportedArithmeticIsNotPartiallyNormalized(t *testing.T) {
	for _, expression := range []string{"a / 10", "a * (b / 2)", "a * Other.Value()", "a + \"x\"", "a * _\n10", "a *", "(a + 2", "a > 10", "a And 10", "+a * 10"} {
		t.Run(expression, func(t *testing.T) {
			d := parse(t, "Option Explicit\nFunction Calculate(ByVal a As Long) As Long\nCalculate = "+expression+"\nEnd Function\n")
			m, err := d.Syntax()
			d.Close()
			if err != nil {
				t.Fatal(err)
			}
			for _, proc := range m.Items {
				for _, item := range proc.Body {
					if item.Kind == syntax.ArithmeticAssignment {
						t.Fatalf("AR06 unsupported syntax accepted: %+v", item)
					}
				}
			}
		})
	}
}

func TestUnaryMinusNormalizesRawOperatorAndPrecedence(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nPublic Function Calculate(ByVal a As Long) As Long\nCalculate = -a * 10\nEnd Function\n", "\n", newline)
		doc := parse(t, text)
		module, err := doc.Syntax()
		doc.Close()
		if err != nil || len(module.Recovery) != 0 || len(module.Items) != 2 || len(module.Items[1].Body) != 1 {
			t.Fatalf("normalize unary minus: %+v %v", module, err)
		}
		expression := module.Items[1].Body[0].Arithmetic
		if expression == nil || expression.Kind != syntax.BinaryExpression || expression.Operator.Text != "*" || expression.Left.Kind != syntax.UnaryExpression || expression.Left.Operator.Text != "-" || expression.Left.Left.Kind != syntax.NameExpression {
			t.Fatalf("unary precedence/shape: %+v", expression)
		}
		for _, operator := range []syntax.Atom{expression.Operator, expression.Left.Operator} {
			start, end := operator.Span.Bounds()
			if operator.Span.Source() != module.Source || end-start != len(operator.Text) || text[start:end] != operator.Text {
				t.Fatalf("operator span %q = [%d,%d)", operator.Text, start, end)
			}
		}

		grouped := strings.Replace(text, "Calculate = -a * 10", "Calculate = -(a * 10)", 1)
		groupDoc := parse(t, grouped)
		groupModule, err := groupDoc.Syntax()
		groupDoc.Close()
		if err != nil || len(groupModule.Recovery) != 0 {
			t.Fatalf("normalize grouped unary minus: %+v %v", groupModule, err)
		}
		groupExpression := groupModule.Items[1].Body[0].Arithmetic
		if groupExpression == nil || groupExpression.Kind != syntax.UnaryExpression || groupExpression.Operator.Text != "-" || groupExpression.Left.Kind != syntax.GroupExpression || groupExpression.Left.Left.Kind != syntax.BinaryExpression || groupExpression.Left.Left.Operator.Text != "*" {
			t.Fatalf("grouped unary shape: %+v", groupExpression)
		}
	}
}

func TestSignedNumberTokenNormalizesToUnaryMinusWithOperatorSpan(t *testing.T) {
	const text = "Option Explicit\nPublic Function Calculate(ByVal a As Long) As Long\nCalculate = -1\nEnd Function\n"
	doc := parse(t, text)
	module, err := doc.Syntax()
	doc.Close()
	if err != nil || len(module.Recovery) != 0 || len(module.Items) != 2 || len(module.Items[1].Body) != 1 {
		t.Fatalf("normalize signed number token: %+v %v", module, err)
	}
	expression := module.Items[1].Body[0].Arithmetic
	if expression == nil || expression.Kind != syntax.UnaryExpression || expression.Operator.Text != "-" || expression.Left.Kind != syntax.NumberExpression || expression.Left.Site.Text != "1" {
		t.Fatalf("signed number token was not normalized as unary minus: %+v", expression)
	}
	for _, test := range []struct {
		atom syntax.Atom
		want string
	}{{expression.Operator, "-"}, {expression.Left.Site, "1"}} {
		start, end := test.atom.Span.Bounds()
		if test.atom.Text != test.want || test.atom.Span.Source() != module.Source || text[start:end] != test.want {
			t.Fatalf("normalized token %q does not match its CST span", test.want)
		}
	}
}

func TestStringConcatenationNormalizesWithOperatorSpan(t *testing.T) {
	const text = "Option Explicit\nPublic Function Join(ByVal a As String) As String\nJoin = a & \"x\"\nEnd Function\n"
	doc := parse(t, text)
	module, err := doc.Syntax()
	doc.Close()
	if err != nil || len(module.Recovery) != 0 || len(module.Items) != 2 || len(module.Items[1].Body) != 1 {
		t.Fatalf("normalize String concatenation: %+v %v", module, err)
	}
	item := module.Items[1].Body[0]
	if item.Kind != syntax.ArithmeticAssignment || item.Arithmetic == nil || item.Arithmetic.Operator.Text != "&" {
		t.Fatalf("String concatenation expression was not retained: %+v", item)
	}
	start, end := item.Arithmetic.Operator.Span.Bounds()
	if module.Source.Text()[start:end] != "&" {
		t.Fatalf("operator span does not cover &: %d..%d", start, end)
	}
}

func TestRecursiveFunctionCallsNormalizeInsideArithmetic(t *testing.T) {
	const text = "Option Explicit\nPublic Function Fibonacci(ByVal n As Long) As Long\n" +
		"Fibonacci = Fibonacci(n - 1) + Fibonacci(n - 2)\nEnd Function\n"
	doc := parse(t, text)
	module, err := doc.Syntax()
	doc.Close()
	if err != nil || len(module.Recovery) != 0 || len(module.Items) != 2 || len(module.Items[1].Body) != 1 {
		t.Fatalf("normalize recursive expression: %+v %v", module, err)
	}
	value := module.Items[1].Body[0].Arithmetic
	if value == nil || value.Kind != syntax.BinaryExpression || value.Operator.Text != "+" || value.Left.Kind != syntax.FunctionCallExpression || value.Right.Kind != syntax.FunctionCallExpression {
		t.Fatalf("calls were not preserved in the arithmetic tree: %+v", value)
	}
	for i, want := range []string{"n - 1", "n - 2"} {
		call := value.Left
		if i == 1 {
			call = value.Right
		}
		if call.Call == nil || call.Call.Kind != syntax.SimpleValueCall || call.Call.Name.Text != "Fibonacci" || len(call.Call.Arguments) != 1 || call.Call.Arguments[0].Expression == nil || call.Call.Arguments[0].Value.Text != want {
			t.Fatalf("call %d argument shape: %+v", i, call)
		}
		start, end := call.Call.Span.Bounds()
		if call.Call.Span.Source() != module.Source || module.Source.Text()[start:end] != "Fibonacci("+want+")" {
			t.Fatalf("call %d span/source identity lost", i)
		}
	}
}
