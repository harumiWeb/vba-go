package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// NL01..NL08: specified independently in m1-named-long-expectations.md.
// These tests use the normal source/project entry, never fabricated bound syntax.
func namedProject(t *testing.T, mode, parameters, arguments string) ProjectResult {
	t.Helper()
	provider := "Option Explicit\nPublic Sub Work(" + parameters + ")\nEnd Sub\n"
	statement := "Call Provider.Work(" + arguments + ")\n"
	if mode != "Sub" {
		provider = "Option Explicit\nPublic Function Work(" + parameters + ") As Long\nWork = 0\nEnd Function\n"
	}
	if mode == "RHS" {
		statement = "Dim target As Long\ntarget = Provider.Work(" + arguments + ")\n"
	}
	return withReferenceNames(t, nil,
		ModuleInput{"Consumer", "Option Explicit\nSub Entry(ByVal incoming As Long)\nDim value As Long\n" + statement + "End Sub\n", true},
		ModuleInput{"Provider", provider, true})
}

func TestNamedLongAssociations(t *testing.T) {
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		for _, tc := range []struct {
			id, parameters, arguments             string
			labels, values, formals, declarations []string
		}{
			{"NL01-one", "ByVal amount As Long", "amount:=1", []string{"amount"}, []string{"1"}, []string{"amount"}, []string{""}},
			{"NL01-forward", "ByVal first As Long, ByVal second As Long", "first:=17, second:=29", []string{"first", "second"}, []string{"17", "29"}, []string{"first", "second"}, []string{"", ""}},
			{"NL01-reverse", "ByVal first As Long, ByVal second As Long", "second:=29, first:=17", []string{"second", "first"}, []string{"29", "17"}, []string{"second", "first"}, []string{"", ""}},
			{"NL02-case-local", "ByVal first As Long, ByVal second As Long", "SECOND:=VaLuE, FIRST:=INCOMING", []string{"SECOND", "FIRST"}, []string{"VaLuE", "INCOMING"}, []string{"second", "first"}, []string{"value", "incoming"}},
			{"NL03-mixed", "ByVal first As Long, ByVal second As Long", "17, SECOND:=29", []string{"", "SECOND"}, []string{"17", "29"}, []string{"first", "second"}, []string{"", ""}},
		} {
			t.Run(mode+"/"+tc.id, func(t *testing.T) {
				r := namedProject(t, mode, tc.parameters, tc.arguments)
				c := r.Modules[0].Result
				if len(c.Calls) != 1 || len(c.Gaps) != 0 || len(c.Violations) != 0 || !c.Calls[0].ArgumentsChecked || len(c.Calls[0].Arguments) != len(tc.values) {
					t.Fatalf("expected checked named association: %+v", c)
				}
				if mode == "RHS" && (len(c.ValueAssignments) != 1 || c.ValueAssignments[0].Call == nil || !c.ValueAssignments[0].Call.ArgumentsChecked) {
					t.Fatalf("named Function value not checked: %+v", c)
				}
				for i, a := range c.Calls[0].Arguments {
					if a.Label.Text != tc.labels[i] || a.Expression.Text != tc.values[i] || a.Parameter.Text != tc.formals[i] || a.Declaration.Text != tc.declarations[i] {
						t.Fatalf("source order/parameter association %d: %+v", i, a)
					}
					wantType := "Integer"
					if tc.declarations[i] != "" {
						wantType = "Long"
					}
					if a.SourceType != wantType || a.Expression.Span.Source() != r.Modules[0].Source || a.Parameter.Span.Source() != r.Modules[1].Source || a.Label.Text != "" && a.Label.Span.Source() != r.Modules[0].Source {
						t.Fatalf("types/ownership: %+v", a)
					}
				}
			})
		}
	}
}

func TestNamedLongIncompatibleAssociation(t *testing.T) {
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		for _, tc := range []struct {
			id, arguments  string
			code           diagnostic.Code
			site, previous string
		}{
			{"NL03-order", "first:=1, 2", "compile.argument-order", "2", "Provider.Work"},
			{"NL04-unknown", "absent:=1, second:=2", "compile.argument-name", "absent", "Work"},
			{"NL04-duplicate", "first:=1, first:=2", "compile.argument-duplicate", "first", "first"},
			{"NL04-case-duplicate", "first:=1, FIRST:=2", "compile.argument-duplicate", "FIRST", "first"},
			{"NL04-positional-duplicate", "1, first:=2", "compile.argument-duplicate", "first", "1"},
			{"NL04-reverse-order", "second:=2, 1", "compile.argument-order", "1", "Provider.Work"},
			{"NL05-first-missing", "second:=2", "compile.argument-count", "Provider.Work", "Work"},
			{"NL05-second-missing", "first:=1", "compile.argument-count", "Provider.Work", "Work"},
			{"EP02-required-empty", ",first:=1", "compile.argument-count", ",", "first"},
			{"EP04-order-empty", "first:=1,,second:=2", "compile.argument-order", ",", "Provider.Work"},
		} {
			t.Run(mode+"/"+tc.id, func(t *testing.T) {
				r := namedProject(t, mode, "ByVal first As Long, ByVal second As Long", tc.arguments)
				c := r.Modules[0].Result
				if !slices.Equal(codes(c), []diagnostic.Code{tc.code}) || len(c.Gaps) != 0 || len(c.Calls) != 1 || c.Calls[0].ArgumentsChecked || len(c.Calls[0].Arguments) != 0 || len(c.ValueAssignments) != 0 {
					t.Fatalf("missing independent association violation: %+v", c)
				}
				v := c.Violations[0]
				start, end := v.Span.Bounds()
				ps, pe := v.Previous.Bounds()
				if v.Span.Source() != r.Modules[0].Source || !strings.Contains(v.Span.Source().Text()[start:end], tc.site) || !strings.Contains(v.Previous.Source().Text()[ps:pe], tc.previous) {
					t.Fatalf("violation lost independent sites: %+v", v)
				}
				if tc.code == "compile.argument-duplicate" && (v.Span == v.Previous || v.Previous.Source() != r.Modules[0].Source) {
					t.Fatalf("duplicate sites conflated: %+v", v)
				}
			})
		}
	}
}

func TestNamedLongUnsupportedEvidence(t *testing.T) {
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		for _, args := range []string{"first:=1 + 2, second:=3", "first:=(1), second:=2", "first:=Other.Value, second:=2", "first:=1,", "[first]:=1, second:=2", "first:=1 _\n, second:=2", "first:=undeclared, second:=2", "first:=32768, second:=2", "first:=1, second:=\"text\"", "first:=", "first%:=1, second:=2"} {
			t.Run(mode+"/NL07-"+args, func(t *testing.T) {
				r := namedProject(t, mode, "ByVal first As Long, ByVal second As Long", args).Modules[0].Result
				if len(r.Violations) != 0 || len(r.Gaps) == 0 || len(r.ValueAssignments) != 0 {
					t.Fatalf("unsupported evidence became result: %+v", r)
				}
				for _, call := range r.Calls {
					if call.ArgumentsChecked || len(call.Arguments) != 0 {
						t.Fatalf("partial success: %+v", call)
					}
				}
			})
		}
		// Required ByRef name violations are independently covered by BR04.
		for _, params := range []string{"Optional ByRef first As Long", "Optional first As Long", "Optional ByVal first As Long = 1 + 2", "ParamArray first() As Variant", "ByVal first As String", "ByVal first As Long, ByVal FIRST As Long"} {
			t.Run(mode+"/NL07-signature-"+params, func(t *testing.T) {
				r := namedProject(t, mode, params, "absent:=1").Modules[0].Result
				if len(r.Violations) != 0 || len(r.Gaps) == 0 {
					t.Fatalf("unverified signature became proof: %+v", r)
				}
				for _, call := range r.Calls {
					if call.ArgumentsChecked {
						t.Fatal("unverified signature checked")
					}
				}
			})
		}
	}
}

func TestNamedLongSourceOwnershipAndLookupGates(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		consumer := strings.ReplaceAll("Option Explicit\n' 日本語 😀\nSub Entry()\nCall pRoViDeR.wOrK(SECOND:=29, FIRST:=17)\nEnd Sub\n", "\n", nl)
		provider := strings.ReplaceAll("Option Explicit\nPublic Sub Work(ByVal first As Long, ByVal second As Long)\nEnd Sub\n", "\n", nl)
		for _, reverse := range []bool{false, true} {
			modules := []ModuleInput{{"Consumer", consumer, true}, {"Provider", provider, true}}
			caller := 0
			if reverse {
				slices.Reverse(modules)
				caller = 1
			}
			p, err := NewProjectWithReferenceNames("ExperimentProject", modules, nil)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				r, err := CheckProject(p)
				if err != nil {
					t.Fatal(err)
				}
				c := r.Modules[caller].Result
				if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked {
					t.Fatalf("NL08: %+v", c)
				}
				for _, arg := range c.Calls[0].Arguments {
					for _, a := range []syntax.Atom{arg.Label, arg.Expression, arg.Parameter} {
						start, end := a.Span.Bounds()
						if a.Span.Source().Text()[start:end] != a.Text {
							t.Fatalf("wrong owned position: %+v", a)
						}
					}
				}
			}
			unknown, err := NewProject("ExperimentProject", modules)
			if err != nil {
				t.Fatal(err)
			}
			r, err := CheckProject(unknown)
			if err != nil || len(r.Modules[caller].Result.Calls) != 0 || len(r.Modules[caller].Result.Violations) != 0 {
				t.Fatalf("unknown references: %+v %v", r, err)
			}
		}
	}
	for _, provider := range []string{
		"Option Explicit\nPrivate Sub Work(ByVal first As Long)\nEnd Sub\n",
		"Option Explicit\nSub Work(ByVal first As Long)\nEnd Sub\nSub WORK(ByVal first As Long)\nEnd Sub\n",
	} {
		r := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Call Provider.Work(absent:=1)\n"), true}, ModuleInput{"Provider", provider, true})
		if len(r.Modules[0].Result.Calls) != 0 || len(r.Modules[0].Result.Violations) != 0 {
			t.Fatalf("unresolved target yielded argument proof: %+v", r)
		}
	}
	for _, statement := range []string{"Call External.Work(absent:=1)\n", "Call Provider.Unknown(absent:=1)\n"} {
		r := withReferenceNames(t, []string{"External"}, ModuleInput{"Consumer", body(statement), true}, ModuleInput{"Provider", "Option Explicit\nSub Work(ByVal first As Long)\nEnd Sub\n", true}).Modules[0].Result
		if len(r.Calls) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("external/unknown signature became argument proof: %+v", r)
		}
	}
	zero := namedProject(t, "Sub", "", "absent:=1").Modules[0].Result
	if !slices.Equal(codes(zero), []diagnostic.Code{"compile.argument-name"}) {
		t.Fatalf("known empty Sub signature: %+v", zero)
	}
	zero = namedProject(t, "RHS", "", "absent:=1").Modules[0].Result
	if !slices.Equal(codes(zero), []diagnostic.Code{"compile.function-result-index"}) {
		t.Fatalf("scalar Function index rule changed: %+v", zero)
	}
}
