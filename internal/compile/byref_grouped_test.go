package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// BRG01..07: pinned-spec facts; BRG02's product-document conflict is unverified.
func TestByRefGroupedValues(t *testing.T) {
	for _, mode := range []string{"", "ByRef "} {
		for _, eol := range []string{"\n", "\r\n"} {
			for _, value := range []string{"(vAlUe)", "((vAlUe))", "(0)", "(1)", "((32767))"} {
				text := strings.ReplaceAll(simpleText(mode+"a As Long", "a:="+value, "' 日本語😀\nDim value As Long\n"), "\n", eol)
				for _, r := range simpleResults(t, text, true) {
					if len(r.Calls) != 1 || len(r.Calls[0].byrefLocals) != 1 {
						t.Fatalf("BRG01/02 missing grouped facts: %s", text)
					}
					c := r.Calls[0]
					fact := c.byrefLocals[0]
					long := strings.Contains(value, "vAlUe")
					wantType := "Integer"
					if long {
						wantType = "Long"
					}
					if len(r.Violations) != 0 || fact.sourceType != wantType || fact.compatible != long || fact.temporaryRequired != long || fact.binding != nil || fact.group == nil || fact.group.Site != fact.association.actual.Value || fact.association.parameter.Name.Text != "a" {
						t.Fatalf("BRG01/02 value classification/type/compatibility: %+v violations=%v", fact, codes(r))
					}
					assertFunctionSite(t, fact.group.Site.Span, r.ir.source, value, strings.Index(text, value))
					leaf := fact.group
					for leaf.Kind == syntax.GroupExpression {
						start, end := leaf.Site.Span.Bounds()
						if leaf.Site.Span.Source() != r.ir.source || text[start:end] != leaf.Site.Text || !strings.HasPrefix(leaf.Site.Text, "(") || !strings.HasSuffix(leaf.Site.Text, ")") {
							t.Fatal("BRG07 group span lost")
						}
						leaf = leaf.Left
					}
					if long {
						assertFunctionSite(t, leaf.Site.Span, r.ir.source, "vAlUe", strings.Index(text, "vAlUe"))
						assertFunctionSite(t, fact.declaration.Span, r.ir.source, "value", strings.Index(text, "value"))
					} else {
						if fact.declaration.Span.HasLocation() {
							t.Fatal("BRG02 literal gained a declaration")
						}
						if !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
							return g.Code == "compile.call-arguments-unverified" && g.Kind == diagnostic.Incomplete && g.Reason == diagnostic.Unverified && g.Span == fact.group.Site.Span && strings.Contains(g.Message, "Integer") && strings.Contains(g.Message, "ByRef Long")
						}) {
							t.Fatal("BRG02 missing located unverified conflict")
						}
						assertFunctionSite(t, fact.association.parameter.Type.Span, r.ir.source, "Long", strings.LastIndex(text, "Long)"))
					}
					if c.ArgumentsChecked || len(c.Arguments) != 0 || len(r.ir.byrefArguments) != 0 || len(r.ir.procedures[0].operations) != 0 || len(r.ir.coverage.holes) != 1 || r.ir.coverage.complete() || len(r.ValueAssignments) != 1 || !slices.Contains(gapCodes(r), "compile.call-arguments-unverified") {
						t.Fatal("BRG06 value fact became executable IR")
					}
				}
			}
		}
	}
}

func TestByRefGroupedConflictKeepsIndependentViolations(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		for _, value := range []string{"(0)", "(1)", "((32767))"} {
			text := strings.ReplaceAll(simpleText("ByRef a As Long, b As Long", value+", s", "' 日本語😀\nDim s As String\nDim d As Long\nDim D As Long\n"), "\n", eol)
			for _, r := range simpleResults(t, text, true) {
				if !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local", "compile.argument-type"}) {
					t.Fatalf("BRG02 independent violations lost: %v", codes(r))
				}
				c := r.Calls[0]
				if len(c.byrefLocals) != 2 || c.ArgumentsChecked || len(c.Arguments) != 0 || len(r.ir.byrefArguments) != 0 || len(r.ir.procedures[0].operations) != 0 || r.ir.coverage.complete() {
					t.Fatal("BRG02 conflict became executable or suppressed independent facts")
				}
				if r.Violations[1].Span != c.byrefLocals[1].association.actual.Value.Span || r.Violations[1].Previous != c.byrefLocals[1].association.parameter.Type.Span || c.byrefLocals[1].sourceType != "String" {
					t.Fatal("BRG02 bare String mismatch sites lost")
				}
				if !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
					return g.Reason == diagnostic.Unverified && g.Span == c.byrefLocals[0].group.Site.Span
				}) {
					t.Fatal("BRG02 conflict hidden by independent violations")
				}
			}
		}
	}
}

func TestByRefGroupedCrossModuleAndDirect(t *testing.T) {
	for _, kind := range []string{"Sub", "Function"} {
		for _, args := range []string{"(x), x", "b:=x, a:=((x))", "b:=((x)), a:=x", "(0), x", "b:=x, a:=(1)", "b:=x, a:=((32767))"} {
			provider := "Option Explicit\n" + kind + " Work(ByRef a As Long, b As Long)"
			if kind == "Function" {
				provider += " As Long"
			}
			provider += "\nEnd " + kind + "\n"
			consumer := body("' 日本語😀\nDim x As Long\nCall Provider.Work(" + args + ")\n")
			project, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{{"Consumer", consumer, true}, {"Provider", provider, true}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				p, err := CheckProject(project)
				if err != nil {
					t.Fatal(err)
				}
				r := p.Modules[0].Result
				c := r.Calls[0]
				if len(c.byrefLocals) != 2 || len(r.ir.byrefArguments) != 1 || len(r.Violations) != 0 || c.ArgumentsChecked || len(c.Arguments) != 0 || len(r.ir.procedures[0].operations) != 0 || len(r.ir.coverage.holes) != 1 || p.ir.complete() {
					t.Fatalf("BRG03/06 mixed direct/value facts: %+v", r)
				}
				for i, fact := range c.byrefLocals {
					association := c.associations[i]
					if fact.association.actual.Value != association.actual.Value || fact.association.parameter.Name != association.parameter.Name || fact.association.parameter.Name.Span.Source() != p.Modules[1].Source {
						t.Fatal("BRG03 source/formal identity lost")
					}
					grouped := strings.HasPrefix(association.actual.Value.Text, "(")
					integer := grouped && !strings.Contains(association.actual.Value.Text, "x")
					if (fact.group != nil) != grouped || fact.temporaryRequired != (grouped && !integer) || (fact.binding == nil) != grouped || fact.compatible == integer {
						t.Fatal("BRG01 direct Location confused with temporary")
					}
					if integer {
						assertFunctionSite(t, fact.association.parameter.Type.Span, p.Modules[1].Source, "Long", strings.Index(provider, "Long"))
						if fact.sourceType != "Integer" || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
							return g.Reason == diagnostic.Unverified && g.Span == fact.group.Site.Span
						}) {
							t.Fatal("BRG02 cross-module conflict lost type/formal/actual evidence")
						}
					}
					if grouped {
						continue
					}
					if fact.binding.actual.id.role != boundLocalRole || fact.binding.parameter.id.role != boundParameterRole || fact.binding.actual.site != association.actual.Value {
						t.Fatal("BRG01 direct binding changed")
					}
				}
			}
		}
	}
}

func TestByRefGroupedPendingAndAssociationGates(t *testing.T) {
	for _, tc := range []struct{ params, args, locals string }{
		{"ByRef a As Long", "(s)", "Dim s As String\n"},
		{"ByRef a As Long", "(s)", "Dim s As Boolean\n"},
		{"ByRef a As Long", "(value)", ""},
		{"ByRef a As Long", "(x)", "Dim X As Long\n"},
		{"ByRef a As Long", "(x)", "Const hidden = 1\n"},
		{"ByRef a As Long", "(x)", "Dim X As UnknownType\n"},
		{"ByVal a As Long", "(x)", ""},
		{"Optional ByVal a As Long = 1", "(x)", ""},
		{"Optional ByRef a As Long", "(x)", ""},
		{"ParamArray a() As Variant", "(x)", ""},
		{"ByRef a As UnknownType", "(x)", ""},
	} {
		for _, r := range simpleResults(t, simpleText(tc.params, tc.args, tc.locals), true) {
			for _, c := range r.Calls {
				if len(c.byrefLocals) != 0 || c.ArgumentsChecked || c.paramArray != nil {
					t.Fatalf("BRG04/05 unsupported evidence: %+v", c)
				}
			}
			if slices.Contains(codes(r), "compile.argument-type") || len(r.Gaps) == 0 {
				t.Fatal("BRG04 unsupported case became mismatch/success")
			}
		}
	}
	for _, args := range []string{"(32768)", "(1&)", "(x + 0)", "(Other.Value)", "(Other())", "(True)", "(\"1\")", "(missing)", "(x", "x)"} {
		for _, r := range simpleResults(t, simpleText("ByRef a As Long", args, ""), true) {
			for _, c := range r.Calls {
				if len(c.byrefLocals) != 0 || c.ArgumentsChecked {
					t.Fatalf("BRG04 unknown expression got evidence: %s", args)
				}
			}
			if slices.Contains(codes(r), "compile.argument-type") || len(r.Gaps) == 0 {
				t.Fatalf("BRG04 inferred mismatch: %s", args)
			}
		}
	}
	for _, tc := range []struct{ args, code string }{
		{"(x), (x)", "compile.argument-count"}, {"wrong:=(x)", "compile.argument-name"},
		{"a:=(x), a:=(x)", "compile.argument-duplicate"}, {"a:=(x), (x)", "compile.argument-order"},
	} {
		for _, r := range simpleResults(t, simpleText("ByRef a As Long", tc.args, ""), true) {
			if len(r.Violations) != 0 || len(r.Calls[0].byrefLocals) != 0 || r.Calls[0].argumentsAssociated || !slices.Contains(gapCodes(r), "compile.call-arguments-unverified") {
				t.Fatalf("BRG05 association gate stays pending: %s %+v", tc.args, r)
			}
		}
	}
	for _, text := range []string{
		strings.Replace(simpleText("ByRef a As Long", "(value)", ""), "End Sub", "Dim value As Long\nEnd Sub", 1),
		strings.Replace(simpleText("ByRef a As Long", "(x)", ""), "Sub Main()\nDim x As Long", "Sub Main(ByRef x As Long)", 1),
		strings.Replace(simpleText("ByRef a As Long", "(x)", ""), "Sub Main()\nDim x As Long", "Sub Main(ByVal x As Long)", 1),
		simpleText("ByRef a As Long", "(x)", "") + "Function Broken( As Long\n",
	} {
		for _, r := range simpleResults(t, text, true) {
			for _, c := range r.Calls {
				if len(c.byrefLocals) != 0 {
					t.Fatal("BRG04 incomplete scope/forwarding evidence")
				}
			}
		}
	}
	p := projectChecked(t, ModuleInput{"Consumer", body("Dim x As Long\nCall Provider.Work((x))\n"), true}, ModuleInput{"Provider", "Option Explicit\nSub Work(a As Long)\nEnd Sub\n", true})
	if len(p.Modules[0].Result.Calls) != 0 || !slices.Contains(gapCodes(p.Modules[0].Result), "compile.call-lookup-unverified") {
		t.Fatal("BRG04 unknown references became a call")
	}
}
