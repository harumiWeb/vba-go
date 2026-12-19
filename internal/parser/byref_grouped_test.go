package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestByRefGroupedCSTObservation(t *testing.T) {
	for _, tc := range []struct {
		statement, list string
		groups          int
	}{
		{"Call Provider.Work(x)", "( identifier )", 0},
		{"Call Work(x)", "( identifier )", 0},
		{"Call Work((x))", "( parenthesized_expression )", 1},
		{"Call Provider.Work((x))", "( parenthesized_expression )", 1},
		{"Call Provider.Work(((x)))", "( parenthesized_expression )", 2},
		{"Call Provider.Work(amount:=(x))", "( named_argument )", 1},
		{"r = Work((1))", "( parenthesized_expression )", 1},
		// The grammar treats this Call-less spelling as a call_expression;
		// the existing normalizer must keep it unsupported, without text repair.
		{"Provider.Work (x)", "( identifier )", 0},
	} {
		d := parse(t, "Option Explicit\nSub Main()\n"+tc.statement+"\nEnd Sub\n")
		if err := d.Read(func(root *sitter.Node, text string) {
			t.Logf("BRG01 CST %s: %s", tc.statement, root.ToSexp())
			if root.HasError() {
				t.Fatal("unexpected recovery")
			}
			groups, lists := 0, 0
			walk(root, func(n *sitter.Node) {
				if n.Kind() == "parenthesized_expression" {
					groups++
				}
				if n.Kind() != "argument_list" {
					return
				}
				lists++
				var kinds []string
				for i := range n.ChildCount() {
					kinds = append(kinds, n.Child(i).Kind())
				}
				if strings.Join(kinds, " ") != tc.list {
					t.Fatalf("children=%v want %s", kinds, tc.list)
				}
			})
			if groups != tc.groups || lists != 1 {
				t.Fatalf("groups=%d lists=%d", groups, lists)
			}
		}); err != nil {
			t.Fatal(err)
		}
		d.Close()
	}
}

func TestByRefGroupedDetachedSyntax(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Main()\nCall Provider.Work(b:=((x)), a:=(32767))\nEnd Sub\n", "\n", eol)
		d := parse(t, text)
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Recovery) != 0 {
			t.Fatalf("BRG07 detached syntax: %v %+v", err, m)
		}
		c := m.Items[1].Body[0]
		if !c.ArgumentsKnown || len(c.Arguments) != 2 || c.Arguments[0].Label.Text != "b" || c.Arguments[1].Label.Text != "a" {
			t.Fatal("BRG03 argument order")
		}
		for _, a := range c.Arguments {
			if a.Group == nil || a.Group.Site != a.Value {
				t.Fatal("BRG01 group lost")
			}
			for e := a.Group; e != nil; e = e.Left {
				start, end := e.Site.Span.Bounds()
				if e.Site.Span.Source() != m.Source || text[start:end] != e.Site.Text {
					t.Fatal("BRG07 snapshot/span")
				}
				if e.Kind != syntax.GroupExpression && e.Kind != syntax.NameExpression && e.Kind != syntax.NumberExpression {
					t.Fatal("BRG04 unsupported expression normalized")
				}
			}
		}
	}
	for _, statement := range []string{"Provider.Work (x)", "Provider.Work ((x))"} {
		d := parse(t, "Option Explicit\nSub Main()\n"+statement+"\nEnd Sub\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil || m.Items[1].Body[0].Kind != syntax.Unknown {
			t.Fatal("BRG04 Call-less grammar observation repaired by heuristic")
		}
	}
}
