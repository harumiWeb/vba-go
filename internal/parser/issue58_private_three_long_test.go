package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const threeLongFunctionSignature = "F(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long"

func TestIssue58And67RequiredByValLongTriplesNormalize(t *testing.T) {
	for _, tc := range []struct {
		visibility  string
		wantPrivate bool
	}{
		{"Private", true},
		{"Public", false},
	} {
		t.Run(tc.visibility, func(t *testing.T) {
			const prefix = "Option Explicit\n"
			declaration := tc.visibility + " Function " + threeLongFunctionSignature
			procedure := declaration + "\nF = 1\nEnd Function"
			text := prefix + procedure + "\n"
			d := parse(t, text)
			m, err := d.Syntax()
			d.Close()
			if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || m.Source.Text() != text {
				t.Fatalf("Syntax() module=%+v, err=%v", m, err)
			}
			item := m.Items[1]
			if item.Kind != syntax.Function || item.Private != tc.wantPrivate || item.Name.Text != "F" || item.Type.Text != "Long" || len(item.Parameters) != 3 {
				t.Fatalf("normalized %s Function = %+v", tc.visibility, item)
			}

			assertOwnedSpan := func(span source.Span, wantStart int, wantText string) {
				t.Helper()
				start, end := span.Bounds()
				if !span.HasLocation() || span.Source() != m.Source || start != wantStart || end != wantStart+len(wantText) || m.Source.Text()[start:end] != wantText {
					t.Fatalf("detached span [%d,%d), want [%d,%d) for %q in the original source", start, end, wantStart, wantStart+len(wantText), wantText)
				}
			}
			assertOwnedSpan(item.Span, len(prefix), procedure)
			assertOwnedSpan(item.Name.Span, strings.Index(text, "F("), "F")
			assertOwnedSpan(item.Type.Span, len(prefix)+len(declaration)-len("Long"), "Long")
			for i, name := range []string{"a", "b", "c"} {
				parameter := item.Parameters[i]
				if parameter.Name.Text != name || parameter.PassingMode != syntax.ByVal || parameter.Passing.Text != "ByVal" || parameter.Type.Text != "Long" ||
					parameter.Optional.Text != "" || parameter.Value.Text != "" || parameter.ParamArray.Text != "" || parameter.ArrayBounds.Text != "" {
					t.Fatalf("parameter %d = %+v, want required scalar ByVal %s As Long", i, parameter, name)
				}
				written := "ByVal " + name + " As Long"
				start := strings.Index(text, written)
				assertOwnedSpan(parameter.Span, start, written)
				assertOwnedSpan(parameter.Passing.Span, start, "ByVal")
				assertOwnedSpan(parameter.Name.Span, start+len("ByVal "), name)
				assertOwnedSpan(parameter.Type.Span, start+len(written)-len("Long"), "Long")
			}
		})
	}
}

func TestIssue58And67UnsupportedLongTriplesRemainUnknown(t *testing.T) {
	assertUnknown := func(t *testing.T, declaration string) {
		t.Helper()
		d := parse(t, "Option Explicit\n"+declaration+"\nF = 1\nEnd Function\n")
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Items) != 2 {
			t.Fatalf("Syntax() module=%+v, err=%v", m, err)
		}
		if item := m.Items[1]; item.Kind != syntax.Unknown {
			t.Fatalf("out-of-scope declaration %q became normalized: %+v", declaration, item)
		}
	}

	t.Run("default-public", func(t *testing.T) {
		assertUnknown(t, "Function "+threeLongFunctionSignature)
	})
	for _, tc := range []struct{ name, signature string }{
		{"byref", "F(ByVal a As Long, ByRef b As Long, ByVal c As Long) As Long"},
		{"optional", "F(ByVal a As Long, Optional ByVal b As Long = 0, ByVal c As Long) As Long"},
		{"optional-last", "F(ByVal a As Long, ByVal b As Long, Optional ByVal c As Long = 0) As Long"},
		{"paramarray", "F(ByVal a As Long, ByVal b As Long, ParamArray rest() As Variant) As Long"},
		{"array", "F(ByVal a As Long, ByVal b() As Long, ByVal c As Long) As Long"},
		{"wrong-type", "F(ByVal a As Long, ByVal b As String, ByVal c As Long) As Long"},
		{"wrong-result", "F(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Boolean"},
		{"four-parameters", "F(ByVal a As Long, ByVal b As Long, ByVal c As Long, ByVal d As Long) As Long"},
	} {
		for _, visibility := range []string{"Private", "Public"} {
			t.Run(tc.name+"/"+visibility, func(t *testing.T) {
				assertUnknown(t, visibility+" Function "+tc.signature)
			})
		}
	}
}
