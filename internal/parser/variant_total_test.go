package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestVariantTotalParameterContinuations(t *testing.T) {
	const declaration = "Public Function Total( _\n    ByVal rows As Variant, _\n    ByVal rate As Double _\n) As Double"
	for _, tc := range []struct {
		name, signature string
		ok              bool
	}{
		{"lf", declaration, true},
		{"crlf", strings.ReplaceAll(declaration, "\n", "\r\n"), true},
		{"one-line", strings.ReplaceAll(declaration, " _\n", " "), true},
		{"last-boundary", strings.Replace(declaration, "( _\n", "(", 1), true},
		{"before-comma", strings.Replace(declaration, "Variant,", "Variant _\n    ,", 1), false},
		{"before-result-type", strings.Replace(declaration, ") As", ") _\n    As", 1), false},
		{"gap-before-paren", strings.Replace(declaration, "Total(", "Total _\n    (", 1), false},
		{"bare-newline", strings.Replace(declaration, ", _", ",", 1), false},
		{"double-line", strings.Replace(declaration, ", _\n", ", _\n\n", 1), false},
		{"other-profile", strings.Replace(declaration, "rows As Variant", "rows As Double", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "Option Explicit\n" + tc.signature + "\n    Total = rate\nEnd Function\n"
			d, err := ParseStandardModule(text)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			m, err := d.Syntax()
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, item := range m.Items {
				if item.Kind != syntax.Function {
					continue
				}
				found = true
				if !tc.ok {
					break
				}
				if len(item.Parameters) != 2 || len(item.Body) != 1 {
					t.Fatalf("normalized function: %+v", item)
				}
				for i, name := range []string{"rows", "rate"} {
					formal := item.Parameters[i]
					start, end := formal.Name.Span.Bounds()
					if formal.Name.Span.Source() != m.Source || text[start:end] != name || formal.Name.Text != name {
						t.Fatalf("parameter %d lost the original snapshot or token span", i)
					}
				}
				start, _ := item.Body[0].Span.Bounds()
				if text[start:start+5] != "Total" || start < len(tc.signature) {
					t.Fatalf("body starts at %d", start)
				}
			}
			if found != tc.ok {
				t.Fatalf("normalized function = %t, want %t", found, tc.ok)
			}
		})
	}
}
