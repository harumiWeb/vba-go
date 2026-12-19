package compile

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// BRA01/02/06/07: specified static bindings, never runtime alias observations.
func TestByRefArgumentLocations(t *testing.T) {
	for _, mode := range []string{"", "ByRef "} {
		for _, eol := range []string{"\n", "\r\n"} {
			text := strings.ReplaceAll(simpleText(mode+"a As Long", "a:=vAlUe", "' 日本語😀\nDim value As Long\n"), "\n", eol)
			for _, r := range simpleResults(t, text, true) {
				if len(r.ir.byrefArguments) != 1 {
					t.Fatalf("BRA01 missing static argument location: %+v", r.ir.byrefArguments)
				}
				b := r.ir.byrefArguments[0]
				c := r.Calls[0]
				if b.call != c.Span || b.association.actual.Value.Span != c.associations[0].actual.Value.Span || b.association.parameter.Name.Span != c.associations[0].parameter.Name.Span || b.passingMode != syntax.ByRef || b.actual.typ != "Long" || b.parameter.typ != "Long" {
					t.Fatalf("BRA01 lost mapping/type/mode: %+v", b)
				}
				requireBoundSymbol(t, r.ir, b.actual.id, boundLocalRole, "value")
				formal := requireBoundSymbol(t, r.ir, b.parameter.id, boundParameterRole, "a")
				if formal.passingMode != syntax.ByRef || formal.passing.Text != strings.TrimSpace(mode) || b.parameter.id != r.ir.procedures[1].parameters[0] {
					t.Fatal("BRA01 implicit/explicit ByRef identity lost")
				}
				assertFunctionSite(t, b.actual.site.Span, r.ir.source, "vAlUe", strings.Index(text, "vAlUe"))
				assertFunctionSite(t, b.actual.id.declaration, r.ir.source, "value", strings.Index(text, "value"))
				assertFunctionSite(t, b.parameter.site.Span, r.ir.source, "a", strings.Index(text, mode+"a As Long")+len(mode))
				if c.ArgumentsChecked || len(c.Arguments) != 0 || len(r.ValueAssignments) != 1 || len(r.ir.procedures[0].operations) != 0 || len(r.ir.coverage.holes) != 1 || r.ir.coverage.complete() {
					t.Fatalf("BRA06 static location became executable call/value: %+v", r)
				}
			}
		}
	}
}

func TestByRefArgumentQualifiedAndNamed(t *testing.T) {
	for _, kind := range []string{"Sub", "Function"} {
		for _, mode := range []string{"", "ByRef "} {
			for _, args := range []string{"x, y", "b:=y, a:=x", "b:=x, a:=x"} {
				consumer := body("' 日本語😀\nDim x As Long\nDim y As Long\nCall Provider.Work(" + args + ")\n")
				provider := "Option Explicit\n" + kind + " Work(" + mode + "a As Long, ByRef b As Long)"
				if kind == "Function" {
					provider += " As Long"
				}
				provider += "\nEnd " + kind + "\n"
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
					if len(r.Violations) != 0 || len(r.ir.byrefArguments) != 2 || len(r.ir.procedures[0].operations) != 1 || r.ir.procedures[0].operations[0].call == nil {
						t.Fatalf("BRA02/03 missing qualified partial bindings: %+v", r)
					}
					if kind == "Sub" && (len(r.ir.coverage.holes) != 0 || !r.ir.coverage.complete() || len(r.ir.execution.unavailable) != 1) {
						t.Fatalf("BRA02/03 static Sub association mixed with execution support: complete=%v holes=%d unavailable=%d callStatic=%v", r.ir.coverage.complete(), len(r.ir.coverage.holes), len(r.ir.execution.unavailable), r.Calls[0].byrefStaticComplete)
					}
					if kind == "Function" && r.ir.coverage.complete() {
						t.Fatal("Function value call became statically complete without value-assignment checks")
					}
					for i, b := range r.ir.byrefArguments {
						association := r.Calls[0].associations[i]
						if b.actual.site != association.actual.Value || b.parameter.site != association.parameter.Name || b.parameter.id.declaration.Source() != p.Modules[1].Source || b.actual.id.declaration.Source() != p.Modules[0].Source {
							t.Fatal("BRA02/03 source/formal order or snapshot ownership lost")
						}
						formal := i
						if strings.HasPrefix(args, "b:=") {
							formal = 1 - i
						}
						if b.parameter.id != p.Modules[1].Result.ir.procedures[0].parameters[formal] {
							t.Fatal("BRA03 argument was associated by source position instead of formal identity")
						}
					}
				}
			}
		}
	}
	// Qualified Function values use the same binder, with no value-assignment promotion.
	project, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{
		{"Consumer", body("Dim value As Long\nDim result As Long\nresult = Provider.Work(value)\n"), true},
		{"Provider", "Option Explicit\nFunction Work(ByRef amount As Long) As Long\nWork = amount\nEnd Function\n", true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := CheckProject(project)
	if err != nil {
		t.Fatal(err)
	}
	r := p.Modules[0].Result
	if len(r.ir.byrefArguments) != 1 || len(r.Violations) != 0 || len(r.ValueAssignments) != 0 || len(r.ir.procedures[0].operations) != 0 {
		t.Fatalf("BRA02 qualified Function static binding became value operation: %+v", r)
	}
}

func TestByRefArgumentPendingBoundaries(t *testing.T) {
	for _, tc := range []struct{ params, args, statements string }{
		{"a As Long", "x", "Dim x As String\n"},
		{"a As Long", "x", "Dim x As Boolean\n"},
		{"a As Long", "(x)", ""}, {"a As Long", "((x))", ""},
		{"a As Long", "1", ""}, {"a As Long", "Other.Value", ""},
		{"a As Long", "x + 0", ""}, {"a As Long", "missing", ""},
		{"a As Long", "value", "Dim value As Long\nDim VALUE As Long\n"},
		{"a As Long", "x", "Const hidden = 1\n"},
		{"a As Long", "x, x", ""}, {"a As Long", "a:=x, a:=x", ""},
		{"ByRef a As UnknownType", "x", ""},
		{"Optional ByRef a As Long", "x", ""},
		{"ByVal a As Long", "x", ""},
		{"Optional ByVal a As Long = 1", "x", ""},
		{"ParamArray a() As Variant", "x", ""},
	} {
		text := simpleText(tc.params, tc.args, tc.statements)
		if tc.statements != "" && strings.HasPrefix(tc.statements, "Dim x As") {
			text = strings.Replace(text, "Dim x As Long\n", "", 1)
		}
		for _, r := range simpleResults(t, text, true) {
			if len(r.ir.byrefArguments) != 0 {
				t.Fatalf("BRA04/05 unsupported argument became static Long location: %s: %+v", text, r.ir.byrefArguments)
			}
		}
	}
	for _, text := range []string{
		simpleText("a As Long", "value", "") + "\n", // no local
		strings.Replace(simpleText("a As Long", "value", ""), "End Sub", "Dim value As Long\nEnd Sub", 1),
		strings.Replace(simpleText("a As Long", "x", ""), "Sub Main()\nDim x As Long", "Sub Main(ByRef x As Long)", 1),
		strings.Replace(simpleText("a As Long", "x", ""), "Sub Main()\nDim x As Long", "Sub Main(ByVal x As Long)", 1),
		simpleText("a As Long", "x", "Dim X As Long\n"),
		simpleText("a As Long", "x", "") + "Function Broken( As Long\n",
		simpleText("a As Long, a As Long", "x, x", ""),
	} {
		for _, r := range simpleResults(t, text, true) {
			if len(r.ir.byrefArguments) != 0 {
				t.Fatalf("BRA04 incomplete namespace/forwarding became static location: %s", text)
			}
		}
	}
	unknown := projectChecked(t,
		ModuleInput{"Consumer", body("Dim value As Long\nCall Provider.Work(value)\n"), true},
		ModuleInput{"Provider", "Option Explicit\nSub Work(a As Long)\nEnd Sub\n", true})
	if len(unknown.Modules[0].Result.ir.byrefArguments) != 0 {
		t.Fatal("BRA04 unknown references became a qualified argument binding")
	}
	// Existing ByVal argument values remain absent in mixed-mode calls.
	for _, r := range simpleResults(t, simpleText("ByVal a As Long, ByRef b As Long", "b:=x, a:=1", ""), true) {
		if len(r.ir.byrefArguments) != 1 || r.ir.byrefArguments[0].parameter.site.Text != "b" || r.Calls[0].ArgumentsChecked || len(r.Calls[0].Arguments) != 0 {
			t.Fatal("BRA03/06 mixed-mode static evidence changed existing value checks")
		}
	}
}
