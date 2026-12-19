package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestBasicLocalDetachedLeaves(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\nSub Work()\nDim b As Boolean\nDim s As String\nb = fAlSe\ns = \"日本語😀é\"\ns = \"a\"\"b\"\ns = \"\"\ns = s\nEnd Sub\n", "\n", eol)
		d := parse(t, text)
		m, err := d.Syntax()
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
		if len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 7 {
			t.Fatalf("BL06: %+v", m)
		}
		items := m.Items[1].Body
		for i, want := range []syntax.ExpressionKind{syntax.BooleanExpression, syntax.StringExpression, syntax.StringExpression, syntax.StringExpression, 0} {
			item := items[i+2]
			if item.Kind != syntax.Assignment || item.LiteralKind != want {
				t.Fatalf("BL01 CST leaf lost: %+v", item)
			}
			start, end := item.Value.Span.Bounds()
			if item.Value.Span.Source() != m.Source || text[start:end] != item.Value.Text {
				t.Fatalf("BL06 detached source: %+v", item)
			}
		}
		if items[3].Value.Text != `"日本語😀é"` || items[4].Value.Text != `"a""b"` || items[5].Value.Text != `""` {
			t.Fatal("BL01 token was decoded or Unicode-normalized")
		}
	}
}

func TestBasicLocalUnsupportedDeclarationShapes(t *testing.T) {
	for _, decl := range []string{"Dim s As String * 3", "Dim s(1) As String", "Dim s As String()", "Dim s As New String", "Dim s"} {
		d := parse(t, "Option Explicit\nSub Work()\n"+decl+"\nEnd Sub\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Items) != 2 || len(m.Items[1].Body) != 1 || m.Items[1].Body[0].Kind != syntax.Unknown {
			t.Fatalf("BL04 unsupported declaration normalized: %+v", m)
		}
	}
}
