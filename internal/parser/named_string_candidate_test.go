package parser

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestNamedStringCandidateDetachedAndFinite(t *testing.T) {
	for _, tc := range []struct {
		text  string
		count int
		known bool
	}{
		{`Main = G(token:="", quota:=n)`, 1, false},
		{`Main = G(quota:=n, token:="猫😀")`, 1, false},
		{`Main = G(token:="A""B")`, 1, false},
		{`Main = G(token:="A", n, other:=row)`, 1, false},
		{`Main = G(token:=row, quota:=n)`, 0, true},
		{`Main = G("A", n)`, 0, true},
		{`Main = G(token:=("A"), quota:=n)`, 0, false},
		{`Main = G(token:="A", quota:=1)`, 0, false},
		{`Main = G(token:="A", quota:=n, extra:=n, more:=n)`, 0, false},
		{`Main = G(token:="A", quota:="B")`, 0, false},
		{`Main = G(token:="A",)`, 0, false},
		{`Main = G(token:="A", quota:=n) + 1`, 0, false},
		{`Main = M.G(token:="A", quota:=n)`, 0, false},
		{`a(0) = G(token:="A", quota:=n)`, 0, false},
		{`Call G(token:="A", quota:=n)`, 0, false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			d := parse(t, "Option Explicit\nPublic Function Main(ByVal n As Long) As Long\n"+tc.text+"\nEnd Function\n")
			m, err := d.Syntax()
			if err != nil {
				t.Fatal(err)
			}
			d.Close()
			if len(m.NamedStringCandidates) != tc.count {
				t.Fatalf("candidates %+v", m.NamedStringCandidates)
			}
			item := m.Items[1].Body[0]
			if item.Expression != nil && item.Expression.ArgumentsKnown != tc.known {
				t.Fatalf("general known changed %+v", item.Expression)
			}
			for _, c := range m.NamedStringCandidates {
				if c.Procedure != m.Items[1].Span || c.Statement != item.Span || c.Target != item.Name || c.Call != item.Value || c.Count < 1 || c.Count > 3 || c.BodyIndex != 0 {
					t.Fatalf("detached context %+v", c)
				}
				for i := 0; i < c.Count; i++ {
					a := c.Actuals[i]
					lo, hi := a.Value.Span.Bounds()
					if a.Value.Span.Source() != m.Source || m.Source.Text()[lo:hi] != a.Value.Text || a.Kind != syntax.NameExpression && a.Kind != syntax.StringExpression {
						t.Fatalf("detached leaf %+v", a)
					}
				}
			}
		})
	}
}
