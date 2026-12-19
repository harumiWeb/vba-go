package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestEmptyPositionalRegression(t *testing.T) {
	r := byvalProject(t, body("Call Provider.Work(,2)\n"), "Optional ByVal first As Long = 7, Optional ByVal second As Long = 9")
	c := r.Modules[0].Result
	if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || len(c.Calls[0].Arguments) != 1 || c.Calls[0].Arguments[0].Parameter.Text != "second" || len(c.Calls[0].omitted) != 1 || c.Calls[0].omitted[0].parameter.Name.Text != "first" || len(c.Violations) != 0 || len(c.Gaps) != 0 {
		t.Fatalf("EP01 explicit empty position was not associated: %+v", c)
	}
}

func TestEmptyPositionalAssociationAndIR(t *testing.T) {
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		for _, actuals := range []string{",0", ",32767", " , VaLuE", ",SECOND:=2"} {
			c := namedProject(t, mode, "Optional ByVal first As Long = 7, Optional ByVal second As Long = 9", actuals).Modules[0].Result
			if len(c.Violations) != 0 || len(c.Gaps) != 0 || len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || !c.ir.coverage.complete() {
				t.Fatalf("EP01/03 %s %s: %+v", mode, actuals, c)
			}
			call := c.Calls[0]
			if !call.argumentsAssociated || len(call.Arguments) != 1 || len(call.associations) != 1 || len(call.omitted) != 1 {
				t.Fatalf("EP08 distinct explicit value and omission: %+v", call)
			}
			a, o := call.Arguments[0], call.omitted[0]
			if a.Parameter.Text != "second" || o.parameter.Name.Text != "first" || o.parameter.Value.Text != "7" || o.site.Text != "," || o.sourceType != "Integer" || a.Expression.Text == "7" {
				t.Fatalf("EP01/08 value shifted or default fabricated: %+v", call)
			}
			if o.site.Span.Source() != call.Span.Source() || o.parameter.Value.Span.Source() != call.Declaration.Span.Source() || o.site.Span.Source() == o.parameter.Value.Span.Source() {
				t.Fatal("EP07 caller/callee provenance conflated")
			}
			bc := makeBoundCall(&call, c.ir.symbols, false)
			if bc == nil || len(bc.arguments) != 1 || len(bc.omitted) != 1 || bc.omitted[0].site != o.site || bc.arguments[0].fact != a || bc.arguments[0].parameter.id != (boundID{a.Parameter.Span, boundParameterRole}) {
				t.Fatalf("EP08 Bound IR provenance lost: %+v", bc)
			}
			// The ordinary Bound IR build must carry the same fact, including RHS calls.
			found := false
			for _, op := range c.ir.procedures[0].operations {
				bound := op.call
				if op.assignment != nil {
					bound = op.assignment.value.call
				}
				if bound != nil && len(bound.omitted) == 1 && bound.omitted[0].site == o.site {
					found = true
				}
			}
			if !found {
				t.Fatal("EP08 ordinary IR build omitted explicit empty site")
			}
		}
	}
}

func TestEmptyPositionalViolations(t *testing.T) {
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		for _, tc := range []struct{ signature, actuals, code string }{
			{"ByVal first As Long, Optional ByVal second As Long = 9", ",2", "compile.argument-count"},
			{"ByRef first As Long, Optional ByVal second As Long = 9", ",2", "compile.argument-count"},
			{"ByVal first As Long, Optional ByVal second As Long = 9", ",first:=2", "compile.argument-count"},
			{"Optional ByVal first As Long = 7, Optional ByVal second As Long = 9", ",first:=2", "compile.argument-duplicate"},
			{"Optional ByVal first As Long = 7, Optional ByVal second As Long = 9", ",unknown:=2", "compile.argument-name"},
			{"Optional ByVal first As Long = 7, Optional ByVal second As Long = 9", "first:=1,,2", "compile.argument-order"},
		} {
			c := namedProject(t, mode, tc.signature, tc.actuals).Modules[0].Result
			if !slices.Equal(codes(c), []diagnostic.Code{diagnostic.Code(tc.code)}) || len(c.Calls) != 1 || c.Calls[0].ArgumentsChecked || c.Calls[0].argumentsAssociated || len(c.Calls[0].Arguments) != 0 || len(c.Calls[0].omitted) != 0 {
				t.Fatalf("EP02/03/04 %s %s: %+v", mode, tc.actuals, c)
			}
			if tc.code == "compile.argument-duplicate" && (c.Violations[0].Previous.Source() != c.Calls[0].Span.Source() || c.Violations[0].Previous == c.Violations[0].Span) {
				t.Fatal("EP03 duplicate must relate named token to original comma")
			}
		}
	}
}

func TestEmptyPositionalPending(t *testing.T) {
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		for _, actuals := range []string{"1,", ",", ",,2", "1,,2", ",2,3", ",second:=", ",2 _\n", ",1 + 2", ",(2)", ",unknownValue", ",\"text\"", ",Nothing", ",32768"} {
			c := namedProject(t, mode, "Optional ByVal first As Long = 7, Optional ByVal second As Long = 9", actuals).Modules[0].Result
			if len(c.Violations) != 0 || len(c.Gaps) == 0 || len(c.ValueAssignments) != 0 {
				t.Fatalf("EP05/06 unsupported actual %q: %+v", actuals, c)
			}
			for _, call := range c.Calls {
				if call.ArgumentsChecked || len(call.Arguments) != 0 {
					t.Fatalf("EP06 incomplete type/expression became success: %+v", call)
				}
			}
		}
		for _, signature := range []string{"Optional ByVal first As Long = 32768, Optional ByVal second As Long = 9", "Optional ByVal first As Variant, Optional ByVal second As Variant", "Optional ByRef first As Long = 7, Optional ByVal second As Long = 9", "ParamArray values() As Variant"} {
			c := namedProject(t, mode, signature, ",2").Modules[0].Result
			if len(c.Violations) != 0 || len(c.Gaps) == 0 {
				t.Fatalf("EP06 unverified signature %s: %+v", signature, c)
			}
		}
	}
	unknown := checked(t, body("Call Unknown.Work(,2)\n"))
	if len(unknown.Violations) != 0 || len(unknown.Calls) != 0 || len(unknown.Gaps) == 0 {
		t.Fatalf("EP06 unknown signature became proof: %+v", unknown)
	}
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		c := namedProject(t, mode, "", ",2").Modules[0].Result
		if len(c.Violations) != 0 || len(c.Gaps) == 0 || len(c.ValueAssignments) != 0 {
			t.Fatalf("EP05 extra empty slots became scalar-index/count proof: %+v", c)
		}
	}
	text := "Option Explicit\nSub Entry()\nDim target As Long\ntarget = Calculate(,2)\nEnd Sub\nFunction Calculate() As Long\nCalculate = 0\nEnd Function\n"
	for _, c := range []Result{checked(t, text), withReferenceNames(t, nil, ModuleInput{"Sample", text, true}).Modules[0].Result} {
		if len(c.Violations) != 0 || len(c.Gaps) == 0 || len(c.ValueAssignments) != 1 {
			t.Fatalf("EP05 simple parameterless result with empty positions: %+v", c)
		}
	}
}

func TestEmptyPositionalSingleAndProjectPositions(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, actuals := range []string{",2", ",second:=2", "1", ""} {
			text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Entry()\nDim value As Long\nvalue = Calculate("+actuals+")\nEnd Sub\nFunction Calculate(Optional ByVal first As Long = 7, Optional ByVal second As Long = 9) As Long\nCalculate = 0\nEnd Function\n", "\n", nl)
			for range 2 {
				one := checked(t, text)
				project := withReferenceNames(t, nil, ModuleInput{"Sample", text, true}).Modules[0].Result
				for _, c := range []Result{one, project} {
					if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || len(c.ValueAssignments) != 2 || len(c.Violations) != 0 || len(c.Gaps) != 0 || !c.ir.coverage.complete() {
						t.Fatalf("EP07 ordinary Check/CheckProject: %+v", c)
					}
					for _, omitted := range c.Calls[0].omitted {
						if omitted.site.Span.HasLocation() != strings.HasPrefix(actuals, ",") {
							t.Fatalf("EP08 unspecified suffix acquired a caller site: %+v", omitted)
						}
						for _, atom := range []syntax.Atom{omitted.site, omitted.parameter.Name, omitted.parameter.Value} {
							if !atom.Span.HasLocation() {
								continue
							}
							start, end := atom.Span.Bounds()
							if atom.Span.Source().Text() != text || text[start:end] != atom.Text {
								t.Fatalf("EP07 original byte range: %+v", atom)
							}
						}
					}
				}
			}
		}
	}
}
