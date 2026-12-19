package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestDetachedConditionalSyntax(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語 😀\n #If False Then\nSub Hidden()\nEnd Sub\n #Else\nFunction Visible() As Long\n #If True Then\nVisible = 1\n #End If\nEnd Function\n #End If\n", "\n", newline)
		// Nested conditionals are not in scope, even when separately recognized.
		d := parse(t, text)
		m, err := d.Syntax()
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
		if len(m.Items) != 2 || m.Items[1].Kind != syntax.Unknown {
			t.Fatalf("CC06 nested: %+v", m)
		}
		text = strings.ReplaceAll(text, " #If True Then"+newline, "")
		text = strings.Replace(text, " #End If"+newline, "", 1)
		d = parse(t, text)
		m, err = d.Syntax()
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
		if len(m.Items) != 2 || m.Items[1].Kind != syntax.Function || m.Items[1].Name.Text != "Visible" || len(m.Items[1].Body) != 1 || len(m.Recovery) != 0 {
			t.Fatalf("CC02/05: %+v", m)
		}
		for _, a := range []syntax.Atom{m.Items[1].Name, m.Items[1].Body[0].Name, m.Items[1].Body[0].Value} {
			start, end := a.Span.Bounds()
			if !a.Span.HasLocation() || a.Span.Source() != m.Source || text[start:end] != a.Text {
				t.Fatalf("lost atom: %+v", a)
			}
		}
	}
}

func TestConditionalRecoveryRemainsVisible(t *testing.T) {
	text := "Option Explicit\n#If True Then\nSub Work()\nEnd Sub\n#Else\nSub Broken()\nx =\nEnd Sub\n#End If\n"
	d := parse(t, text)
	before, err := d.Diagnostics()
	if err != nil || len(before) == 0 {
		t.Fatalf("expected recovery: %+v %v", before, err)
	}
	m, err := d.Syntax()
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if len(m.Recovery) != len(before) || len(m.Items) != 2 || m.Items[1].Kind != syntax.Unknown {
		t.Fatalf("CC07 recovery hidden: %+v", m)
	}
	for i, got := range m.Recovery {
		if got != before[i] || got.Span.Source() != m.Source {
			t.Fatalf("recovery changed: %+v", got)
		}
	}
}
