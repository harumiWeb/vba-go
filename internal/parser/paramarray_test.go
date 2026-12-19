package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestParamArrayCSTAndDetached(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Work(ByVal first As Long, ParamArray rest() As Variant)\nEnd Sub\n", "\n", nl)
		d := parse(t, text)
		if err := d.Read(func(root *sitter.Node, _ string) {
			t.Logf("PA06 fixed grammar CST: %s", root.ToSexp())
			if root.HasError() {
				t.Fatal("PA06 declaration recovered")
			}
			found := false
			walk(root, func(n *sitter.Node) {
				if n.Kind() == "parameter" && n.ChildByFieldName("paramarray_modifier") != nil {
					found = true
					for _, field := range []string{"paramarray_modifier", "name", "bounds", "type"} {
						c := n.ChildByFieldName(field)
						if c == nil {
							t.Fatalf("PA06 missing field %s", field)
						}
						t.Logf("%s=%s [%d,%d)", field, c.Kind(), c.StartByte(), c.EndByte())
					}
				}
			})
			if !found {
				t.Fatal("PA06 ParamArray CST absent")
			}
		}); err != nil {
			t.Fatal(err)
		}
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Items) != 2 || m.Items[1].Kind != syntax.Sub || len(m.Items[1].Parameters) != 2 {
			t.Fatalf("PA06 detached signature: %+v %v", m, err)
		}
		p := m.Items[1].Parameters[1]
		if p.PassingMode != syntax.UnknownPassingMode || p.Passing.Text != "" || p.Optional.Text != "" || p.ArrayBounds.Text != "()" || p.ParamArray.Text != "ParamArray" || p.Type.Text != "Variant" {
			t.Fatalf("PA06 implicit ByRef/scalar conflation: %+v", p)
		}
		for _, a := range []syntax.Atom{p.ParamArray, p.ArrayBounds, p.Name, p.Type} {
			start, end := a.Span.Bounds()
			if a.Span.Source() != m.Source || text[start:end] != a.Text {
				t.Fatalf("PA06 source position: %+v", a)
			}
		}
	}
}
