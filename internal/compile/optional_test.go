package compile

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestOptionalLongTrailingRegression(t *testing.T) {
	r := byvalProject(t, body("Call Provider.Work(1)\n"), "ByVal first As Long, Optional ByVal second As Long = 7")
	c := r.Modules[0].Result
	if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || len(c.Violations) != 0 || len(c.Gaps) != 0 {
		t.Fatalf("OL01 trailing Optional was not checked: %+v", c)
	}
}

func TestOptionalLongAssociationAndIR(t *testing.T) {
	for _, tc := range []struct {
		id, signature, actuals string
		formals, omitted       []string
	}{
		{"OL01", "ByVal first As Long, Optional ByVal second As Long = 7", "1", []string{"first"}, []string{"second"}},
		{"OL02-empty", "Optional ByVal first As Long = 0", "", nil, []string{"first"}},
		{"OL02-explicit", "Optional ByVal first As Long = 0", "0", []string{"first"}, nil},
		{"OL03-full", "ByVal first As Long, Optional ByVal second As Long = 32767", "1, 2", []string{"first", "second"}, nil},
		{"OL03-named", "ByVal first As Long, Optional ByVal second As Long = 7", "FIRST:=1, SeCoNd:=2", []string{"first", "second"}, nil},
		{"OL03-reverse", "ByVal first As Long, Optional ByVal second As Long = 7", "second:=2, first:=1", []string{"second", "first"}, nil},
		{"OL03-skip", "Optional ByVal first As Long = 0, Optional ByVal second As Long = 32767", "second:=2", []string{"second"}, []string{"first"}},
		{"OL03-both-omitted", "Optional ByVal first As Long = 0, Optional ByVal second As Long = 32767", "", nil, []string{"first", "second"}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			for _, nl := range []string{"\n", "\r\n"} {
				consumer := strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Entry()\nCall Provider.Work("+tc.actuals+")\nEnd Sub\n", "\n", nl)
				provider := strings.ReplaceAll("Option Explicit\nPublic Sub Work("+tc.signature+")\nEnd Sub\n", "\n", nl)
				p, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{{"Consumer", consumer, true}, {"Provider", provider, true}}, nil)
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					r, err := CheckProject(p)
					if err != nil {
						t.Fatal(err)
					}
					c := r.Modules[0].Result
					if len(c.Calls) != 1 || len(c.Gaps) != 0 || len(c.Violations) != 0 || len(r.Modules[1].Result.Gaps) != 0 {
						t.Fatalf("OL01/03: %+v", r)
					}
					call := c.Calls[0]
					if !call.ArgumentsChecked || !call.argumentsAssociated || len(call.Arguments) != len(tc.formals) || len(call.associations) != len(tc.formals) || len(call.omitted) != len(tc.omitted) {
						t.Fatalf("OL08 missing certainty or distinct omission: %+v", call)
					}
					assertAtom := func(a syntax.Atom, caller bool) {
						t.Helper()
						want := r.Modules[1].Source
						if caller {
							want = r.Modules[0].Source
						}
						start, end := a.Span.Bounds()
						if a.Span.Source() != want || want.Text()[start:end] != a.Text {
							t.Fatalf("OL07 source ownership: %+v", a)
						}
					}
					for i, a := range call.Arguments {
						if a.Parameter.Text != tc.formals[i] || a.SourceType != "Integer" {
							t.Fatalf("OL03 source order: %+v", a)
						}
						assertAtom(a.Expression, true)
						assertAtom(a.Parameter, false)
					}
					for i, omitted := range call.omitted {
						if omitted.parameter.Name.Text != tc.omitted[i] || omitted.sourceType != "Integer" {
							t.Fatalf("OL08 omission order: %+v", omitted)
						}
						assertAtom(omitted.parameter.Optional, false)
						assertAtom(omitted.parameter.Value, false)
						for _, a := range call.Arguments {
							if omitted.parameter.Value.Span == a.Expression.Span {
								t.Fatal("OL08 default impersonated actual")
							}
						}
					}
					operations := c.ir.procedures[0].operations
					if len(operations) != 1 || operations[0].call == nil || len(operations[0].call.arguments) != len(tc.formals) || !slices.EqualFunc(operations[0].call.omitted, call.omitted, func(a, b omittedArgument) bool {
						return a.parameter.Name == b.parameter.Name && a.parameter.Value == b.parameter.Value && a.sourceType == b.sourceType
					}) || !c.ir.coverage.complete() {
						t.Fatalf("OL08 private call IR: %+v", c.ir)
					}
					for _, parameter := range call.parameters {
						symbol := c.ir.symbols[boundID{parameter.Name.Span, boundParameterRole}]
						if symbol.optional != parameter.Optional || symbol.defaultValue != parameter.Value {
							t.Fatal("OL08 signature provenance lost")
						}
					}
					if len(call.omitted) > 0 {
						incomplete := maps.Clone(c.ir.symbols)
						delete(incomplete, boundID{call.omitted[0].parameter.Name.Span, boundParameterRole})
						if makeBoundCall(&call, incomplete, false) != nil {
							t.Fatal("OL08 missing omitted formal emitted complete call IR")
						}
					}
				}
			}
		})
	}
}

func TestOptionalLongViolations(t *testing.T) {
	for _, tc := range []struct{ actuals, code string }{
		{"", "compile.argument-count"},
		{"second:=2", "compile.argument-count"},
		{"1, 2, 3", "compile.argument-count"},
		{"other:=1", "compile.argument-name"},
		{"1, first:=2", "compile.argument-duplicate"},
		{"second:=2, second:=1", "compile.argument-duplicate"},
		{"first:=1, 2", "compile.argument-order"},
	} {
		t.Run(tc.actuals, func(t *testing.T) {
			r := byvalProject(t, body("Call Provider.Work("+tc.actuals+")\n"), "ByVal first As Long, Optional ByVal second As Long = 7")
			c := r.Modules[0].Result
			if !slices.Equal(codes(c), []diagnostic.Code{diagnostic.Code(tc.code)}) || len(c.Calls) != 1 || c.Calls[0].argumentsAssociated || c.Calls[0].ArgumentsChecked || len(c.Calls[0].omitted) != 0 {
				t.Fatalf("OL04: %+v", c)
			}
		})
	}
}

func TestOptionalLongPending(t *testing.T) {
	for _, signature := range []string{
		"Optional ByVal value As Long", "Optional ByVal value As Long = 32768", "Optional ByVal value As Long = 1 + 2",
		"Optional ByVal value As Long = -1", "Optional ByVal value As Long = 1&", "Optional ByVal value As Long = &H1",
		"Optional ByVal value As Long = 1.0", "Optional ByVal value As Long = MissingName", "Optional ByVal value As Long = \"1\"",
		"Optional ByRef value As Long = 1", "Optional value As Long = 1", "Optional ByVal value As Variant",
		// Plain ParamArray moved to PA; Optional plus ParamArray remains outside the supported signature.
		"Optional ByVal value As Long = 1, ParamArray values() As Variant", "Optional ByVal value As Long = 1, ByVal other As Long",
	} {
		t.Run(signature, func(t *testing.T) {
			r := byvalProject(t, body("Call Provider.Work(1, 2, 3)\n"), signature)
			c := r.Modules[0].Result
			if len(c.Violations) != 0 || len(c.Gaps) == 0 || len(r.Modules[1].Result.Gaps) == 0 {
				t.Fatalf("OL05 signature became count/type proof: %+v", r)
			}
			for _, call := range c.Calls {
				if call.ArgumentsChecked || call.argumentsAssociated {
					t.Fatalf("OL05 unsupported default: %+v", call)
				}
			}
		})
	}
	// Explicit in-range empty positions moved to EP01..EP08.
	for _, actuals := range []string{"1,", "1,,2", "1 + 2", "\"1\"", "Nothing", "missingName", "32768"} {
		r := byvalProject(t, body("Call Provider.Work("+actuals+")\n"), "Optional ByVal first As Long = 0, Optional ByVal second As Long = 7")
		c := r.Modules[0].Result
		if len(c.Violations) != 0 || len(c.Gaps) == 0 {
			t.Fatalf("OL05/06 unsupported actual %q: %+v", actuals, c)
		}
		for _, call := range c.Calls {
			if call.ArgumentsChecked || len(call.Arguments) != 0 {
				t.Fatalf("OL06 unsupported actual: %+v", call)
			}
		}
	}
}

func TestOptionalLongMixedByRef(t *testing.T) {
	for _, typ := range []string{"Long", "String", "Boolean"} {
		r := byvalProject(t, body("Dim value As "+typ+"\nCall Provider.Work(first:=value)\n"), "ByRef first As Long, Optional ByVal second As Long = 7")
		c := r.Modules[0].Result
		if len(c.Calls) != 1 {
			t.Fatalf("OL06 target missing: %+v", c)
		}
		call := c.Calls[0]
		if !call.argumentsAssociated || call.ArgumentsChecked || len(call.Arguments) != 0 || len(call.omitted) != 1 || len(call.byrefLocals) != 1 || len(c.ir.coverage.holes) != 0 || len(c.ir.execution.unavailable) != 1 {
			t.Fatalf("OL06 ByRef conflated with checked ByVal: %+v", c)
		}
		var want []diagnostic.Code
		if typ != "Long" {
			want = []diagnostic.Code{"compile.argument-type"}
		}
		if !slices.Equal(codes(c), want) || len(c.Gaps) != 0 || c.ir.coverage.complete() != (typ == "Long") {
			t.Fatalf("OL06 ByRef proof lost: %+v", c)
		}
	}
}

func TestOptionalLongFunctionCheckAndProject(t *testing.T) {
	for _, actuals := range []string{"", "value:=0", "1"} {
		text := "Option Explicit\nSub Entry()\nDim result As Long\nresult = Calculate(" + actuals + ")\nEnd Sub\nFunction Calculate(Optional ByVal value As Long = 7) As Long\nCalculate = value\nEnd Function\n"
		for range 2 {
			c := checked(t, text)
			p := withReferenceNames(t, nil, ModuleInput{"Sample", text, true})
			for _, c := range []Result{c, p.Modules[0].Result} {
				if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || len(c.ValueAssignments) != 2 || len(c.Violations) != 0 || len(c.Gaps) != 0 || !c.ir.coverage.complete() {
					t.Fatalf("OL02/07 Function: %+v", c)
				}
			}
		}
	}
	// Qualified calls retain the ordinary unknown-reference-name gate.
	p, err := NewProject("Experiment", []ModuleInput{{"Consumer", body("Call Provider.Work()\n"), true}, {"Provider", "Option Explicit\nSub Work(Optional ByVal value As Long = 7)\nEnd Sub\n", true}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckProject(p)
	if err != nil || len(r.Modules[0].Result.Calls) != 0 || len(r.Modules[0].Result.Violations) != 0 {
		t.Fatalf("OL07 reference gate: %+v %v", r, err)
	}
}

func TestOptionalLongSubNoArgumentListAndLocalActual(t *testing.T) {
	for _, actuals := range []string{"", "()", "(value)", "(amount:=value)"} {
		r := byvalProject(t, body("Dim value As Long\nCall Provider.Work"+actuals+"\n"), "Optional ByVal amount As Long = 7")
		c := r.Modules[0].Result
		if len(c.Calls) != 1 || len(c.Violations) != 0 || len(c.Gaps) != 0 || !c.Calls[0].ArgumentsChecked {
			t.Fatalf("OL02 Sub/local actual %q: %+v", actuals, c)
		}
		call := c.Calls[0]
		if strings.Contains(actuals, "value") {
			if len(call.omitted) != 0 || len(call.Arguments) != 1 || call.Arguments[0].SourceType != "Long" || call.Arguments[0].Declaration.Text != "value" {
				t.Fatalf("OL03 explicit Long: %+v", call)
			}
		} else if len(call.omitted) != 1 || len(call.Arguments) != 0 {
			t.Fatalf("OL02 omitted: %+v", call)
		}
	}
}
