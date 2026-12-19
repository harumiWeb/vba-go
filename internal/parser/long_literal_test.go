package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestDecimalLongCSTAndDetachedAtom(t *testing.T) {
	for _, literal := range []string{"32766", "32767", "32768", "32769", "2147483646", "2147483647", "2147483648", "00032768"} {
		for _, nl := range []string{"\n", "\r\n"} {
			text := "\ufeff" + strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Work()\nDim n As Long\nn = "+literal+"\nEnd Sub\n", "\n", nl)
			d := parse(t, text)
			found := false
			if err := d.Read(func(root *sitter.Node, input string) {
				var visit func(*sitter.Node)
				visit = func(n *sitter.Node) {
					if n.Kind() == "assignment_statement" {
						right := n.ChildByFieldName("right")
						if right == nil || right.Kind() != "number_literal" || right.HasError() || right.IsMissing() || input[right.StartByte():right.EndByte()] != literal {
							t.Fatalf("DL06 actual CST literal: %s", n.ToSexp())
						}
						found = true
					}
					for i := range n.NamedChildCount() {
						visit(n.NamedChild(i))
					}
				}
				visit(root)
			}); err != nil {
				t.Fatal(err)
			}
			m, err := d.Syntax()
			d.Close()
			if err != nil || !found || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 2 {
				t.Fatalf("DL06 normalization: %+v %v", m, err)
			}
			a := m.Items[1].Body[1]
			start, end := a.Value.Span.Bounds()
			if a.Kind != syntax.Assignment || a.Value.Text != literal || a.LiteralKind != 0 || a.Value.Span.Source() != m.Source || text[start:end] != literal || start != strings.Index(text, "n = ")+4 {
				t.Fatalf("DL06 detached exact token: %+v", a)
			}
		}
	}
}
