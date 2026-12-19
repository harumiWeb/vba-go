package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestDetachedComparison(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		text := "\ufeff" + strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Work()\nDim flag As Boolean\nflag = ((1 + 2 * 3 < 4))\nIf ((1 + 2 * 3 < 4)) Then\nflag = False\nElse\nflag = True\nEnd If\nEnd Sub\n", "\n", eol)
		d := parse(t, text)
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 3 {
			t.Fatalf("CP02/07 normalize: %+v %v", m, err)
		}
		items := m.Items[1].Body
		if items[1].Kind != syntax.ComparisonAssignment || items[2].Kind != syntax.BlockIf || len(items[2].Body) != 1 || len(items[2].Alternative) != 1 {
			t.Fatalf("CP02 lost assignment/If shape: %+v", items)
		}
		for i, e := range []*syntax.Expression{items[1].Comparison, items[2].Condition} {
			start := strings.Index(text, "((1 + 2 * 3 < 4))")
			if i == 1 {
				start = strings.Index(text, "If ((") + 3
			}
			if e == nil || e.Kind != syntax.GroupExpression || e.Left.Kind != syntax.GroupExpression || e.Left.Left.Kind != syntax.ComparisonExpression {
				t.Fatalf("CP02 groups: %+v", e)
			}
			root := e.Left.Left
			if root.Operator.Text != "<" || root.Left.Operator.Text != "+" || root.Left.Right.Operator.Text != "*" || root.Right.Site.Text != "4" {
				t.Fatalf("CP02 precedence: %+v", root)
			}
			var positions func(*syntax.Expression)
			positions = func(node *syntax.Expression) {
				if node == nil {
					return
				}
				a, b := node.Site.Span.Bounds()
				if a < start || node.Site.Span.Source() != m.Source || text[a:b] != node.Site.Text {
					t.Fatal("CP07 copied expression span")
				}
				if node.Operator.Span.HasLocation() {
					a, b = node.Operator.Span.Bounds()
					if text[a:b] != node.Operator.Text || node.Operator.Span.Source() != m.Source {
						t.Fatal("CP07 copied operator span")
					}
				}
				positions(node.Left)
				positions(node.Right)
			}
			positions(e)
			a, b := e.Site.Span.Bounds()
			if a != start || b != start+len("((1 + 2 * 3 < 4))") {
				t.Fatalf("CP07 byte offsets %d..%d want %d", a, b, start)
			}
		}
	}
}

func TestUnsupportedComparisonsNotPartiallyCopied(t *testing.T) {
	for _, expression := range []string{"True = False", "1 Is 2", "1 Like 2", "1 / 2 < 3", "(1 < 2) < 3", "1 < 2 < 3", "1 < _\n2", "1 <", "(1 < 2", "1 >< 2", "1 =< 2", "1 => 2"} {
		d := parse(t, "Option Explicit\nSub Work()\nDim flag As Boolean\nflag = "+expression+"\nEnd Sub\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, proc := range m.Items {
			for _, item := range proc.Body {
				if item.Kind == syntax.ComparisonAssignment {
					t.Fatalf("CP05 unsupported comparison copied: %q %+v", expression, item)
				}
			}
		}
	}
}
