package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestModuleLongDetachedDeclarations(t *testing.T) {
	for _, modifier := range []string{"Private", "Dim", "pRiVaTe", "dIm"} {
		for _, nl := range []string{"\n", "\r\n"} {
			text := strings.ReplaceAll("' 日本語😀\nOption Explicit\n"+modifier+" total As Long\nSub Work()\nDim total As Long\nEnd Sub\n", "\n", nl)
			d := parse(t, text)
			m, err := d.Syntax()
			d.Close()
			if err != nil || len(m.Recovery) != 0 || len(m.Items) != 3 || m.Items[1].Kind != syntax.ModuleVariable || !m.Items[1].Private || m.Items[2].Body[0].Kind != syntax.Local {
				t.Fatalf("ML01/12: %+v %v", m, err)
			}
			for _, a := range []syntax.Atom{m.Items[1].Name, m.Items[1].Type} {
				start, end := a.Span.Bounds()
				if a.Span.Source() != m.Source || text[start:end] != a.Text {
					t.Fatalf("detached declaration lost bytes: %+v", a)
				}
			}
		}
	}
}

func TestModuleLongUnsupportedShapes(t *testing.T) {
	for _, declaration := range []string{
		"Private a As Long, b As Long", "Dim a As Long, b As Long", "Public a As Long, b As Long",
		"Static a As Long", "Private a() As Long", "Dim a(1 To 2) As Long",
		"Private a&", "Private a As String", "Private a", "Private a As", "Dim a As New Long",
		"Private a As Long = 1", "Private Shared a As Long",
	} {
		d := parse(t, "Option Explicit\n"+declaration+"\nSub Work()\nEnd Sub\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range m.Items {
			if item.Kind == syntax.ModuleVariable {
				t.Fatalf("ML06 unsupported declaration normalized: %q %+v", declaration, m)
			}
		}
	}
	// Private at procedure level must not be normalized as a Dim local.
	d := parse(t, "Option Explicit\nSub Work()\nPrivate a As Long\nEnd Sub\n")
	m, err := d.Syntax()
	d.Close()
	if err != nil || m.Items[1].Body[0].Kind != syntax.Unknown {
		t.Fatalf("ML06 Private local: %+v %v", m, err)
	}
}
