package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestForNextDetachedStructure(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\nSub Work()\n' 日本語😀\nDim i As Long\nFor i = (1 + 2) To i * 3 Step 0 - 1\ni = i + 1\nNext I\nFor i = 0 To 0\nNext\nEnd Sub\n", "\n", eol)
		d := parse(t, text)
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 3 {
			t.Fatalf("FN07: %+v", m)
		}
		a, b := m.Items[1].Body[1], m.Items[1].Body[2]
		if a.Kind != syntax.ForNext || a.For.Start.Kind != syntax.GroupExpression || a.For.Limit.Kind != syntax.BinaryExpression || a.For.Step.Operator.Text != "-" || a.For.NextName.Text != "I" || a.For.NextSite.Text != "Next I" || len(a.Body) != 1 {
			t.Fatalf("FN01/07: %+v", a)
		}
		if b.Kind != syntax.ForNext || b.For.Step != nil || b.For.NextName.Span.HasLocation() || b.For.NextSite.Text != "Next" || len(b.Body) != 0 {
			t.Fatalf("FN02/03: %+v", b)
		}
		for _, atom := range []syntax.Atom{a.Name, a.For.Start.Site, a.For.Limit.Site, a.For.Step.Site, a.For.NextName, a.For.NextSite, a.Body[0].Name, b.For.NextSite} {
			start, end := atom.Span.Bounds()
			if atom.Span.Source() != m.Source || text[start:end] != atom.Text {
				t.Fatalf("FN07 lost ownership: %+v", atom)
			}
		}
		start, end := a.Span.Bounds()
		if start != strings.Index(text, "For i") || end != strings.Index(text, "Next I")+len("Next I") {
			t.Fatalf("FN07 loop range %d:%d", start, end)
		}
	}
}

func TestForNextUnsupportedStructure(t *testing.T) {
	for _, statements := range []string{
		"For i = 1 To 2\nFor j = 1 To 2\nNext j, i\n",
		"For i = 1 To 2\nNext i, j\n",
		"For Each i In things\nn = 1\nNext i\n",
		"For i = 1 To 2: n = 1: Next i\n",
		"For i = 1 _\nTo 2\nn = 1\nNext i\n",
		"For i = 1 To 2\nn = 1\n",
		"For i = 1 To 2\nn = 1\nNext obj.i\n",
	} {
		d := parse(t, "Option Explicit\nSub Work()\n"+statements+"End Sub\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		unknown := len(m.Recovery) != 0
		for _, item := range m.Items {
			unknown = unknown || syntax.UnverifiedScope(item)
			for _, child := range item.Body {
				unknown = unknown || syntax.UnverifiedScope(child)
			}
		}
		if !unknown {
			t.Fatalf("FN05 structure accepted: %q %+v", statements, m)
		}
	}
}

func TestNestedForDetachedStructure(t *testing.T) {
	text := "Option Explicit\nSub Work()\nDim i As Long\nDim j As Long\nFor i = 1 To 2\nFor j = i To 2\nn = i + j\nNext j\nNext i\nEnd Sub\n"
	d := parse(t, text)
	m, err := d.Syntax()
	d.Close()
	if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 3 {
		t.Fatalf("nested For syntax was not retained: err=%v module=%+v", err, m)
	}
	outer, inner := m.Items[1].Body[2], m.Items[1].Body[2].Body[0]
	if outer.Kind != syntax.ForNext || inner.Kind != syntax.ForNext || len(inner.Body) != 1 || inner.Body[0].Kind != syntax.ArithmeticAssignment || syntax.UnverifiedScope(outer) {
		t.Fatalf("nested For structure incomplete: %+v", outer)
	}
}
