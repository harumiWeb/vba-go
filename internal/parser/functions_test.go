package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestFunctionSyntaxOwnership(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nPrivate Function Calculate(ByVal amount As Long) As Long\nCalculate = amount\nDim value As Long\nvalue = Provider.Calculate(17)\nEnd Function\n", "\n", nl)
		doc := parse(t, text)
		m, err := doc.Syntax()
		doc.Close()
		if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 {
			t.Fatalf("FL01/10 normalize: %+v %v", m, err)
		}
		f := m.Items[1]
		if f.Kind != syntax.Function || !f.Private || f.Name.Text != "Calculate" || f.Type.Text != "Long" || len(f.Parameters) != 1 || len(f.Body) != 3 {
			t.Fatalf("header lost: %+v", f)
		}
		if f.Body[0].Kind != syntax.Assignment || f.Body[0].Value.Text != "amount" || f.Body[2].Kind != syntax.ValueAssignment || f.Body[2].Expression == nil {
			t.Fatalf("body/value call lost: %+v", f.Body)
		}
		c := f.Body[2].Expression
		if c.Kind != syntax.QualifiedValueCall || c.Qualifier.Text != "Provider" || c.Name.Text != "Calculate" || !c.ArgumentsKnown || len(c.Arguments) != 1 || c.Arguments[0].Value.Text != "17" {
			t.Fatalf("index expression lost: %+v", c)
		}
		for _, a := range []syntax.Atom{f.Name, f.Type, f.Parameters[0].Name, f.Body[0].Value, c.Qualifier, c.Name, c.Arguments[0].Value} {
			s, e := a.Span.Bounds()
			if a.Span.Source() != m.Source || text[s:e] != a.Text {
				t.Fatalf("CST lifetime leaked: %+v", a)
			}
		}
	}
}

func TestFunctionUnsupportedLayouts(t *testing.T) {
	for _, text := range []string{
		"Function Calculate() As Long: Calculate = 1: End Function\n",
		"Function Calculate() As Long\nCalculate = 1 End Function\n",
		"Function Calculate() As Long\n' continued _\nEnd Function\n",
		"Function Calculate() As Long _\n\nEnd Function\n",
	} {
		t.Run(text, func(t *testing.T) {
			doc := parse(t, text)
			m, err := doc.Syntax()
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range m.Items {
				if item.Kind == syntax.Function {
					t.Fatalf("FL09 incomplete layout normalized: %+v", m)
				}
			}
		})
	}
}
