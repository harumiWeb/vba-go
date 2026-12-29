package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestVariantArrayEntryKeepsCallAndIndexSites(t *testing.T) {
	text := "Option Explicit\r\nPublic Function ColumnKind(ByVal rowData As Variant, ByVal col As Long) As Long\r\n" +
		"    ColumnKind = VarType(ROWDATA(Col))\r\nEnd Function\r\n"
	doc, err := ParseStandardModule(text)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	m, err := doc.Syntax()
	if err != nil || len(m.Items) != 2 || len(m.Recovery) != 0 || !m.TokenInventoryComplete {
		t.Fatalf("module = %+v / %v", m, err)
	}
	p := m.Items[1]
	if p.Kind != syntax.Function || len(p.Parameters) != 2 || len(p.Body) != 1 ||
		p.Parameters[0].Type.Text != "Variant" || p.Parameters[1].Type.Text != "Long" {
		t.Fatalf("declaration = %+v", p)
	}
	stmt := p.Body[0]
	outer := stmt.Expression
	if stmt.Kind != syntax.ValueAssignment || outer == nil || !outer.ArgumentsKnown || len(outer.Arguments) != 1 {
		t.Fatalf("assignment = %+v", stmt)
	}
	arg := outer.Arguments[0]
	inner := arg.Expression
	if inner == nil || inner.Kind != syntax.FunctionCallExpression || inner.Site != arg.Value || inner.Call == nil ||
		inner.Call.Span != arg.Value.Span || !inner.Call.ArgumentsKnown || len(inner.Call.Arguments) != 1 ||
		len(inner.ArrayIndices) != 1 || inner.ArrayIndices[0].Kind != syntax.NameExpression ||
		inner.Call.Arguments[0] != (syntax.Argument{Value: inner.ArrayIndices[0].Site}) {
		t.Fatalf("inner argument = %+v / %+v", arg, inner)
	}
	rhs := strings.Index(text, "VarType")
	for _, a := range []syntax.Atom{outer.Name, inner.Site, inner.Call.Name, inner.ArrayIndices[0].Site} {
		start, end := a.Span.Bounds()
		if a.Span.Source() != m.Source || start != rhs+strings.Index(text[rhs:], a.Text) || text[start:end] != a.Text {
			t.Fatalf("unexpected token %q at [%d,%d)", a.Text, start, end)
		}
	}
}
