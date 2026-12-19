package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestDoWhileDetachedStructure(t *testing.T) {
	text := "Option Explicit\nPublic Function Count(ByVal limit As Long) As Long\nDim i As Long\nDo While i < limit\ni = i + 1\nLoop\nCount = i\nEnd Function\n"
	d := parse(t, text)
	m, err := d.Syntax()
	d.Close()
	if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 3 {
		t.Fatalf("DW01 syntax: err=%v module=%+v", err, m)
	}
	loop := m.Items[1].Body[1]
	if loop.Kind != syntax.DoWhile || loop.Condition == nil || loop.Condition.Kind != syntax.ComparisonExpression || len(loop.Body) != 1 || loop.Body[0].Kind != syntax.ArithmeticAssignment || syntax.UnverifiedScope(loop) {
		t.Fatalf("DW01 normalized Do While: %+v", loop)
	}
	start, end := loop.Span.Bounds()
	if start != strings.Index(text, "Do While") || end != strings.Index(text, "Loop")+len("Loop") || loop.Span.Source() != m.Source {
		t.Fatalf("Do While span %d:%d has wrong source ownership", start, end)
	}
	start, end = loop.Condition.Site.Span.Bounds()
	if text[start:end] != "i < limit" || loop.Condition.Site.Span.Source() != m.Source {
		t.Fatal("condition span was not detached from the source")
	}
}

func TestDoWhileUnsupportedFormsStayOpaque(t *testing.T) {
	for _, body := range []string{
		"Do\ni = i + 1\nLoop\n",
		"Do\ni = i + 1\nLoop While i < limit\n",
		"Do While i < limit\ni = i + 1\nLoop Until i >= limit\n",
		"Do While i < limit\ni = i + 1\nLoop While i < limit\n",
		"Do While i < limit: i = i + 1: Loop\n",
		"Do While i < limit\ni = i + 1\n",
	} {
		d := parse(t, "Option Explicit\nSub Work()\nDim i As Long\nDim limit As Long\n"+body+"End Sub\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatalf("unsupported Do parse: %q err=%v recovery=%v", body, err, m.Recovery)
		}
		if len(m.Recovery) != 0 {
			if m.TokenInventoryComplete {
				t.Fatalf("grammar recovery did not remain explicit: %q", body)
			}
			continue
		}
		if len(m.Items) != 2 {
			t.Fatalf("unsupported Do shape changed module outline: %q", body)
		}
		loop := m.Items[1].Body[2]
		if loop.Kind == syntax.DoWhile || !syntax.UnverifiedScope(loop) {
			t.Fatalf("unsupported Do shape acquired support: %q %+v", body, loop)
		}
	}
}

func TestDoWhileBooleanCondition(t *testing.T) {
	d := parse(t, "Option Explicit\nSub Work()\nDo While True\nLoop\nEnd Sub\n")
	m, err := d.Syntax()
	d.Close()
	if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 1 || m.Items[1].Body[0].Kind != syntax.DoWhile || m.Items[1].Body[0].Condition.Kind != syntax.BooleanExpression {
		t.Fatalf("Boolean Do While condition: err=%v items=%+v recovery=%v", err, m.Items, m.Recovery)
	}
}

func TestDoUntilDetachedStructureAndOriginalSpans(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := "Option Explicit" + nl + "Sub Work()" + nl + "Dim ready As Boolean" + nl + "Do Until ready" + nl + "ready = True" + nl + "Loop" + nl + "End Sub" + nl
		d := parse(t, text)
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 2 {
			t.Fatalf("Do Until parse: err=%v module=%+v", err, m)
		}
		loop := m.Items[1].Body[1]
		if loop.Kind != syntax.DoUntil || loop.Condition == nil || loop.Condition.Kind != syntax.NameExpression || len(loop.Body) != 1 || syntax.UnverifiedScope(loop) {
			t.Fatalf("Do Until normalization: %+v", loop)
		}
		start, end := loop.Span.Bounds()
		if text[start:end] != "Do Until ready"+nl+"ready = True"+nl+"Loop" || loop.Span.Source() != m.Source {
			t.Fatalf("Do Until loop span lost: %q", text[start:end])
		}
		start, end = loop.Condition.Site.Span.Bounds()
		if text[start:end] != "ready" || loop.Condition.Site.Span.Source() != m.Source {
			t.Fatalf("Do Until condition span lost: %q", text[start:end])
		}
	}
}
