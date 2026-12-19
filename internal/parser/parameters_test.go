package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestByRefLongDetachedModes(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, mode := range []string{"", "ByRef ", "bYrEf ", "ByVal "} {
			text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nFunction Calculate("+mode+"a As Long) As Long\nCalculate = a * 10\nEnd Function\n", "\n", nl)
			d := parse(t, text)
			m, err := d.Syntax()
			d.Close()
			if err != nil || len(m.Items) != 2 || m.Items[1].Kind != syntax.Function || len(m.Items[1].Parameters) != 1 {
				t.Fatalf("BR01 detached signature: %+v %v", m, err)
			}
			p := m.Items[1].Parameters[0]
			want := syntax.ByRef
			if mode == "ByVal " {
				want = syntax.ByVal
			}
			if p.PassingMode != want || p.Passing.Text != strings.TrimSpace(mode) || p.Passing.Span.HasLocation() != (mode != "") {
				t.Fatalf("BR01 lost effective/explicit distinction: %+v", p)
			}
			for _, a := range []syntax.Atom{p.Name, p.Type, p.Passing} {
				if a.Text == "" {
					continue
				}
				start, end := a.Span.Bounds()
				if a.Span.Source() != m.Source || text[start:end] != a.Text {
					t.Fatalf("BR08 detached atom: %+v", a)
				}
			}
		}
	}
}

func TestByValLongDetachedSyntax(t *testing.T) {
	d := parse(t, "Option Explicit\nPrivate Sub Entry(ByVal incoming As Long, ByVal other As Long)\nCall Provider.Work(incoming, 7)\nEnd Sub\n")
	m, err := d.Syntax()
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if len(m.Items) != 2 || m.Items[1].Kind != syntax.Sub || len(m.Items[1].Parameters) != 2 || len(m.Items[1].Body) != 1 {
		t.Fatalf("missing owned signature/body: %+v", m)
	}
	proc := m.Items[1]
	call := proc.Body[0]
	if !proc.Private || call.Kind != syntax.QualifiedCall || !call.ArgumentsKnown || len(call.Arguments) != 2 {
		t.Fatalf("missing owned arguments: %+v", proc)
	}
	for _, atom := range []syntax.Atom{proc.Parameters[0].Name, proc.Parameters[0].Type, proc.Parameters[1].Name, call.Arguments[0].Value, call.Arguments[1].Value} {
		start, end := atom.Span.Bounds()
		if atom.Span.Source() != m.Source || m.Source.Text()[start:end] != atom.Text {
			t.Fatalf("node lifetime leaked: %+v", atom)
		}
	}
	if proc.Parameters[0].Name.Text != "incoming" || proc.Parameters[1].Name.Text != "other" || call.Arguments[0].Value.Text != "incoming" || call.Arguments[1].Value.Text != "7" {
		t.Fatalf("source order lost: %+v", proc)
	}
}
