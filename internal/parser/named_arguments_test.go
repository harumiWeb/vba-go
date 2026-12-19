package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestNamedArgumentsDetachedOrderAndPositions(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, statement := range []string{"Call Provider.Work(second:=29, FIRST:=17)", "value = Provider.Work(second:=29, FIRST:=17)", "Call Provider.Work(first:=1, 2)"} {
			d := parse(t, strings.ReplaceAll("Option Explicit\n' 日本語 😀\nSub Entry()\n"+statement+"\nEnd Sub\n", "\n", nl))
			m, err := d.Syntax()
			if err != nil {
				t.Fatal(err)
			}
			d.Close()
			if len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 1 {
				t.Fatalf("CST cannot establish call layout: %+v", m)
			}
			call := m.Items[1].Body[0]
			if call.Expression != nil {
				call = *call.Expression
			}
			if !call.ArgumentsKnown || len(call.Arguments) != 2 {
				t.Fatalf("known source order lost: %+v", call)
			}
			last := 0
			for _, a := range call.Arguments {
				for _, atom := range []syntax.Atom{a.Label, a.Value} {
					if atom.Text == "" {
						continue
					}
					start, end := atom.Span.Bounds()
					if start < last || atom.Span.Source() != m.Source || m.Source.Text()[start:end] != atom.Text {
						t.Fatalf("label/value position/lifetime lost: %+v", atom)
					}
					last = end
				}
			}
			if strings.Contains(statement, "second") && (call.Arguments[0].Label.Text != "second" || call.Arguments[0].Value.Text != "29" || call.Arguments[1].Label.Text != "FIRST" || call.Arguments[1].Value.Text != "17") {
				t.Fatalf("source order changed: %+v", call)
			}
		}
	}
}
