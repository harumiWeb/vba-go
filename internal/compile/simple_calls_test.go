package compile

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// SF01..SF10 expectations precede implementation in the design record.
// Both entrances deliberately have UNKNOWN references, never an asserted empty set.
func simpleResults(t *testing.T, text string, attributes bool) []Result {
	t.Helper()
	r, err := Check(Input{ProjectName: "ExperimentProject", ModuleName: "Sample", Text: text, AttributesKnownEmpty: attributes})
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewProject("ExperimentProject", []ModuleInput{{"Sample", text, attributes}})
	if err != nil {
		t.Fatal(err)
	}
	results := []Result{r}
	for range 2 {
		project, err := CheckProject(p)
		if err != nil || project.ir.complete() || len(project.Gaps) != 2 {
			t.Fatalf("reference/project gaps lost: %+v %v", project, err)
		}
		results = append(results, project.Modules[0].Result)
	}
	return results
}

func simpleText(parameters, args, statements string) string {
	return "Option Explicit\nSub Main()\nDim x As Long\n" + statements + "x = Calculate(" + args + ")\nEnd Sub\nFunction Calculate(" + parameters + ") As Long\nCalculate = 1\nEnd Function\n"
}

func TestSimpleFunctionFilesAndIR(t *testing.T) {
	for _, file := range []string{"simple-function.bas", "simple-function-arity.bas"} {
		data, err := os.ReadFile("../cmd/compilecheck/testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, newline := range []string{"\n", "\r\n"} {
			text := strings.ReplaceAll("' 譌･譛ｬ隱橇沽\n"+strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", newline)
			for _, r := range simpleResults(t, text, true) {
				if len(r.Calls) != 1 || len(r.Gaps) != 0 || len(r.ir.procedures) != 2 {
					t.Fatalf("SF01/02 missing scoped facts: %+v", r)
				}
				call := r.Calls[0]
				if call.Qualifier.Text != "" || call.Qualifier.Span.HasLocation() || call.ReturnType.Text != "Long" {
					t.Fatalf("simple name acquired qualifier or lost type: %+v", call)
				}
				args := "10"
				if file == "simple-function-arity.bas" {
					args = "10, 20"
					if !slices.Equal(codes(r), []diagnostic.Code{"compile.argument-count"}) || len(r.ValueAssignments) != 1 || call.ArgumentsChecked || len(r.ir.procedures[0].operations) != 0 || len(r.ir.coverage.holes) != 1 {
						t.Fatalf("SF02 invalid call became IR success: %+v", r)
					}
					v := r.Violations[0]
					if v.Span != call.Span || v.Previous != call.Declaration.Span {
						t.Fatal("SF02 lost related declaration")
					}
				} else {
					if len(r.Violations) != 0 || len(r.ValueAssignments) != 2 || !call.ArgumentsChecked || !r.ir.coverage.complete() || len(r.ir.procedures[0].operations) != 1 {
						t.Fatalf("SF01 incomplete local evidence: %+v", r)
					}
					a := r.ir.procedures[0].operations[0].assignment
					if a == nil || a.value.call == nil || a.value.call.target != r.ir.procedures[1].id || a.value.call.result != r.ir.procedures[1].result || a.value.call.arguments[0].parameter.id != r.ir.procedures[1].parameters[0] || a.conversion != (letConversion{"Long", "Long"}) {
						t.Fatalf("SF09 missing declaration/result/parameter IDs: %+v", a)
					}
					requireBoundSymbol(t, r.ir, a.target.id, boundLocalRole, "x")
				}
				assertFunctionSite(t, call.Span, r.ir.source, "Calculate("+args+")", strings.Index(text, "Calculate("+args+")"))
				assertFunctionSite(t, call.Member.Span, r.ir.source, "Calculate", strings.Index(text, "Calculate("))
				assertFunctionSite(t, call.Declaration.Span, r.ir.source, "Calculate", strings.Index(text, "Function Calculate")+len("Function "))
				assertFunctionSite(t, call.ReturnType.Span, r.ir.source, "Long", strings.Index(text, ") As Long")+len(") As "))
				result := r.ir.procedures[1].operations[0].assignment
				if result == nil || result.target.id != r.ir.procedures[1].result || result.value.binary == nil || arithmeticShape(result.value) != "(a*10)" || result.value.binary.left.declaration != r.ir.procedures[1].parameters[0] {
					t.Fatal("SF01/02 callee body/result evidence lost")
				}
				assertFunctionSite(t, result.target.site.Span, r.ir.source, "Calculate", strings.Index(text, "Calculate ="))
			}
		}
	}
}

func TestSimpleFunctionSignaturesAndNamedOrder(t *testing.T) {
	for _, tc := range []struct {
		parameters, args string
		formals, types   []string
	}{
		{"", "", nil, nil},
		{"ByVal a As Long", "10", []string{"a"}, []string{"Integer"}},
		{"ByVal a As Long", "a:=x", []string{"a"}, []string{"Long"}},
		{"ByVal a As Long, ByVal b As Long", "10, x", []string{"a", "b"}, []string{"Integer", "Long"}},
		{"ByVal a As Long, ByVal b As Long", "b:=incoming, A:=10", []string{"b", "a"}, []string{"Long", "Integer"}},
		{"ByVal a As Long, ByVal b As Long", "x, b:=10", []string{"a", "b"}, []string{"Long", "Integer"}},
	} {
		for _, visibility := range []string{"", "Public ", "Private "} {
			for _, reverse := range []bool{false, true} {
				text := simpleText(tc.parameters, tc.args, "")
				text = strings.Replace(text, "Sub Main()", "Sub Main(ByVal incoming As Long)", 1)
				text = strings.Replace(text, "x = Calculate(", "x = cAlCuLaTe(", 1)
				text = strings.Replace(text, "Function Calculate(", visibility+"Function Calculate(", 1)
				if reverse {
					parts := strings.SplitN(text, "\n"+visibility+"Function", 2)
					text = "Option Explicit\n" + visibility + "Function" + parts[1] + strings.TrimPrefix(parts[0], "Option Explicit\n") + "\n"
				}
				for _, r := range simpleResults(t, text, true) {
					if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.Calls) != 1 || !r.Calls[0].ArgumentsChecked || !r.ir.coverage.complete() {
						t.Fatalf("SF03 %s/%s: %+v", tc.parameters, tc.args, r)
					}
					for i, argument := range r.Calls[0].Arguments {
						if argument.Parameter.Text != tc.formals[i] || argument.SourceType != tc.types[i] || argument.Expression.Span.Source() != r.ir.source {
							t.Fatalf("SF03 source/formal order: %+v", argument)
						}
					}
					caller := 0
					if reverse {
						caller = 1
					}
					bound := r.ir.procedures[caller].operations[0].assignment.value.call
					for i, argument := range bound.arguments {
						if argument.parameter.site.Text != tc.formals[i] || argument.value.typ != tc.types[i] {
							t.Fatal("SF09 bound argument evaluation/formal order changed")
						}
					}
				}
			}
		}
	}
}

func TestSimpleFunctionLookupPending(t *testing.T) {
	base := simpleText("ByVal a As Long", "10, 20", "")
	for _, tc := range []struct {
		name, text string
		attributes bool
		duplicate  bool
	}{
		{"local", simpleText("ByVal a As Long", "10, 20", "Dim Calculate As Long\n"), true, false},
		{"later-local", strings.Replace(base, "End Sub", "Dim Calculate As Long\nEnd Sub", 1), true, false},
		{"parameter", strings.Replace(base, "Sub Main()", "Sub Main(ByVal Calculate As Long)", 1), true, false},
		{"result", "Option Explicit\nFunction Calculate(ByVal a As Long) As Long\nDim x As Long\nx = Calculate(10, 20)\nEnd Function\n", true, false},
		{"array", simpleText("ByVal a As Long", "10, 20", "Dim Calculate(2) As Long\n"), true, false},
		{"object", simpleText("ByVal a As Long", "10, 20", "Dim Calculate As Object\n"), true, false},
		{"unknown-local", simpleText("ByVal a As Long", "10, 20", "Const other = 1\n"), true, false},
		{"unknown-module", base + "Public other As Long\n", true, false},
		{"recovery", base + "Function Broken( As Long\n", true, false},
		{"implicit", strings.TrimPrefix(base, "Option Explicit\n"), true, false},
		{"attributes", base, false, false},
		{"duplicate", base + "Function cAlCuLaTe() As Long\nEnd Function\n", true, true},
		{"duplicate-with-gap", base + "Function cAlCuLaTe() As Long\nEnd Function\nPublic unknown As Object\n", true, true},
		{"unknown-signature", strings.Replace(base, "ByVal a", "Optional a", 1), true, false},
		{"absent", strings.Replace(base, "Function Calculate(", "Function Other(", 1), true, false},
		{"sub-value", strings.Replace(strings.Replace(base, "Function Calculate(ByVal a As Long) As Long\nCalculate = 1", "Sub Calculate(ByVal a As Long)", 1), "End Function", "End Sub", 1), true, false},
		{"left-exception", strings.ReplaceAll(simpleText("", "10, 20", ""), "Calculate", "Left"), true, false},
		{"left-unknown-exception", strings.ReplaceAll(simpleText("", "10 + 20, 30", ""), "Calculate", "Left"), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, r := range simpleResults(t, tc.text, tc.attributes) {
				if len(r.Calls) != 0 || !slices.Contains(gapCodes(r), "compile.call-lookup-unverified") || r.ir.coverage.complete() {
					t.Fatalf("SF04/05/06 lookup uncertainty became a call: %+v", r)
				}
				want := []diagnostic.Code(nil)
				if tc.duplicate {
					want = []diagnostic.Code{"compile.duplicate-sub"}
				}
				if !slices.Equal(codes(r), want) {
					t.Fatalf("independent duplicates lost or false error: %+v", r.Violations)
				}
				for _, a := range r.ValueAssignments {
					if a.Call != nil {
						t.Fatal("pending call produced assignment")
					}
				}
			}
		})
	}
	// A later project tier cannot supply a same-module candidate, even if its
	// name happens to match. Keep unknown references visible.
	p := projectChecked(t, ModuleInput{"Caller", "Option Explicit\nSub Main()\nDim x As Long\nx = Calculate(10, 20)\nEnd Sub\n", true}, functionModule("ByVal a As Long", ""))
	if len(p.Modules[0].Result.Calls) != 0 || len(p.Modules[0].Result.Violations) != 0 || len(p.Modules[0].Result.Gaps) == 0 {
		t.Fatal("SF06 searched a later tier without complete context")
	}
}

func TestSimpleFunctionArgumentsAndPartialEvidence(t *testing.T) {
	for _, tc := range []struct{ parameters, args, code string }{
		{"ByVal a As Long", "", "compile.argument-count"},
		{"ByVal a As Long, ByVal b As Long", "10", "compile.argument-count"},
		{"ByVal a As Long", "wrong:=10", "compile.argument-name"},
		{"ByVal a As Long", "10, a:=20", "compile.argument-duplicate"},
		{"ByVal a As Long, ByVal b As Long", "a:=10, 20", "compile.argument-order"},
		{"", "10", "compile.function-result-index"},
		{"", "10, 20", "compile.function-result-index"},
	} {
		for _, r := range simpleResults(t, simpleText(tc.parameters, tc.args, ""), true) {
			if !slices.Equal(codes(r), []diagnostic.Code{diagnostic.Code(tc.code)}) || len(r.Calls) != 1 || r.Calls[0].ArgumentsChecked || len(r.ValueAssignments) != 1 || len(r.ir.procedures[0].operations) != 0 || len(r.ir.coverage.holes) != 1 {
				t.Fatalf("SF07/08 argument violation became checked operation: %+v", r)
			}
		}
	}
	for _, args := range []string{"32768", "-1", "missing", "ByVal 10", "10 / 2", ",10", "10,"} {
		for _, r := range simpleResults(t, simpleText("ByVal a As Long", args, ""), true) {
			if len(r.Calls) != 1 || r.Calls[0].ArgumentsChecked || len(r.Gaps) == 0 || len(r.Violations) != 0 || len(r.ir.procedures[0].operations) != 0 {
				t.Fatalf("SF08 unknown argument became error/success: %+v", r)
			}
		}
	}
	// An unsupported destination leaves the already checked RHS as a fact,
	// without promoting it into an assignment operation.
	for _, destination := range []string{"missing", "incoming"} {
		text := strings.Replace(simpleText("ByVal a As Long", "10", ""), "Sub Main()", "Sub Main(ByVal incoming As Long)", 1)
		text = strings.Replace(text, "x = Calculate", destination+" = Calculate", 1)
		for _, r := range simpleResults(t, text, true) {
			if len(r.Calls) != 1 || !r.Calls[0].ArgumentsChecked || len(r.ValueAssignments) != 1 || len(r.Gaps) == 0 || len(r.Violations) != 0 || len(r.ir.procedures[0].operations) != 0 {
				t.Fatalf("SF08 pending target became assignment: %+v", r)
			}
		}
	}
}

func TestSimpleFunctionCoverageBoundaries(t *testing.T) {
	// SF04/05: selected branches contribute declarations; inactive ones do not.
	base := simpleText("ByVal a As Long", "10", "")
	for _, extra := range []string{
		"#If False Then\nFunction Calculate() As Long\nEnd Function\n#End If\n",
		"Sub Other()\nDim Calculate As Long\nEnd Sub\n",
	} {
		for _, r := range simpleResults(t, base+extra, true) {
			if len(r.Calls) != 1 || !r.Calls[0].ArgumentsChecked || len(r.Gaps) != 0 || len(r.Violations) != 0 {
				t.Fatalf("unrelated/inactive declaration contaminated earlier tiers: %+v", r)
			}
		}
	}
	for _, extra := range []string{
		"#If Unknown Then\nPublic Calculate As Object\n#End If\n",
		"#If True Then\nPublic Calculate As Object\n#End If\n",
		"Function Calculate(ByVal a As String) As Long\nEnd Function\n",
	} {
		for _, r := range simpleResults(t, base+extra, true) {
			if len(r.Calls) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
				t.Fatalf("unsupported declaration treated as absent: %+v", r)
			}
		}
	}
	// A missing callee body check remains a gap, independently of its known
	// module declaration/signature. Do not erase either the call or the gap.
	for _, r := range simpleResults(t, strings.Replace(base, "Calculate = 1", "Const unhandled = 1", 1), true) {
		if len(r.Calls) != 1 || !r.Calls[0].ArgumentsChecked || len(r.ValueAssignments) != 1 || len(r.Gaps) == 0 || r.ir.coverage.complete() {
			t.Fatalf("callee declaration/body completeness conflated: %+v", r)
		}
	}
	// BR07 extends SF10: the exact conceptual ByRef signature proves arity,
	// while the call and y target remain pending; BRB04 checks the body independently.
	concept := "Option Explicit\nSub Main()\nDim x As Long\nx = Calculate(10, 20)\ny = x * 2\nEnd Sub\nFunction Calculate(a As Long) As Long\nCalculate = a * 10\nEnd Function\n"
	for _, r := range simpleResults(t, concept, true) {
		if len(r.Calls) != 1 || !slices.Equal(codes(r), []diagnostic.Code{"compile.argument-count"}) || r.Calls[0].ArgumentsChecked || slices.Contains(gapCodes(r), "compile.byref-parameter-unverified") || !slices.Contains(gapCodes(r), "compile.value-assignment-unverified") || len(r.ValueAssignments) != 1 || !r.ValueAssignments[0].FunctionResult {
			t.Fatalf("BR07/SF10 conceptual arity/body/target distinction lost: %+v", r)
		}
	}
	// Later project/reference identities cannot displace an earlier module-tier
	// match. Unknown content in another module is independent as well.
	p, err := NewProjectWithReferenceNames("ExperimentProject", []ModuleInput{{"Sample", base, true}, {"Other", "Public unknown As Object\n", false}}, []string{"Calculate"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckProject(p)
	if err != nil || len(r.Modules[0].Result.Calls) != 1 || len(r.Modules[0].Result.Gaps) != 0 || len(r.Modules[1].Result.Gaps) == 0 || r.ir.complete() {
		t.Fatalf("lower tier/reference uncertainty displaced a selected module Function: %+v %v", r, err)
	}
}
