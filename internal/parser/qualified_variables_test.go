package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestQualifiedModuleLongDetachedSyntax(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("' 日本語😀\nOption Explicit\npUbLiC total As Long\nSub Work()\nProvider.total = Other.value + 1\nEnd Sub\n", "\n", nl)
		d := parse(t, text)
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Recovery) != 0 || len(m.Items) != 3 {
			t.Fatalf("QV01/02 syntax: %+v %v", m, err)
		}
		decl, a := m.Items[1], m.Items[2].Body[0]
		if decl.Kind != syntax.ModuleVariable || decl.Private || a.Kind != syntax.ArithmeticAssignment || a.Name.Text != "Provider.total" || a.Qualifier.Text != "Provider" || a.Member.Text != "total" || a.Arithmetic.Left.Kind != syntax.QualifiedNameExpression || a.Arithmetic.Left.Qualifier.Text != "Other" || a.Arithmetic.Left.Member.Text != "value" {
			t.Fatalf("QV01 syntax classification: %+v %+v", decl, a)
		}
		for _, atom := range []syntax.Atom{decl.Name, decl.Type, a.Name, a.Qualifier, a.Member, a.Arithmetic.Left.Site, a.Arithmetic.Left.Qualifier, a.Arithmetic.Left.Member} {
			start, end := atom.Span.Bounds()
			if atom.Span.Source() != m.Source || text[start:end] != atom.Text {
				t.Fatalf("QV02 detached bytes: %+v", atom)
			}
		}
	}
}

func TestQualifiedModuleLongUnsupportedSyntax(t *testing.T) {
	for _, statement := range []string{
		"Provider.total.other = 1", "Provider!total = 1", "Provider.total& = 1",
		"Provider .total = 1", "Provider. total = 1", "Provider.total(1) = 1",
		"x = Provider.total.other", "x = Provider!total", "x = Provider.total&",
		"x = Provider. _\n total", "x = Provider .total", "x = Provider. total",
	} {
		d := parse(t, "Option Explicit\nSub Work()\n"+statement+"\nEnd Sub\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, proc := range m.Items {
			for _, item := range proc.Body {
				if item.Kind != syntax.Unknown {
					t.Fatalf("QV08 unsupported shape %q normalized as %+v", statement, item)
				}
			}
		}
	}
	for _, text := range []string{"Public total As Long, other As Long", "Public Shared total As Long", "Public total() As Long", "Public total As Long = 1"} {
		d := parse(t, "Option Explicit\n"+text+"\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range m.Items {
			if item.Kind == syntax.ModuleVariable {
				t.Fatalf("QV08 unsupported declaration %q", text)
			}
		}
	}
	// Module visibility is never a procedure-local variable modifier.
	d := parse(t, "Option Explicit\nSub Work()\nPublic total As Long\nEnd Sub\n")
	m, err := d.Syntax()
	d.Close()
	if err != nil || m.Items[1].Body[0].Kind != syntax.Unknown {
		t.Fatalf("Public local: %+v %v", m, err)
	}
}
