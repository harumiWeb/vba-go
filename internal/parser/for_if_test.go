package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestForIfCSTAndDetachedStructure(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := "\ufeff" + strings.ReplaceAll("' 日本語😀\nSub Work()\nDim i As Long\nFor i = 2 To 1\nIf i > 1 Then\nExit For\ni = 1\nElse\nExit Sub\ni = 2\nEnd If\ni = 3\nNext i\ni = 4\nEnd Sub\n", "\n", nl)
		d := parse(t, text)
		err := d.Read(func(root *sitter.Node, _ string) {
			t.Log(root.ToSexp())
			if root.HasError() {
				t.Fatal(root.ToSexp())
			}
			loop := named(named(root)[0].ChildByFieldName("body"))[1]
			if loop.Kind() != "for_statement" {
				t.Fatal(loop.Kind())
			}
			block := loop.ChildByFieldName("body")
			var kinds []string
			for _, n := range named(block) {
				kinds = append(kinds, n.Kind())
			}
			if strings.Join(kinds, ",") != "if_statement,exit_statement,assignment_statement,else_fragment,exit_statement,assignment_statement,end_if_fragment,assignment_statement" {
				t.Fatal(kinds)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Recovery) != 0 {
			t.Fatalf("%v %+v", err, m.Recovery)
		}
		loop := m.Items[0].Body[1]
		if loop.Kind != syntax.ForNext || len(loop.Body) != 2 {
			t.Fatalf("%+v", loop)
		}
		branch := loop.Body[0]
		if branch.Kind != syntax.BlockIf || branch.Condition.Kind != syntax.ComparisonExpression || len(branch.Body) != 2 || len(branch.Alternative) != 2 || branch.Body[0].Kind != syntax.ExitFor || branch.Alternative[0].Kind != syntax.ExitSub {
			t.Fatalf("%+v", branch)
		}
		for _, a := range []syntax.Atom{loop.Name, loop.For.NextSite, branch.Condition.Site, branch.Else, branch.End, branch.Body[1].Name, branch.Alternative[1].Name} {
			x, y := a.Span.Bounds()
			if a.Span.Source() != m.Source || text[x:y] != a.Text {
				t.Fatal("detached source identity lost")
			}
		}
	}
}

func TestForIfUnsupportedContrasts(t *testing.T) {
	for _, statements := range []string{
		"If True Then\nFor i = 1 To 2\nExit For\nNext i\nEnd If\n",
		"For i = 1 To 2\nIf True Then\nIf False Then\nExit For\nEnd If\nEnd If\nNext i\n",
		"For i = 1 To 2\nIf True Then\nFor j = 1 To 2\nExit For\nNext j\nEnd If\nNext i\n",
		"For i = 1 To 2\nIf True Then\nExit For\nElse\nExit Sub\nElseIf False Then\nExit Function\nEnd If\nNext i\n",
		"For i = 1 To 2\nIf True Then\nExit For\nNext i\n",
		"For i = 1 To 2\nIf True Then\nExit For\nEnd If\n",
	} {
		d := parse(t, "Sub Work()\n"+statements+"End Sub\n")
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
			t.Fatalf("FI06 unsupported nesting accepted: %q", statements)
		}
	}
}

func TestForIfDirectElseIfChainIsNormalizedAndDoPlacementStaysUnsupported(t *testing.T) {
	const supported = "Sub Work()\nDim i As Long\nFor i = 1 To 2\nIf i = 1 Then\ni = i + 1\nElseIf i = 2 Then\nExit For\nElse\ni = 0\nEnd If\nNext i\nEnd Sub\n"
	d := parse(t, supported)
	m, err := d.Syntax()
	d.Close()
	if err != nil || len(m.Recovery) != 0 || syntax.UnverifiedScope(m.Items[0]) {
		t.Fatalf("direct For/ElseIf normalized as unsupported: err=%v recovery=%+v items=%+v", err, m.Recovery, m.Items)
	}
	loop := m.Items[0].Body[1]
	if loop.Kind != syntax.ForNext || len(loop.Body) != 1 || loop.Body[0].Kind != syntax.BlockIf || len(loop.Body[0].Alternative) != 1 || !loop.Body[0].Alternative[0].ElseIf || len(loop.Body[0].Alternative[0].Alternative) != 1 {
		t.Fatalf("normalized ElseIf ownership changed: %+v", loop)
	}

	const unsupported = "Sub Work()\nDim i As Long\nDo While i < 2\nIf i = 1 Then\ni = 2\nElseIf i = 2 Then\ni = 3\nEnd If\nLoop\nEnd Sub\n"
	d = parse(t, unsupported)
	m, err = d.Syntax()
	d.Close()
	if err != nil || len(m.Recovery) != 0 || len(m.Items) != 1 || len(m.Items[0].Body) != 2 || !syntax.UnverifiedScope(m.Items[0].Body[1]) {
		t.Fatalf("direct Do/ElseIf escaped unsupported gate: err=%v recovery=%+v items=%+v", err, m.Recovery, m.Items)
	}
}
