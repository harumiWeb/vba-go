package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestDetachedLabelSyntax(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語 😀\nSub Entry()\n  GoTo TaRgEt\n  target:\nEnd Sub\n", "\n", newline)
		d := parse(t, text)
		if err := d.Read(func(root *sitter.Node, _ string) {
			if root.HasError() {
				t.Fatal(root.ToSexp())
			}
		}); err != nil {
			t.Fatal(err)
		}
		m, err := d.Syntax()
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
		if len(m.Items) != 2 || len(m.Items[1].Body) != 2 {
			t.Fatalf("%+v", m)
		}
		body := m.Items[1].Body
		if body[0].Kind != syntax.GoTo || body[0].Name.Text != "TaRgEt" || body[1].Kind != syntax.Label || body[1].Name.Text != "target" {
			t.Fatal(body)
		}
		for _, item := range body {
			start, end := item.Name.Span.Bounds()
			if item.Name.Span.Source() != m.Source || !item.Name.Span.HasLocation() || text[start:end] != item.Name.Text {
				t.Fatalf("lost detached atom: %+v", item)
			}
			start, end = item.Span.Bounds()
			want := "GoTo TaRgEt"
			if item.Kind == syntax.Label {
				want = "target:"
			}
			if item.Span.Source() != m.Source || text[start:end] != want {
				t.Fatalf("lost statement: %+v", item)
			}
		}
	}
}
