package compile

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestParamArrayRegression(t *testing.T) {
	r := byvalProject(t, body("Call Provider.Work(1, 2, 3)\n"), "ByVal first As Long, ParamArray rest() As Variant")
	c := r.Modules[0].Result
	if len(c.Calls) != 1 || !c.Calls[0].argumentsAssociated || len(c.Calls[0].associations) != 3 || len(c.Violations) != 0 {
		t.Fatalf("PA02 positional static association missing: %+v", c)
	}
}

func TestParamArrayStaticAssociationAndIR(t *testing.T) {
	for _, mode := range []string{"Sub", "Function"} {
		for _, tc := range []struct {
			id, signature, actuals string
			fixed, elements        int
		}{
			{"PA01-only-empty", "ParamArray rest() As Variant", "", 0, 0},
			{"PA01-fixed-empty", "ByVal first As Long, ParamArray rest() As Variant", "1", 1, 0},
			{"PA02-only-one", "ParamArray rest() As Variant", "value", 0, 1},
			{"PA02-only-many", "ParamArray rest() As Variant", "1, value, 32767", 0, 3},
			{"PA02-fixed-one", "ByVal first As Long, ParamArray rest() As Variant", "value, 0", 1, 1},
			{"PA02-fixed-many", "ByVal first As Long, pArAmArRaY rest() As vArIaNt", "1, value, 2, 3", 1, 3},
		} {
			t.Run(mode+"/"+tc.id, func(t *testing.T) {
				for _, nl := range []string{"\n", "\r\n"} {
					caller := strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Entry()\nDim value As Long\nCall Provider.Work("+tc.actuals+")\nEnd Sub\n", "\n", nl)
					ending, result := "Sub", ""
					if mode == "Function" {
						ending, result = "Function", " As Long"
					}
					callee := strings.ReplaceAll("Option Explicit\nPublic "+mode+" Work("+tc.signature+")"+result+"\nEnd "+ending+"\n", "\n", nl)
					p, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{{"Consumer", caller, true}, {"Provider", callee, true}}, nil)
					if err != nil {
						t.Fatal(err)
					}
					for range 2 {
						r, err := CheckProject(p)
						if err != nil {
							t.Fatal(err)
						}
						c := r.Modules[0].Result
						if len(c.Calls) != 1 || len(c.Violations) != 0 || len(r.Modules[1].Result.Violations) != 0 || !slices.Contains(gapCodes(c), "compile.call-arguments-unverified") || !slices.Contains(gapCodes(r.Modules[1].Result), "compile.paramarray-parameter-unverified") || r.ir.complete() {
							t.Fatalf("PA01/02/06 false rejection/completion: %+v", r)
						}
						call := c.Calls[0]
						facts := call.paramArray
						if facts == nil || !call.argumentsAssociated || call.ArgumentsChecked || len(call.Arguments) != 0 || len(call.omitted) != 0 || len(call.associations) != tc.fixed+tc.elements || len(facts.fixed) != tc.fixed || len(facts.elements) != tc.elements {
							t.Fatalf("PA01/02 static facts or runtime-value separation: %+v", call)
						}
						assertAtom := func(a syntax.Atom, caller bool) {
							t.Helper()
							want := r.Modules[1].Source
							if caller {
								want = r.Modules[0].Source
							}
							start, end := a.Span.Bounds()
							if a.Span.Source() != want || want.Text()[start:end] != a.Text {
								t.Fatalf("PA06 source ownership: %+v", a)
							}
						}
						for _, a := range []syntax.Atom{facts.parameter.ParamArray, facts.parameter.Name, facts.parameter.Type, facts.parameter.ArrayBounds} {
							assertAtom(a, false)
						}
						if boundStorage(c.ir.symbols, facts.parameter.Name) != (boundID{}) {
							t.Fatal("PA06 ParamArray inventory became implemented array storage")
						}
						operations := c.ir.procedures[0].operations
						if len(operations) != 1 || operations[0].call == nil || operations[0].call.paramArray == nil || c.ir.coverage.complete() {
							t.Fatalf("PA06 missing partial IR: %+v", c.ir)
						}
						b := operations[0].call
						if len(b.arguments) != tc.fixed || len(b.paramArray.elements) != tc.elements || b.paramArray.parameter != (boundID{facts.parameter.Name.Span, boundParameterRole}) {
							t.Fatalf("PA02 fixed/suffix lost: %+v", b)
						}
						all := append(slices.Clone(facts.fixed), facts.elements...)
						boundAll := append(slices.Clone(b.arguments), b.paramArray.elements...)
						for i, a := range all {
							if a.Expression != call.associations[i].actual.Value || a.Parameter != call.associations[i].parameter.Name {
								t.Fatal("PA02 source order changed")
							}
							wantType, target := "Integer", "Variant"
							if a.Expression.Text == "value" {
								wantType = "Long"
								assertAtom(a.Declaration, true)
							}
							if i < tc.fixed {
								target = "Long"
							}
							if a.SourceType != wantType || boundAll[i].value.typ != wantType || boundAll[i].parameter.typ != target {
								t.Fatalf("PA02 static type lost: %+v", a)
							}
							assertAtom(a.Expression, true)
							assertAtom(a.Parameter, false)
						}
						for _, parameter := range call.parameters {
							symbol := c.ir.symbols[boundID{parameter.Name.Span, boundParameterRole}]
							if symbol.paramArray != parameter.ParamArray || symbol.arrayBounds != parameter.ArrayBounds || symbol.typ != parameter.Type {
								t.Fatal("PA06 signature lost")
							}
							incomplete := maps.Clone(c.ir.symbols)
							delete(incomplete, boundID{parameter.Name.Span, boundParameterRole})
							if makeBoundCall(&call, incomplete, false) != nil {
								t.Fatal("PA06 missing formal emitted IR")
							}
						}
					}
				}
			})
		}
	}
}

func TestParamArrayFixedMissing(t *testing.T) {
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		r := namedProject(t, mode, "ByVal first As Long, ParamArray rest() As Variant", "")
		c := r.Modules[0].Result
		if !slices.Equal(codes(c), []diagnostic.Code{"compile.argument-count"}) || len(c.Calls) != 1 || c.Calls[0].argumentsAssociated || c.Calls[0].paramArray != nil || c.Calls[0].ArgumentsChecked {
			t.Fatalf("PA03 missing fixed: %+v", c)
		}
		if c.Violations[0].Span.Source() != r.Modules[0].Source || c.Violations[0].Previous.Source() != r.Modules[1].Source {
			t.Fatal("PA03 count positions lost")
		}
	}
}

func TestParamArrayPendingArgumentsAndSignatures(t *testing.T) {
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		for _, actuals := range []string{"rest:=1", "first:=1", "absent:=1", "1, rest:=2", "first:=1, 2", ",2", "1,,2", "1,", "1 + 2", "\"text\"", "unknown", "32768"} {
			c := namedProject(t, mode, "ByVal first As Long, ParamArray rest() As Variant", actuals).Modules[0].Result
			if len(c.Violations) != 0 || len(c.Gaps) == 0 {
				t.Fatalf("PA04 unsupported argument %s: %+v", actuals, c)
			}
			for _, call := range c.Calls {
				if call.ArgumentsChecked || call.paramArray != nil || len(call.Arguments) != 0 {
					t.Fatalf("PA04 unsupported became typed proof: %+v", call)
				}
			}
		}
		for _, signature := range []string{
			"ByRef first As Long, ParamArray rest() As Variant", "first As Long, ParamArray rest() As Variant",
			"Optional ByVal first As Long = 1, ParamArray rest() As Variant", "ParamArray rest() As Variant, ByVal first As Long",
			"ByVal ParamArray rest() As Variant", "ByRef ParamArray rest() As Variant", "Optional ParamArray rest() As Variant",
			"ParamArray rest As Variant()", "ParamArray rest() As Long", "ParamArray rest()", "ParamArray rest() As [Variant]",
			"ParamArray rest() As Variant()", "ParamArray rest( As Variant",
			"ParamArray rest(1) As Variant", "ParamArray rest(,) As Variant", "ParamArray rest() As Variant = 1",
			"ByVal first As Long, ByVal second As Long, ParamArray rest() As Variant",
		} {
			r := namedProject(t, mode, signature, "1, 2, 3, 4")
			c := r.Modules[0].Result
			if len(c.Calls) != 0 || len(c.Violations) != 0 || len(c.Gaps) == 0 || len(r.Modules[1].Result.Gaps) == 0 {
				t.Fatalf("PA05 signature became count proof %s: %+v", signature, r)
			}
		}
	}
}

func TestParamArrayNormalProjectFiniteRegressions(t *testing.T) {
	for _, tc := range []struct {
		id, signature, actuals, local, violation string
		checked, associated                      bool
	}{
		{"PA07-finite-extra", "ByVal first As Long", "1, 2", "", "compile.argument-count", false, false},
		{"PA07-finite-missing", "ByVal first As Long", "", "", "compile.argument-count", false, false},
		{"PA07-optional", "Optional ByVal first As Long = 7", "", "", "", true, true},
		{"PA07-byref-matching", "ByRef first As Long", "value", "Dim value As Long\n", "", false, true},
		{"PA07-byref-mismatch", "ByRef first As Long", "value", "Dim value As String\n", "compile.argument-type", false, true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			text := "Option Explicit\nSub Entry()\nDim result As Long\n" + tc.local + "result = Calculate(" + tc.actuals + ")\nEnd Sub\nFunction Calculate(" + tc.signature + ") As Long\nCalculate = 7\nEnd Function\n"
			p, err := NewProject("Experiment", []ModuleInput{{"Sample", text, true}})
			if err != nil {
				t.Fatal(err)
			}
			r, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			c := r.Modules[0].Result
			var want []diagnostic.Code
			if tc.violation != "" {
				want = []diagnostic.Code{diagnostic.Code(tc.violation)}
			}
			if len(c.Calls) != 1 || !slices.Equal(codes(c), want) {
				t.Fatalf("PA07 finite violation: %+v", c)
			}
			call := c.Calls[0]
			if call.ArgumentsChecked != tc.checked || call.argumentsAssociated != tc.associated || call.paramArray != nil {
				t.Fatalf("PA07 finite association: %+v", call)
			}
			if tc.id == "PA07-optional" && len(call.omitted) != 1 {
				t.Fatal("PA07 Optional lost default provenance")
			}
			if strings.HasPrefix(tc.id, "PA07-byref") && (len(call.byrefLocals) != 1 || slices.Contains(gapCodes(c), "compile.byref-parameter-unverified")) {
				t.Fatalf("PA07 ByRef evidence lost: %+v", c)
			}
		})
	}
}

func TestParamArrayNormalProjectAndFunctionRHS(t *testing.T) {
	noList := byvalProject(t, body("Call Provider.Work\n"), "ParamArray rest() As Variant").Modules[0].Result
	if len(noList.Calls) != 1 || noList.Calls[0].paramArray == nil || len(noList.Calls[0].paramArray.elements) != 0 || noList.Calls[0].ArgumentsChecked || len(noList.Violations) != 0 {
		t.Fatalf("PA01 absent argument list: %+v", noList)
	}
	for _, actuals := range []string{"", "1", "1, 2, 3"} {
		text := "Option Explicit\nSub Entry()\nDim result As Long\nresult = Calculate(" + actuals + ")\nEnd Sub\nFunction Calculate(ParamArray rest() As Variant) As Long\nCalculate = 7\nEnd Function\n"
		p, err := NewProject("Experiment", []ModuleInput{{"Sample", text, true}})
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			r, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range []Result{checked(t, text), r.Modules[0].Result} {
				if len(c.Calls) != 1 || c.Calls[0].paramArray == nil || !c.Calls[0].argumentsAssociated || c.Calls[0].ArgumentsChecked || len(c.Violations) != 0 || len(c.ValueAssignments) != 1 || c.ir.coverage.complete() {
					t.Fatalf("PA06 RHS falsely evaluated/completed: %+v", c)
				}
			}
		}
	}
	// Unknown reference names still prevent qualified lookup in the ordinary API.
	p, err := NewProject("Experiment", []ModuleInput{{"Consumer", body("Call Provider.Work(1, 2)\n"), true}, {"Provider", "Option Explicit\nSub Work(ParamArray rest() As Variant)\nEnd Sub\n", true}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckProject(p)
	if err != nil || len(r.Modules[0].Result.Calls) != 0 || len(r.Modules[0].Result.Violations) != 0 || !slices.Contains(gapCodes(r.Modules[0].Result), "compile.call-lookup-unverified") {
		t.Fatalf("PA07 reference gate: %+v %v", r, err)
	}
}

func TestParamArrayDuplicateSignatureDoesNotProveArity(t *testing.T) {
	r := byvalProject(t, body("Call Provider.Work()\n"), "ByVal rest As Long, ParamArray REST() As Variant")
	c := r.Modules[0].Result
	if len(c.Calls) != 1 || c.Calls[0].argumentsAssociated || c.Calls[0].paramArray != nil || len(c.Violations) != 0 || !slices.Equal(codes(r.Modules[1].Result), []diagnostic.Code{"compile.duplicate-parameter"}) {
		t.Fatalf("PA05 duplicate signature became count proof: %+v", r)
	}
}
