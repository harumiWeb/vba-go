package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestOptionalLongDetachedSignature(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nFunction Calculate(ByVal first As Long, oPtIoNaL bYvAl second As Long = 7) As Long\nCalculate = second\nEnd Function\n", "\n", nl)
		d := parse(t, text)
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Items) != 2 || m.Items[1].Kind != syntax.Function || len(m.Items[1].Parameters) != 2 {
			t.Fatalf("OL07 detached Optional: %+v %v", m, err)
		}
		parameters := m.Items[1].Parameters
		if parameters[0].Optional.Span.HasLocation() || parameters[0].Value.Span.HasLocation() || parameters[1].Optional.Text != "oPtIoNaL" || parameters[1].Value.Text != "7" || parameters[1].PassingMode != syntax.ByVal {
			t.Fatalf("OL07 required/default distinction: %+v", parameters)
		}
		for _, a := range []syntax.Atom{parameters[1].Optional, parameters[1].Passing, parameters[1].Name, parameters[1].Type, parameters[1].Value} {
			start, end := a.Span.Bounds()
			if a.Span.Source() != m.Source || text[start:end] != a.Text {
				t.Fatalf("OL07 owned default token: %+v", a)
			}
		}
	}
}
