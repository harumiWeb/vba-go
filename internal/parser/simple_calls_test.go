package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestSimpleIndexShapeOwnership(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\nSub Main()\n' 日本語😀\nx = Calculate(second:=20, first:=10)\nEnd Sub\n", "\n", newline)
		doc := parse(t, text)
		m, err := doc.Syntax()
		doc.Close()
		if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 1 {
			t.Fatalf("SF09 syntax/lifetime: %+v %v", m, err)
		}
		item := m.Items[1].Body[0]
		c := item.Expression
		if item.Kind != syntax.ValueAssignment || c == nil || c.Kind != syntax.SimpleValueCall || c.Qualifier.Span.HasLocation() || c.Name.Text != "Calculate" || !c.ArgumentsKnown || len(c.Arguments) != 2 {
			t.Fatalf("simple index shape lost: %+v", item)
		}
		for _, a := range []syntax.Atom{item.Name, item.Value, c.Name, c.Arguments[0].Label, c.Arguments[0].Value, c.Arguments[1].Label, c.Arguments[1].Value} {
			start, end := a.Span.Bounds()
			if a.Span.Source() != m.Source || text[start:end] != a.Text {
				t.Fatal("simple index atoms depend on closed native tree")
			}
		}
		if c.Arguments[0].Label.Text != "second" || c.Arguments[1].Label.Text != "first" {
			t.Fatal("arguments reordered by parser")
		}
	}
}
