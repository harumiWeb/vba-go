package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestStructuredExitCST(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := "\ufeff" + strings.ReplaceAll("' 日本語😀\nSub Work()\nIf False Then\nExit Sub\nElse\nExit Function\nEnd If\nFor i = 1 To 2\neXiT\tFoR\nExit Sub\nNext i\nEnd Sub\n", "\n", nl)
		d, err := ParseStandardModule(text)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		err = d.Read(func(root *sitter.Node, _ string) {
			t.Log(root.ToSexp())
			if root.HasError() {
				t.Fatal(root.ToSexp())
			}
			var visit func(*sitter.Node)
			visit = func(n *sitter.Node) {
				if n.Kind() == "exit_statement" {
					count++
					if n.ChildCount() != 0 {
						t.Fatal("Exit stopped being a CST leaf")
					}
				}
				for i := range n.NamedChildCount() {
					visit(n.NamedChild(i))
				}
			}
			visit(root)
		})
		if err != nil || count != 4 {
			t.Fatalf("%d %v", count, err)
		}
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Items) != 1 || len(m.Items[0].Body) != 2 {
			t.Fatalf("%+v %v", m, err)
		}
		branch, loop := m.Items[0].Body[0], m.Items[0].Body[1]
		if branch.Kind != syntax.BlockIf || loop.Kind != syntax.ForNext || len(branch.Body) != 1 || len(branch.Alternative) != 1 || len(loop.Body) != 2 {
			t.Fatal("CST structure lost")
		}
		items := []syntax.Item{branch.Body[0], branch.Alternative[0], loop.Body[0], loop.Body[1]}
		kinds := []syntax.Kind{syntax.ExitSub, syntax.ExitFunction, syntax.ExitFor, syntax.ExitSub}
		for i, spelling := range []string{"Exit Sub", "Exit Function", "eXiT\tFoR", "Exit Sub"} {
			start, end := items[i].Span.Bounds()
			if items[i].Kind != kinds[i] || text[start:end] != spelling || items[i].Span.Source() != m.Source {
				t.Fatal("original structured Exit span lost")
			}
		}
	}
}
