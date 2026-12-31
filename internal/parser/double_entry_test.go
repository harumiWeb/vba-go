package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestDoubleEntrySyntax(t *testing.T) {
	const header = "Public Function Charge(ByVal x As Double, ByVal y As Double) As Double"
	const text = "Option Explicit\n" + header + "\n    Charge = (y + x) * y\nEnd Function\n"
	d := parse(t, text)
	m, err := d.Syntax()
	d.Close()
	if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || m.Items[0].Kind != syntax.Explicit {
		t.Fatalf("Double entry module: %+v, %v", m, err)
	}
	proc := m.Items[1]
	if proc.Kind != syntax.Function || proc.Private || len(proc.Parameters) != 2 || len(proc.Body) != 1 {
		t.Fatalf("Double entry declaration: %+v", proc)
	}
	at := func(a syntax.Atom, offset int, want string) {
		t.Helper()
		start, end := a.Span.Bounds()
		if a.Span.Source() != m.Source || start != offset || end != start+len(want) ||
			a.Text != want || m.Source.Text()[start:end] != want {
			t.Fatalf("atom %+v: want %q at byte %d", a, want, offset)
		}
	}
	at(proc.Name, strings.Index(text, "Charge("), "Charge")
	at(proc.Type, len("Option Explicit\n"+header)-len("Double"), "Double")
	for i, name := range []string{"x", "y"} {
		formal := proc.Parameters[i]
		if formal.PassingMode != syntax.ByVal || formal.Optional.Text != "" || formal.ArrayBounds.Text != "" || formal.ParamArray.Text != "" {
			t.Fatalf("formal %d: %+v", i, formal)
		}
		start := strings.Index(text, "ByVal "+name)
		at(formal.Passing, start, "ByVal")
		at(formal.Name, start+len("ByVal "), name)
		at(formal.Type, start+len("ByVal x As "), "Double")
	}
	value := proc.Body[0].Arithmetic
	if value == nil || value.Kind != syntax.BinaryExpression || value.Left == nil ||
		value.Left.Kind != syntax.GroupExpression || value.Left.Left == nil ||
		value.Left.Left.Kind != syntax.BinaryExpression || value.Right == nil ||
		value.Left.Left.Left == nil || value.Left.Left.Right == nil {
		t.Fatalf("grouped Double RHS: %+v", value)
	}
	at(value.Operator, strings.Index(text, "*"), "*")
	at(value.Left.Site, strings.Index(text, "(y + x)"), "(y + x)")
	at(value.Left.Left.Left.Site, strings.Index(text, "y +"), "y")
	at(value.Left.Left.Right.Site, strings.Index(text, "x)"), "x")
	at(value.Right.Site, strings.LastIndex(text, " y")+1, "y")
}
