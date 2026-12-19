package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestExitCST(t *testing.T) {
	for _, tc := range []struct {
		text, spelling string
		kind           syntax.Kind
	}{
		{"Sub Work()\nExit Sub\nEnd Sub\n", "Exit Sub", syntax.ExitSub},
		{"Function Work() As Long\neXiT\tFuNcTiOn ' comment\nEnd Function\n", "eXiT\tFuNcTiOn", syntax.ExitFunction},
		{"Sub Work()\nExit Function\nEnd Sub\n", "Exit Function", syntax.ExitFunction},
		{"Sub Work()\nExit For\nEnd Sub\n", "Exit For", syntax.ExitFor},
	} {
		for _, nl := range []string{"\n", "\r\n"} {
			text := "\ufeff' 日本語😀" + nl + strings.ReplaceAll(tc.text, "\n", nl)
			d, err := ParseStandardModule(text)
			if err != nil {
				t.Fatal(err)
			}
			err = d.Read(func(root *sitter.Node, _ string) {
				if root.HasError() {
					t.Fatal(root.ToSexp())
				}
				var proc *sitter.Node
				for i := range root.NamedChildCount() {
					child := root.NamedChild(i)
					if child.Kind() == "sub_declaration" || child.Kind() == "function_declaration" {
						proc = child
					}
				}
				if proc == nil || proc.ChildByFieldName("body") == nil {
					t.Fatal(root.ToSexp())
				}
				n := proc.ChildByFieldName("body").NamedChild(0)
				if n.Kind() != "exit_statement" || n.ChildCount() != 0 || int(n.StartByte()) != strings.Index(text, tc.spelling) || int(n.EndByte()) != strings.Index(text, tc.spelling)+len(tc.spelling) {
					t.Fatalf("EX03: %s [%d,%d)", root.ToSexp(), n.StartByte(), n.EndByte())
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			m, err := d.Syntax()
			d.Close()
			if err != nil || len(m.Recovery) != 0 || len(m.Items) != 1 || len(m.Items[0].Body) != 1 {
				t.Fatalf("%+v %v", m, err)
			}
			item := m.Items[0].Body[0]
			start, end := item.Span.Bounds()
			if item.Kind != tc.kind || item.Span.Source() != m.Source || start != strings.Index(text, tc.spelling) || end != start+len(tc.spelling) || text[start:end] != tc.spelling {
				t.Fatalf("EX03: %+v", item)
			}
		}
	}
}

func TestExitParserPreservesUnsupported(t *testing.T) {
	for _, statement := range []string{"Exit Property", "Exit _\nSub", "ExitSub", "Exit Sub: Exit Sub", "Exit Sub Exit Function", "Exit Sub()"} {
		d, err := ParseStandardModule("Sub Work()\n" + statement + "\nEnd Sub\n")
		if err != nil {
			t.Fatal(err)
		}
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, proc := range m.Items {
			for _, item := range proc.Body {
				if item.Kind == syntax.ExitSub || item.Kind == syntax.ExitFunction || item.Kind == syntax.ExitFor {
					t.Fatalf("EX06 %q repaired: %+v", statement, m)
				}
			}
		}
	}
}

func TestExitDoParserRetainsStandaloneSourceSpan(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := "Sub Work()" + nl + "Do While True" + nl + "Exit Do" + nl + "Loop" + nl + "End Sub" + nl
		d := parse(t, text)
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Recovery) != 0 || len(m.Items) != 1 || len(m.Items[0].Body) != 1 || m.Items[0].Body[0].Kind != syntax.DoWhile || len(m.Items[0].Body[0].Body) != 1 {
			t.Fatalf("Exit Do syntax: err=%v module=%+v", err, m)
		}
		exit := m.Items[0].Body[0].Body[0]
		a, b := exit.Span.Bounds()
		if exit.Kind != syntax.ExitDo || exit.Span.Source() != m.Source || text[a:b] != "Exit Do" {
			t.Fatalf("Exit Do lost its original span: %+v %q", exit, text[a:b])
		}
	}
}
