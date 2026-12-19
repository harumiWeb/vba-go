package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// Expectations LE01..06 were recorded before implementation in
// docs/design/m1-missing-let-expression.md; these are not oracle observations.
func TestMissingLetExpression(t *testing.T) {
	wrap := func(body string) string { return "Option Explicit\nSub Work()\nDim x As Long\n" + body + "End Sub\n" }
	for _, tc := range []struct {
		name, text string
		want       int
	}{
		{"LE01-flat", wrap("Let x =\n"), 1},
		{"LE01-spaces", wrap("  lEt\tx\t=  \t\n"), 1},
		{"LE01-next-statement", wrap("Let x =\nx = 1\n"), 1},
		{"LE01-twice", wrap("Let x =\nLet x =\n"), 2},
		{"LE02-literal", wrap("Let x = 1\n"), 0},
		{"LE02-name", wrap("Let x = x\n"), 0},
		{"LE02-unary", wrap("Let x = -1\n"), 0},
		{"LE02-group", wrap("Let x = (1)\n"), 0},
		{"LE02-string", wrap("Let x = \"open\n"), 0},
		{"LE02-date", wrap("Let x = #1/1/2000#\n"), 0},
		{"LE02-call", wrap("Let x = Other()\n"), 0},
		{"LE02-partial-unary", wrap("Let x = -\n"), 0},
		{"IL01-implicit", wrap("x =\n"), 1},
		{"LE03-member", wrap("Let obj.x =\n"), 0},
		{"LE03-colon-after", wrap("Let x = : x = 1\n"), 0},
		{"LE03-colon-before", wrap("x = 1: Let x =\n"), 0},
		{"LE03-comment", wrap("Let x = ' comment\n"), 0},
		{"LE03-rem", wrap("Rem Let x =\n"), 0},
		{"LE03-quoted", wrap("' Let x =\n"), 0},
		{"LE03-continuation", wrap("Let x = _\n1\n"), 0},
		{"LE03-continued-prefix", wrap("x = 1 + _\nLet x =\n"), 0},
		{"LE03-continued-comment", wrap("' comment _\nLet x =\n"), 0},
		{"LE03-continued-rem", wrap("Rem comment _\nLet x =\n"), 0},
		{"LE03-string-content", wrap("Let x = \"Let x =\"\n"), 0},
		{"LE03-eof", "Option Explicit\nSub Work()\nLet x =", 0},
		{"LE03-missing-end", "Option Explicit\nSub Work()\nLet x =\n", 0},
		{"LE03-merged-end", "Option Explicit\nSub Work()\nLet x = End Sub\n", 0},
		{"LE03-header-colon", "Option Explicit\nSub Work(): Let x =\nEnd Sub\n", 0},
		{"LE03-split-let", wrap("Let\nx =\n"), 0},
		{"LE03-split-header", "Option Explicit\nSub\nWork()\nLet x =\nEnd Sub\n", 0},
		{"LE03-unknown-prefix", wrap("???\nLet x =\n"), 0},
		{"LE03-nested", wrap("If True Then\nLet x =\nEnd If\n"), 0},
		{"LE03-function", "Option Explicit\nFunction Work() As Long\nLet Work =\nEnd Function\n", 0},
		{"LE03-unknown-module", "Const z = 1\n" + wrap("Let x =\n"), 0},
		{"LE04-excluded", wrap("#If False Then\nLet x =\n#End If\n"), 0},
		{"LE04-unknown", wrap("#If Flag Then\nLet x =\n#End If\n"), 0},
		{"LE04-selected", wrap("#If True Then\nLet x =\n#End If\n"), 0},
		{"LE04-other-directive", wrap("Let x =\n") + "#If False Then\nSub Other()\nEnd Sub\n#End If\n", 0},
		{"LE05-independent", wrap("Let x =\n") + "Sub Other()\nDim y As Long\nDim Y As Long\nDim z As UnknownType\nEnd Sub\n", 1},
		{"LE05-exit", wrap("Let x =\n") + "Sub Other()\nExit Function\nEnd Sub\n", 1},
	} {
		for _, nl := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\ufeff"} {
				t.Run(tc.name+nl+bom, func(t *testing.T) {
					text := bom + strings.ReplaceAll("' 日本語😀\n"+tc.text, "\n", nl)
					r, err := Check(Input{ProjectName: "Demo", ModuleName: "Main", Text: text, AttributesKnownEmpty: true})
					if err != nil {
						t.Fatal(err)
					}
					p, err := NewProject("Demo", []ModuleInput{{Name: "Main", Text: text, AttributesKnownEmpty: true}, {Name: "Aux", Text: "Option Explicit\nSub Extra()\nEnd Sub\n", AttributesKnownEmpty: true}})
					if err != nil {
						t.Fatal(err)
					}
					pr, err := CheckProject(p)
					if err != nil {
						t.Fatal(err)
					}
					for _, got := range []Result{r, pr.Modules[0].Result} {
						count := 0
						for _, v := range got.Violations {
							if v.Code != "compile.syntax.missing-let-expression" {
								if tc.name != "LE05-independent" || v.Code != "compile.duplicate-local" {
									t.Fatalf("unexpected violation: %+v", v)
								}
								continue
							}
							count++
							a, b := v.Span.Bounds()
							if a != b || a == 0 || text[a-1] != '=' || v.Span.Source().Text() != text || v.Previous.HasLocation() {
								t.Fatalf("lost missing-expression site: %+v", v)
							}
							if !slices.ContainsFunc(got.Gaps, func(g diagnostic.Diagnostic) bool {
								return g.Code == "parser.recovery.missing" && g.Span == v.Span && g.Reason == diagnostic.Unverified
							}) {
								t.Fatal("same-site recovery lost")
							}
						}
						if count != tc.want {
							t.Fatalf("syntax violations = %d, want %d: %+v", count, tc.want, got)
						}
						if tc.name == "LE05-independent" {
							if !slices.ContainsFunc(got.Violations, func(v Violation) bool { return v.Code == "compile.duplicate-local" }) || !slices.ContainsFunc(got.Gaps, func(g diagnostic.Diagnostic) bool { return g.Code == "compile.unsupported-type" }) {
								t.Fatal("independent semantic fact or gap lost")
							}
						}
					}
					if len(pr.Gaps) < 2 || pr.Modules[0].Result.Violations == nil && tc.want > 0 {
						t.Fatal("project gaps/facts lost")
					}
				})
			}
		}
	}
}

func TestMissingLetContextEvidence(t *testing.T) {
	for _, marker := range []string{"Let ", ""} {
		for _, input := range []Input{
			{ProjectName: "Demo", ModuleName: "Main"},
			{ProjectName: "", ModuleName: "Main", AttributesKnownEmpty: true},
			{ProjectName: "Demo", ModuleName: "Demo", AttributesKnownEmpty: true},
		} {
			input.Text = "Option Explicit\nSub Work()\n" + marker + "x =\nEnd Sub\n"
			r, err := Check(input)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Violations) != 0 || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool { return g.Code == "compile.context" }) || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool { return g.Code == "parser.recovery.missing" }) {
				t.Fatalf("unknown context acquired a syntax fact or lost gaps: %+v", r)
			}
		}
	}
}
