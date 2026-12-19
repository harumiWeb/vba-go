package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// FL01..FL11 are specified independently in m1-function-long-expectations.md.
// No test here is Microsoft VBA observation or execution evidence.
func functionModule(parameters, statements string) ModuleInput {
	return ModuleInput{"Provider", "Option Explicit\nPublic Function Calculate(" + parameters + ") As Long\n" + statements + "End Function\n", true}
}

func TestFunctionResultLocation(t *testing.T) {
	for _, tc := range []struct{ id, parameters, statements, expression, declaration, typ string }{
		{"FL02-zero", "", "Calculate = 0\n", "0", "", "Integer"},
		{"FL02-max", "", "cAlCuLaTe = 32767\n", "32767", "", "Integer"},
		{"FL02-parameter", "ByVal value As Long", "Calculate = vAlUe\n", "vAlUe", "value", "Long"},
		{"FL02-local", "", "Dim value As Long\nCalculate = value\n", "value", "value", "Long"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			m := functionModule(tc.parameters, tc.statements)
			r := checked(t, m.Text)
			if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.ValueAssignments) != 1 || len(r.Assignments) != 0 {
				t.Fatalf("result became a Dim local, missing name or unsupported function: %+v", r)
			}
			a := r.ValueAssignments[0]
			if !a.FunctionResult || a.TargetType.Text != "Long" || a.Declaration.Text != "Calculate" || a.Value.Text != tc.expression || a.SourceDeclaration.Text != tc.declaration || a.SourceType != tc.typ || a.Call != nil {
				t.Fatalf("result location/value association: %+v", a)
			}
			s, _ := a.Declaration.Span.Bounds()
			if s != strings.Index(m.Text, "Calculate") || a.Target.Span == a.Declaration.Span {
				t.Fatal("result assignment site substituted for header declaration")
			}
		})
	}
}

func TestFunctionQualifiedValues(t *testing.T) {
	for _, tc := range []struct {
		parameters, args, result string
		types                    []string
	}{
		{"", "", "Calculate = 1\n", nil},
		{"ByVal value As Long", "32767", "Calculate = value\n", []string{"Integer"}},
		{"ByVal first As Long, ByVal second As Long", "value, 2", "Calculate = second\n", []string{"Long", "Integer"}},
	} {
		for _, visibility := range []string{"", "Public "} {
			for _, reverse := range []bool{false, true} {
				t.Run("FL03-"+tc.args+visibility+map[bool]string{false: "forward", true: "reverse"}[reverse], func(t *testing.T) {
					consumer := ModuleInput{"Consumer", body("Dim value As Long\nvalue = pRoViDeR.cAlCuLaTe(" + tc.args + ")\n"), true}
					provider := functionModule(tc.parameters, tc.result)
					provider.Text = strings.Replace(provider.Text, "Public Function", visibility+"Function", 1)
					modules := []ModuleInput{consumer, provider}
					caller, target := 0, 1
					if reverse {
						slices.Reverse(modules)
						caller, target = 1, 0
					}
					p := withReferenceNames(t, []string{"VBA"}, modules...)
					r := p.Modules[caller].Result
					if len(r.ValueAssignments) != 1 || len(r.Calls) != 1 || len(r.Gaps) != 0 || len(r.Violations) != 0 || len(p.Modules[target].Result.Gaps) != 0 {
						t.Fatalf("expected checked Function value: %+v", p)
					}
					a, call := r.ValueAssignments[0], r.Calls[0]
					if a.FunctionResult || a.Call == nil || a.SourceType != "Long" || call.ProcedureKind != syntax.Function || call.ReturnType.Text != "Long" || !call.ArgumentsChecked || len(call.Arguments) != len(tc.types) {
						t.Fatalf("Function classification or value association lost: %+v %+v", a, call)
					}
					for i, arg := range call.Arguments {
						if arg.SourceType != tc.types[i] || arg.Parameter.Span.Source() != p.Modules[target].Source {
							t.Fatalf("argument %d: %+v", i, arg)
						}
					}
				})
			}
		}
	}
}

func TestFunctionArgumentCountAndSubValue(t *testing.T) {
	for _, tc := range []struct{ parameters, args string }{
		{"ByVal value As Long", ""}, {"ByVal value As Long", "1, 2"},
		{"ByVal first As Long, ByVal second As Long", "1"}, {"ByVal first As Long, ByVal second As Long", "1, 2, 3"}, {"", "1"},
	} {
		t.Run("FL04-"+tc.parameters+tc.args, func(t *testing.T) {
			p := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate(" + tc.args + ")\n"), true}, functionModule(tc.parameters, ""))
			r := p.Modules[0].Result
			code := diagnostic.Code("compile.argument-count")
			if tc.parameters == "" {
				code = "compile.function-result-index"
			}
			if !slices.Equal(codes(r), []diagnostic.Code{code}) || len(r.Calls) != 1 || r.Calls[0].ArgumentsChecked || len(r.ValueAssignments) != 0 {
				t.Fatalf("count failure became a value: %+v", r)
			}
			v := r.Violations[0]
			assertFunctionSite(t, v.Span, p.Modules[0].Source, "Provider.Calculate("+tc.args+")", strings.Index(p.Modules[0].Source.Text(), "Provider.Calculate"))
			assertFunctionSite(t, v.Previous, p.Modules[1].Source, "Calculate", strings.Index(p.Modules[1].Source.Text(), "Calculate"))
		})
	}
	for _, visibility := range []string{"Public", "Private"} {
		p := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}, ModuleInput{"Provider", "Option Explicit\n" + visibility + " Sub Calculate()\nEnd Sub\n", true})
		r := p.Modules[0].Result
		if len(r.ValueAssignments) != 0 {
			t.Fatal("FL05 Sub produced value")
		}
		if visibility == "Public" {
			if !slices.Equal(codes(r), []diagnostic.Code{"compile.sub-value"}) || r.Violations[0].Previous.Source() != p.Modules[1].Source {
				t.Fatalf("FL05 missing Sub classification violation: %+v", r)
			}
		} else if len(r.Violations) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("FL05 private target inferred Sub error: %+v", r)
		}
	}
}

func TestFunctionUnsupportedSignaturesAndValues(t *testing.T) {
	for _, header := range []string{
		"Function Calculate()", "Function Calculate() As String", "Function Calculate&()", "Static Function Calculate() As Long",
		// Required ByRef count/association expectations are now BR01..BR05.
		"Function Calculate(Optional ByRef value As Long) As Long", "Function Calculate(Optional value As Long) As Long", "Function Calculate(Optional ByVal value As Long = 1 + 2) As Long",
		"Function Calculate(ByVal a As Long, ByVal b As Long, ByVal c As Long) As Long", "Function Calculate() As Long()", "Function Calculate() As New Long",
	} {
		t.Run("FL01-"+header, func(t *testing.T) {
			p := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}, ModuleInput{"Provider", "Option Explicit\n" + header + "\nEnd Function\n", true})
			if len(p.Modules[0].Result.ValueAssignments) != 0 || len(p.Modules[0].Result.Calls) != 0 || len(p.Modules[0].Result.Violations) != 0 || len(p.Modules[1].Result.Gaps) == 0 {
				t.Fatalf("unsupported signature became success/error: %+v", p)
			}
		})
	}
	for _, expression := range []string{"1 + 2", "(1)", "-1", "32768", ",1", "1,", "ByVal 1", "Other.Value", "Calculate()"} {
		t.Run("FL09-"+expression, func(t *testing.T) {
			p := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate(" + expression + ")\n"), true}, functionModule("ByVal value As Long", "Calculate = value\n"))
			r := p.Modules[0].Result
			if len(r.ValueAssignments) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
				t.Fatalf("unsupported argument became checked value/error: %+v", r)
			}
		})
	}
}

func TestFunctionResultUncertaintyAndCollisions(t *testing.T) {
	for _, statements := range []string{
		"Dim Calculate As Long\nCalculate = 1\n", "Calculate = value\nDim value As Long\n", "Calculate = absent\n",
		"Dim value As Long\nDim VALUE As Long\nCalculate = value\n", "Const value = 1\nCalculate = 1\n",
		"Calculate = 32768\n", "Calculate = 1 / 2\n", "Calculate = Calculate()\n", "Calculate = Calculate\n",
		"Dim value As String\nCalculate = value\n",
	} {
		t.Run("FL07/09-"+statements, func(t *testing.T) {
			r := checked(t, functionModule("", statements).Text)
			if len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 {
				t.Fatalf("uncertain result became a local assignment: %+v", r)
			}
		})
	}
	provider := functionModule("ByVal Calculate As Long", "Calculate = 1\n")
	p := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}, provider)
	if !slices.Equal(codes(p.Modules[1].Result), []diagnostic.Code{"compile.parameter-function-name"}) || len(p.Modules[1].Result.ValueAssignments) != 0 || len(p.Modules[0].Result.Violations) != 0 || len(p.Modules[0].Result.ValueAssignments) != 0 {
		t.Fatalf("FL06 parameter/function conflict: %+v", p)
	}
	v := p.Modules[1].Result.Violations[0]
	if v.Span == v.Previous || v.Previous.Source() != p.Modules[1].Source {
		t.Fatal("FL06 conflict positions merged")
	}
	for _, duplicate := range []string{"Sub cAlCuLaTe()\nEnd Sub\n", "Function cAlCuLaTe() As Long\nEnd Function\n"} {
		provider := functionModule("", "")
		provider.Text += duplicate
		p := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}, provider)
		if len(p.Modules[0].Result.Calls) != 0 || !slices.Equal(codes(p.Modules[1].Result), []diagnostic.Code{"compile.duplicate-sub"}) {
			t.Fatalf("FL06 duplicate procedure selected: %+v", p)
		}
	}
}

func TestFunctionSelfReferenceAndResultArgumentPending(t *testing.T) {
	for _, params := range []string{"", "ByVal amount As Long"} {
		text := "Option Explicit\nFunction Calculate(" + params + ") As Long\nDim value As Long\nvalue = Consumer.Calculate()\nEnd Function\n"
		p := withReferenceNames(t, nil, ModuleInput{"Consumer", text, true})
		r := p.Modules[0].Result
		if len(r.ValueAssignments) != 0 || len(r.Violations) != 0 || !slices.Contains(gapCodes(r), "compile.function-self-reference-unverified") || len(r.Calls) != 1 || r.Calls[0].ArgumentsChecked {
			t.Fatalf("FL09 self reference became invocation/count proof: %+v", r)
		}
	}
	// A conflicting explicit Dim cannot stand in for an implicit result as an
	// actual argument; result-as-argument evaluation is outside this slice.
	text := "Option Explicit\nFunction Calculate() As Long\nDim Calculate As Long\nCall Provider.Work(Calculate)\nEnd Function\n"
	p := withReferenceNames(t, nil, ModuleInput{"Consumer", text, true}, ModuleInput{"Provider", "Option Explicit\nSub Work(ByVal amount As Long)\nEnd Sub\n", true})
	r := p.Modules[0].Result
	if len(r.Calls) != 1 || r.Calls[0].ArgumentsChecked || !slices.Contains(gapCodes(r), "compile.call-arguments-unverified") {
		t.Fatalf("FL07 implicit result impersonated Dim argument: %+v", r)
	}
}

func TestFunctionProjectPrerequisites(t *testing.T) {
	provider := functionModule("", "Calculate = 1\n")
	for _, tc := range []struct {
		id                 string
		consumer, provider ModuleInput
	}{
		{"FL08-private-function", ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}, ModuleInput{"Provider", "Option Explicit\nPrivate Function Calculate() As Long\nCalculate = 1\nEnd Function\n", true}},
		{"FL08-caller-attributes", ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), false}, provider},
		{"FL08-target-attributes", ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}, ModuleInput{"Provider", provider.Text, false}},
		{"FL08-target-declarations", ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}, ModuleInput{"Provider", "Option Explicit\nPublic value As String\nFunction Calculate() As Long\nEnd Function\n", true}},
		{"FL08-target-recovery", ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}, ModuleInput{"Provider", "Option Explicit\nFunction Calculate( As Long\nEnd Function\n", true}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			p := withReferenceNames(t, nil, tc.consumer, tc.provider)
			r := p.Modules[0].Result
			if len(r.Calls) != 0 || len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 || len(r.Violations) != 0 {
				t.Fatalf("incomplete declaration/context promoted to success or invalidity: %+v", r)
			}
		})
	}
	// A callee body gap is independent from a known signature and return type.
	pendingBody := functionModule("", "Const value = 1\n")
	pending := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}, pendingBody)
	if len(pending.Modules[0].Result.ValueAssignments) != 1 || len(pending.Modules[1].Result.Gaps) == 0 {
		t.Fatal("known result type conflated with body coverage")
	}
	for _, consumer := range []string{
		body("Dim Provider As Long\nDim value As Long\nvalue = Provider.Calculate()\n"),
		"Option Explicit\nFunction Provider() As Long\nDim value As Long\nvalue = Provider.Calculate()\nEnd Function\n",
		body("Dim value As Long\nvalue = Provider.Calculate()\n") + "Sub Provider()\nEnd Sub\n",
		body("Const x = 1\nDim value As Long\nvalue = Provider.Calculate()\n"),
	} {
		p := withReferenceNames(t, nil, ModuleInput{"Consumer", consumer, true}, provider)
		r := p.Modules[0].Result
		if len(r.Calls) != 0 || len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 || len(r.Violations) != 0 {
			t.Fatalf("FL08 shadowing/gap ignored: %+v", r)
		}
	}
	consumer := ModuleInput{"Consumer", body("Dim value As Long\nvalue = Provider.Calculate()\n"), true}
	unknown := projectChecked(t, consumer, provider)
	if len(unknown.Modules[0].Result.Calls) != 0 || len(unknown.Modules[0].Result.Gaps) == 0 {
		t.Fatal("FL08 reference names inferred empty")
	}
	for _, refs := range [][]string{{"Provider"}, {"VBA", "vba"}, {"ExperimentProject"}} {
		p := withReferenceNames(t, refs, consumer, provider)
		if len(p.Modules[0].Result.Calls) != 0 || len(p.Modules[0].Result.Gaps) == 0 {
			t.Fatal("FL08 reference collision ignored")
		}
	}
	for _, target := range []string{"value", "absent"} {
		r := checked(t, body("Dim value As Long\n"+target+" = Provider.Calculate()\n"))
		if len(r.ValueAssignments) != 0 || !slices.Contains(gapCodes(r), "compile.call-project-unverified") {
			t.Fatalf("FL11 single entry guessed project target: %+v", r)
		}
	}
	for _, declarations := range []string{"", "Dim value As String\n", "Dim value As Long\nDim VALUE As Long\n"} {
		p := withReferenceNames(t, nil, ModuleInput{"Consumer", body(declarations + "value = Provider.Calculate()\n"), true}, provider)
		if len(p.Modules[0].Result.ValueAssignments) != 0 || len(p.Modules[0].Result.Gaps) == 0 {
			t.Fatal("FL09 unchecked target type accepted")
		}
	}
}

func assertFunctionSite(t *testing.T, span source.Span, snapshot source.Snapshot, text string, start int) {
	t.Helper()
	s, e := span.Bounds()
	if span.Source() != snapshot || s != start || e != s+len(text) || snapshot.Text()[s:e] != text {
		t.Fatalf("site mismatch: %q [%d,%d) want %q @%d", snapshot.Text()[s:e], s, e, text, start)
	}
}

func TestFunctionPositionsAndRepeatedChecks(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		consumer := strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Entry()\nDim value As Long\nvalue = Provider.Calculate(17)\nEnd Sub\n", "\n", nl)
		provider := functionModule("ByVal amount As Long", "' 結果😀\nCalculate = amount\n")
		provider.Text = strings.ReplaceAll(provider.Text, "\n", nl)
		p, err := NewProjectWithReferenceNames("ExperimentProject", []ModuleInput{{"Consumer", consumer, true}, provider}, []string{"VBA"})
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			r, err := CheckProject(p)
			if err != nil || len(r.Modules[0].Result.ValueAssignments) != 1 || len(r.Modules[1].Result.ValueAssignments) != 1 {
				t.Fatalf("FL10 recheck: %+v %v", r, err)
			}
			a := r.Modules[0].Result.ValueAssignments[0]
			call := a.Call
			assertFunctionSite(t, a.Target.Span, p.modules[0].source, "value", strings.Index(consumer, "value ="))
			assertFunctionSite(t, a.Declaration.Span, p.modules[0].source, "value", strings.Index(consumer, "value As"))
			assertFunctionSite(t, call.Span, p.modules[0].source, "Provider.Calculate(17)", strings.Index(consumer, "Provider.Calculate"))
			assertFunctionSite(t, call.Qualifier.Span, p.modules[0].source, "Provider", strings.Index(consumer, "Provider.Calculate"))
			assertFunctionSite(t, call.Member.Span, p.modules[0].source, "Calculate", strings.Index(consumer, "Calculate"))
			assertFunctionSite(t, call.Declaration.Span, p.modules[1].source, "Calculate", strings.Index(provider.Text, "Calculate"))
			assertFunctionSite(t, call.ReturnType.Span, p.modules[1].source, "Long", strings.LastIndex(provider.Text, "Long"))
			assertFunctionSite(t, call.Arguments[0].Parameter.Span, p.modules[1].source, "amount", strings.Index(provider.Text, "amount"))
			result := r.Modules[1].Result.ValueAssignments[0]
			assertFunctionSite(t, result.Declaration.Span, p.modules[1].source, "Calculate", strings.Index(provider.Text, "Calculate"))
			assertFunctionSite(t, result.Target.Span, p.modules[1].source, "Calculate", strings.LastIndex(provider.Text, "Calculate"))
			assertFunctionSite(t, result.SourceDeclaration.Span, p.modules[1].source, "amount", strings.Index(provider.Text, "amount"))
			a.Call.Declaration.Text = "mutated"
		}
	}
}
