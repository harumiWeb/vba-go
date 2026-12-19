package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// BI01/02/06: structural expectations precede the implementation in the design
// record. This reads detached values after closing the native tree.
func TestBlockIfDetachedStructure(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\nSub Work()\n' 日本語😀\nDim b As Boolean\nIf fAlSe Then\nb = True\nElse\nb = False\nEnd If\nIf b Then\nEnd If\nEnd Sub\n", "\n", eol)
		d := parse(t, text)
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 3 {
			t.Fatalf("BI01: %+v", m)
		}
		first, second := m.Items[1].Body[1], m.Items[1].Body[2]
		if first.Kind != syntax.BlockIf || first.Condition.Kind != syntax.BooleanExpression || first.Condition.Site.Text != "fAlSe" || len(first.Body) != 1 || len(first.Alternative) != 1 || first.Else.Text != "Else" || first.End.Text != "End If" {
			t.Fatalf("BI02: %+v", first)
		}
		if second.Kind != syntax.BlockIf || second.Condition.Kind != syntax.NameExpression || len(second.Body) != 0 || len(second.Alternative) != 0 || second.Else.Span.HasLocation() {
			t.Fatalf("BI01 empty/no Else: %+v", second)
		}
		for _, a := range []syntax.Atom{first.Condition.Site, first.Else, first.End, first.Body[0].Name, first.Body[0].Value, first.Alternative[0].Value, second.Condition.Site} {
			start, end := a.Span.Bounds()
			if a.Span.Source() != m.Source || text[start:end] != a.Text {
				t.Fatalf("BI06: %+v", a)
			}
		}
		start, end := first.Span.Bounds()
		if start != strings.Index(text, "If fAlSe") || end != strings.Index(text, "End If")+len("End If") {
			t.Fatalf("BI06 whole If span: %d %d", start, end)
		}
	}
}

func TestBlockIfUnsupportedPairing(t *testing.T) {
	for _, statements := range []string{
		"If True Then\nb = True\n", // Grammar permits unmatched fragments.
		"If True Then\nb = True\nElse\nb = False\nElse\nb = True\nEnd If\n",
		"If True Then\nb = True\nElse\nb = False\nElseIf False Then\nb = True\nEnd If\n",
		"If True Then\nb = True\nElseIf Then\nb = False\nEnd If\n",
		"If True Then\nb = True\nEnd If\nEnd If\n",
		"If True Then b = True\n",
		"If True Then: b = True\nEnd If\n",
		"If True _\nThen\nb = True\nEnd If\n",
	} {
		d := parse(t, "Option Explicit\nSub Work()\n"+statements+"End Sub\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		unknown := len(m.Recovery) > 0
		for _, item := range m.Items {
			unknown = unknown || syntax.UnverifiedScope(item)
			for _, child := range item.Body {
				unknown = unknown || syntax.UnverifiedScope(child)
			}
		}
		if !unknown {
			t.Fatalf("BI05 silently normalized %q: %+v", statements, m)
		}
	}
}

func TestBlockIfElseIfChainPreservesDetachedStructureAndSpans(t *testing.T) {
	text := "Option Explicit\nSub Work()\nIf first Then\na = 1\n" +
		"ElseIf second Then\na = 2\nElseIf third Then\na = 3\nElse\na = 4\nEnd If\nEnd Sub\n"
	d := parse(t, text)
	m, err := d.Syntax()
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 1 {
		t.Fatalf("unexpected module/recovery: %+v", m)
	}
	outer := m.Items[1].Body[0]
	if outer.Kind != syntax.BlockIf || outer.Condition.Site.Text != "first" || len(outer.Body) != 1 || len(outer.Alternative) != 1 || outer.Else.Text != "Else" || outer.End.Text != "End If" {
		t.Fatalf("outer If shape: %+v", outer)
	}
	firstElseIf := outer.Alternative[0]
	secondElseIf := firstElseIf.Alternative[0]
	if !firstElseIf.ElseIf || firstElseIf.Grammar != "elseif-block-if" || firstElseIf.Condition.Site.Text != "second" || len(firstElseIf.Body) != 1 || !secondElseIf.ElseIf || secondElseIf.Condition.Site.Text != "third" || len(secondElseIf.Body) != 1 || len(secondElseIf.Alternative) != 1 || secondElseIf.Alternative[0].Value.Text != "4" {
		t.Fatalf("ElseIf chain shape: first=%+v second=%+v", firstElseIf, secondElseIf)
	}
	for _, item := range []syntax.Item{outer, firstElseIf, secondElseIf} {
		start, end := item.Span.Bounds()
		if start < 0 || end > len(text) || start >= end || item.Span.Source() != m.Source {
			t.Fatalf("invalid detached statement span: %+v", item)
		}
		condition := item.Condition.Site
		conditionStart, conditionEnd := condition.Span.Bounds()
		if condition.Span.Source() != m.Source || text[conditionStart:conditionEnd] != condition.Text {
			t.Fatalf("condition span lost: %+v", condition)
		}
	}
	for _, atom := range []syntax.Atom{outer.Else, outer.End, outer.Body[0].Name, firstElseIf.Body[0].Name, secondElseIf.Body[0].Name, secondElseIf.Alternative[0].Name} {
		start, end := atom.Span.Bounds()
		if !atom.Span.HasLocation() || atom.Span.Source() != m.Source || text[start:end] != atom.Text {
			t.Fatalf("source atom lost: %+v", atom)
		}
	}

	noElse := parse(t, "Sub Work()\nIf first Then\na = 1\nElseIf second Then\na = 2\nEnd If\nEnd Sub\n")
	defer noElse.Close()
	noElseModule, err := noElse.Syntax()
	if err != nil {
		t.Fatal(err)
	}
	withoutElse := noElseModule.Items[0].Body[0]
	if withoutElse.Kind != syntax.BlockIf || withoutElse.Else.Span.HasLocation() || len(withoutElse.Alternative) != 1 || len(withoutElse.Alternative[0].Alternative) != 0 {
		t.Fatalf("ElseIf without Else shape: %+v", withoutElse)
	}
}

func TestBlockIfNormalizesBooleanNot(t *testing.T) {
	d := parse(t, "Option Explicit\nSub Work()\nIf Not True Then\nEnd If\nEnd Sub\n")
	m, err := d.Syntax()
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	condition := m.Items[1].Body[0].Condition
	if condition.Kind != syntax.UnaryExpression || condition.Operator.Text != "Not" || condition.Left == nil || condition.Left.Kind != syntax.BooleanExpression {
		t.Fatalf("Not condition shape = %+v", condition)
	}
}
