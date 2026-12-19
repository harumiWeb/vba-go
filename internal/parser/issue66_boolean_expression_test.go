package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestIssue66BooleanCallsWithoutBinaryOperators(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語\nPublic Function Probe() As Boolean\nDim n As Long\n"+
			"If (IsPositive(n)) Then\nEnd If\nIf (Not IsPositive(n)) Then\nEnd If\nProbe = Not IsZero(n)\nEnd Function\n", "\n", eol)
		doc := parse(t, text)
		m, err := doc.Syntax()
		doc.Close()
		if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 4 {
			t.Fatalf("normalize: %v, %+v", err, m)
		}
		body := m.Items[1].Body
		if body[1].Kind != syntax.BlockIf || body[2].Kind != syntax.BlockIf || body[3].Kind != syntax.ArithmeticAssignment {
			t.Fatalf("unexpected statement shapes: %+v", body)
		}
		checkSite := func(a syntax.Atom, want string, offset int) {
			t.Helper()
			start, end := a.Span.Bounds()
			if offset < 0 || a.Span.Source() != m.Source || a.Text != want || start != offset || end != offset+len(want) {
				t.Fatalf("site %q [%d,%d), want %q at %d", a.Text, start, end, want, offset)
			}
		}
		for _, tc := range []struct {
			expr    *syntax.Expression
			want    string
			grouped bool
			negated bool
		}{
			{body[1].Condition, "(IsPositive(n))", true, false},
			{body[2].Condition, "(Not IsPositive(n))", true, true},
			{body[3].Arithmetic, "Not IsZero(n)", false, true},
		} {
			e, want, offset := tc.expr, tc.want, strings.Index(text, tc.want)
			if tc.grouped {
				if e == nil || e.Kind != syntax.GroupExpression {
					t.Fatalf("missing group in %q", want)
				}
				checkSite(e.Site, want, offset)
				e, want, offset = e.Left, want[1:len(want)-1], offset+1
			}
			if tc.negated {
				if e == nil || e.Kind != syntax.UnaryExpression {
					t.Fatalf("missing unary expression in %q", want)
				}
				checkSite(e.Site, want, offset)
				checkSite(e.Operator, "Not", offset)
				e, want, offset = e.Left, want[len("Not "):], offset+len("Not ")
			}
			if e == nil || e.Kind != syntax.FunctionCallExpression || e.Call == nil || e.Call.Kind != syntax.SimpleValueCall ||
				e.Call.Span != e.Site.Span || !e.Call.ArgumentsKnown || len(e.Call.Arguments) != 1 || e.Call.Arguments[0].Group != nil {
				t.Fatalf("missing simple call or changed argument grouping in %q: %+v", tc.want, e)
			}
			checkSite(e.Site, want, offset)
			checkSite(e.Call.Arguments[0].Value, "n", offset+len(want)-2)
		}
	}
}
