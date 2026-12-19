package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// IL01..05 are specified expectations recorded before implementation in
// docs/design/m1-implicit-let-expression.md, not Microsoft observations.
func TestImplicitLetExpression(t *testing.T) {
	wrap := func(body string) string { return "Option Explicit\nSub Work()\n" + body + "End Sub\n" }
	for _, tc := range []struct {
		name, text string
		want       int
	}{
		{"IL01-undeclared", wrap("x =\n"), 1},
		{"IL01-later-declaration", wrap("x =\nDim x As Long\n"), 1},
		{"IL01-string-target", wrap("Dim x As String\nx =\n"), 1},
		{"IL01-no-explicit", "Sub Work()\nx =\nEnd Sub\n", 1},
		{"IL01-spacing-case", wrap(" \tSomeName\t= \t\n"), 1},
		{"IL01-following", wrap("x =\nx = 1\n"), 1},
		{"IL01-two", wrap("x =\ny =\n"), 2},
		{"IL01-mixed", wrap("Let x =\ny =\n"), 2},
		{"IL02-value", wrap("x = 1\n"), 0},
		{"IL02-name", wrap("x = y\n"), 0},
		{"IL02-unary", wrap("x = -1\n"), 0},
		{"IL02-group", wrap("x = (1)\n"), 0},
		{"IL02-string", wrap("x = \"open\n"), 0},
		{"IL02-date", wrap("x = #1/1/2000#\n"), 0},
		{"IL02-comparison", wrap("x = y = 1\n"), 0},
		{"IL02-call-comparison", wrap("Foo x =\n"), 0},
		{"IL02-condition", wrap("If x = Then\nEnd If\n"), 0},
		{"IL02-named-argument", wrap("Foo x:=\n"), 0},
		{"IL02-call-parentheses", wrap("Call Foo(x = )\n"), 0},
		{"IL02-initializer", wrap("Dim x As Long =\n"), 0},
		{"IL02-const", wrap("Const x =\n"), 0},
		{"IL02-error-only", wrap("=\n"), 0},
		{"IL02-partial-unary", wrap("x = -\n"), 0},
		{"IL02-two-equals", wrap("x ==\n"), 0},
		{"IL02-recovered-next", wrap("x =\n=\n"), 0},
		{"IL03-member", wrap("obj.x =\n"), 0},
		{"IL03-index", wrap("x(0) =\n"), 0},
		{"IL03-colon-after", wrap("x = : y = 1\n"), 0},
		{"IL03-colon-before", wrap("y = 1: x =\n"), 0},
		{"IL03-label", wrap("label: x =\n"), 0},
		{"IL03-comment", wrap("x = ' comment\n"), 0},
		{"IL03-quoted", wrap("' x =\n"), 0},
		{"IL03-rem", wrap("Rem x =\n"), 0},
		{"IL03-continuation", wrap("x = _\n1\n"), 0},
		{"IL03-continued-prefix", wrap("y = 1 + _\nx =\n"), 0},
		{"IL03-continued-comment", wrap("Dim x As Long\n' comment _\nx =\n"), 0},
		{"IL03-continued-rem", wrap("Dim x As Long\nRem comment _\nx =\n"), 0},
		{"IL03-bare-cr", wrap("x =\r"), 0},
		{"IL03-unicode-line", wrap("x =\u2028"), 0},
		{"IL03-paragraph", wrap("x =\u2029"), 0},
		{"IL03-eom", wrap("x =\x19\n"), 0},
		{"IL03-special-before", wrap("\u2028x =\n"), 0},
		{"IL03-eof", "Option Explicit\nSub Work()\nx =", 0},
		{"IL03-missing-end", "Option Explicit\nSub Work()\nx =\n", 0},
		{"IL03-merged-end", "Option Explicit\nSub Work()\nx = End Sub\n", 0},
		{"IL03-nested", wrap("If True Then\nx =\nEnd If\n"), 0},
		{"IL03-function", "Option Explicit\nFunction Work() As Long\nWork =\nEnd Function\n", 0},
		{"IL03-selected", wrap("#If True Then\nx =\n#End If\n"), 0},
		{"IL03-excluded", wrap("#If False Then\nx =\n#End If\n"), 0},
		{"IL03-unknown-branch", wrap("#If Flag Then\nx =\n#End If\n"), 0},
		{"IL03-unknown-module", "Const z = 1\n" + wrap("x =\n"), 0},
		{"IL04-independent", wrap("x =\n") + "Sub Other()\nDim y As Long\nDim Y As Long\nDim z As UnknownType\nEnd Sub\n", 1},
	} {
		for _, nl := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\ufeff"} {
				t.Run(tc.name+nl+bom, func(t *testing.T) {
					text := bom + strings.ReplaceAll("' 日本語😀\n"+tc.text, "\n", nl)
					r, err := Check(Input{ProjectName: "Demo", ModuleName: "Main", Text: text, AttributesKnownEmpty: true})
					if err != nil {
						t.Fatal(err)
					}
					p, err := NewProject("Demo", []ModuleInput{{Name: "Main", Text: text, AttributesKnownEmpty: true}, {Name: "Aux", Text: text, AttributesKnownEmpty: true}})
					if err != nil {
						t.Fatal(err)
					}
					pr, err := CheckProject(p)
					if err != nil {
						t.Fatal(err)
					}
					for _, got := range []Result{r, pr.Modules[0].Result, pr.Modules[1].Result} {
						count := 0
						for _, v := range got.Violations {
							if v.Code != "compile.syntax.missing-let-expression" {
								if tc.name != "IL04-independent" || v.Code != "compile.duplicate-local" {
									t.Fatalf("unexpected violation: %+v", v)
								}
								continue
							}
							count++
							a, b := v.Span.Bounds()
							if a != b || a == 0 || text[a-1] != '=' || v.Span.Source().Text() != text || v.Previous.HasLocation() {
								t.Fatalf("original missing site lost: %+v", v)
							}
							if !slices.ContainsFunc(got.Gaps, func(g diagnostic.Diagnostic) bool {
								return g.Code == "parser.recovery.missing" && g.Span == v.Span && g.Reason == diagnostic.Unverified
							}) {
								t.Fatal("same-site recovery lost")
							}
						}
						if count != tc.want {
							t.Fatalf("syntax count=%d want=%d: %+v", count, tc.want, got)
						}
						if tc.name == "IL04-independent" && (!slices.ContainsFunc(got.Violations, func(v Violation) bool { return v.Code == "compile.duplicate-local" }) || !slices.ContainsFunc(got.Gaps, func(g diagnostic.Diagnostic) bool { return g.Code == "compile.unsupported-type" })) {
							t.Fatal("independent semantic fact/gap lost")
						}
					}
					if len(pr.Gaps) < 2 {
						t.Fatal("project gaps lost")
					}
					if tc.want > 0 && pr.Modules[0].Result.Violations[0].Span.Source() == pr.Modules[1].Result.Violations[0].Span.Source() {
						t.Fatal("identical bytes in separate modules lost source identity")
					}
				})
			}
		}
	}
}
