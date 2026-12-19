package compile

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// QV expectations are specified before implementation in the dedicated design
// record. These checks are not Microsoft VBA observations.
func TestQualifiedModuleLongFilesAndIR(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile("../cmd/compilecheck/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	for _, nl := range []string{"\n", "\r\n"} {
		consumer := strings.ReplaceAll(read("qualified-long-consumer.bas"), "\n", nl)
		provider := strings.ReplaceAll(read("qualified-long-provider.bas"), "\n", nl)
		for _, reverse := range []bool{false, true} {
			modules := []ModuleInput{{"Consumer", consumer, true}, {"Provider", provider, true}}
			caller, target := 0, 1
			if reverse {
				slices.Reverse(modules)
				caller, target = 1, 0
			}
			p, err := NewProjectWithReferenceNames("ExperimentProject", modules, []string{"VBA"})
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				r, err := CheckProject(p)
				if err != nil {
					t.Fatal(err)
				}
				c := r.Modules[caller].Result
				if len(r.Gaps) != 2 || len(r.Violations) != 0 || len(c.Gaps) != 0 || len(c.Violations) != 0 || len(c.ValueAssignments) != 6 || len(c.Calls) != 2 || !c.ir.coverage.complete() || r.ir.complete() {
					t.Fatalf("QV01/02/09/10: %+v", r)
				}
				ops := c.ir.procedures[0].operations
				if len(ops) != 7 {
					t.Fatalf("ordered ops = %d", len(ops))
				}
				id := ops[0].assignment.target.id
				requireBoundSymbol(t, c.ir, id, boundModuleVariableRole, "total")
				assertFunctionSite(t, id.declaration, r.Modules[target].Source, "total", strings.Index(provider, "total As Long"))
				assertFunctionSite(t, ops[0].assignment.target.site.Span, r.Modules[caller].Source, "pRoViDeR.ToTaL", strings.Index(consumer, "pRoViDeR.ToTaL"))
				if ops[0].assignment.value.typ != "Integer" || ops[0].assignment.conversion != (letConversion{"Integer", "Long"}) || ops[1].assignment.value.declaration != id || ops[2].assignment.target.id != id || ops[2].assignment.value.binary.left.declaration != id || ops[3].assignment.value.binary.left.declaration != id || ops[4].branch.condition.binary.left.declaration != id || ops[4].branch.then[0].assignment.target.id != id || ops[5].loop.start.value.declaration != id || ops[5].loop.body[0].assignment.target.id != id {
					t.Fatal("qualified read/write/control lost static types or shared declaration identity")
				}
				assertFunctionSite(t, ops[1].assignment.value.site.Span, r.Modules[caller].Source, "Provider.total", strings.Index(consumer, "Provider.total"))
				if !c.Calls[0].ArgumentsChecked || !c.Calls[1].ArgumentsChecked || ops[2].assignment.value.binary.right.group.binary.left.declaration != ops[1].assignment.target.id {
					t.Fatal("existing calls/grouped arithmetic lost checked facts")
				}
			}
		}
	}
}

func TestQualifiedModuleLongNamespace(t *testing.T) {
	provider := ModuleInput{"Provider", "Option Explicit\nPublic total As Long\n", true}
	for _, tc := range []struct {
		name, before, statements, after string
		count                           int
	}{
		{"normal", "", "Provider.total = 1\n", "", 1},
		{"preceding-local", "", "Dim Provider As Long\nProvider.total = 1\n", "", 0},
		{"later-local", "", "Provider.total = 1\nDim Provider As Long\n", "", 1},
		{"module-variable", "Private Provider As Long\n", "Provider.total = 1\n", "", 0},
		{"module-procedure", "", "Provider.total = 1\n", "Sub Provider()\nEnd Sub\n", 0},
		{"unknown-local", "", "Const unknown = 1\nProvider.total = 1\n", "", 0},
		{"unqualified", "", "total = 1\n", "", 0},
		{"unknown-member", "", "Provider.missing = 1\n", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "Option Explicit\n" + tc.before + "Sub Entry()\n" + tc.statements + "End Sub\n" + tc.after
			r := withReferenceNames(t, nil, ModuleInput{"Consumer", text, true}, provider).Modules[0].Result
			if len(r.ValueAssignments) != tc.count || len(r.Violations) != 0 || tc.count == 0 && len(r.Gaps) == 0 {
				t.Fatalf("QV04/08: %+v", r)
			}
		})
	}
	for _, header := range []string{"Sub Entry(ByVal Provider As Long)", "Sub Entry(Provider As Long)", "Function Provider() As Long"} {
		end := "End Sub\n"
		if strings.HasPrefix(header, "Function") {
			end = "End Function\n"
		}
		r := withReferenceNames(t, nil, ModuleInput{"Consumer", "Option Explicit\n" + header + "\nProvider.total = 1\nDim x As Long\nx = Provider.total\n" + end, true}, provider).Modules[0].Result
		if len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 || len(r.Violations) != 0 {
			t.Fatalf("QV04 parameter/result: %+v", r)
		}
	}
}

func TestQualifiedModuleLongIncompleteEvidence(t *testing.T) {
	consumer := ModuleInput{"Consumer", body("Dim x As Long\nProvider.total = 1\nx = Provider.total\n"), true}
	provider := ModuleInput{"Provider", "Option Explicit\nPublic total As Long\n", true}
	unknown := projectChecked(t, consumer, provider).Modules[0].Result
	if len(unknown.ValueAssignments) != 0 || len(unknown.Gaps) == 0 {
		t.Fatal("QV05 unknown reference names became empty")
	}
	for _, names := range [][]string{{"Provider"}, {"VBA", "vba"}, {"ExperimentProject"}, {"日本語"}, {"Consumer"}} {
		r := withReferenceNames(t, names, consumer, provider).Modules[0].Result
		if len(r.ValueAssignments) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("QV05 %v: %+v", names, r)
		}
	}
	for _, declaration := range []string{
		"Private total As Long", "Dim total As Long", "Public total As Long\nPublic TOTAL As Long",
		"Public total As Long\nSub TOTAL()\nEnd Sub", "Public total As Long\nPrivate other As String",
		"Public total As Long\nOption Private Module", "Public total As Long, other As Long",
		"Public total() As Long", "Public total&", "Static total As Long", "Public total As Long\nPrivate other As",
	} {
		r := withReferenceNames(t, nil, consumer, ModuleInput{"Provider", "Option Explicit\n" + declaration + "\n", true})
		c := r.Modules[0].Result
		if len(c.ValueAssignments) != 0 || len(c.Violations) != 0 || len(c.Gaps) == 0 {
			t.Fatalf("QV06/07 %q: %+v", declaration, r)
		}
		if strings.Contains(declaration, "TOTAL") && len(r.Modules[1].Result.Violations) != 1 {
			t.Fatal("known duplicate member violation lost")
		}
	}
	for _, modules := range [][]ModuleInput{
		{consumer, {"Provider", provider.Text, false}},
		{{"Consumer", consumer.Text, false}, provider},
		{consumer, provider, {"pRoViDeR", provider.Text, true}},
	} {
		r := withReferenceNames(t, nil, modules...)
		if len(r.Modules[0].Result.ValueAssignments) != 0 || len(r.Modules[0].Result.Gaps) == 0 {
			t.Fatalf("QV05/07 attributes/duplicate: %+v", r)
		}
	}
}

func TestQualifiedModuleLongSameModuleAndUnrelated(t *testing.T) {
	for _, modifier := range []string{"Public", "Private", "Dim"} {
		text := "Option Explicit\n" + modifier + " total As Long\nSub Work()\ntotal = 1\nDim total As Long\ntotal = 2\nEnd Sub\n"
		for _, r := range simpleResults(t, text, true) {
			if len(r.Assignments) != 2 || len(r.Gaps) != 0 || len(r.Violations) != 0 {
				t.Fatalf("QV03: %+v", r)
			}
			requireBoundSymbol(t, r.ir, r.ir.procedures[0].operations[0].assignment.target.id, boundModuleVariableRole, "total")
			requireBoundSymbol(t, r.ir, r.ir.procedures[0].operations[1].assignment.target.id, boundLocalRole, "total")
		}
		r := withReferenceNames(t, nil, ModuleInput{"Provider", "Option Explicit\n" + modifier + " total As Long\nSub Work()\nProvider.total = 1\nEnd Sub\n", true})
		if len(r.Modules[0].Result.ValueAssignments) != 1 {
			t.Fatalf("QV03 same module qualified %s: %+v", modifier, r)
		}
	}
	// Same-named Public members elsewhere and unrelated incomplete declarations
	// do not join the explicitly selected module's member namespace.
	r := withReferenceNames(t, nil,
		ModuleInput{"Consumer", body("Dim x As Long\nx = Provider.total\nProvider.total = Provider.Value(1)\nCall Provider.Work\n"), true},
		ModuleInput{"Provider", "Option Explicit\nPublic total As Long\nSub Work()\nEnd Sub\nFunction Value(ByVal n As Long) As Long\nValue = n\nEnd Function\n", true},
		ModuleInput{"Other", "Option Explicit\nPublic total As Long\nConst unknown = 1\n", true})
	c := r.Modules[0].Result
	if len(c.ValueAssignments) != 2 || len(c.Calls) != 2 || len(c.Gaps) != 0 || len(c.Violations) != 0 || len(r.Modules[2].Result.Gaps) == 0 {
		t.Fatalf("QV09: %+v", r)
	}
	if c.ValueAssignments[1].Declaration.Span.Source() != r.Modules[1].Source || c.ir.procedures[0].operations[1].assignment.target.id.role != boundModuleVariableRole {
		t.Fatal("call target storage identity lost")
	}
}

func TestQualifiedModuleLongNamesAndPendingConversion(t *testing.T) {
	// 5.2.3.1 explicitly permits a Public variable to share a module/project
	// name when its external references are module qualified.
	for _, name := range []string{"Provider", "ExperimentProject"} {
		r := withReferenceNames(t, nil,
			ModuleInput{"Consumer", body("Provider." + name + " = 1\nDim x As Long\nx = Provider." + name + "\n"), true},
			ModuleInput{"Provider", "Option Explicit\nPublic " + name + " As Long\n", true})
		if c := r.Modules[0].Result; len(c.ValueAssignments) != 2 || len(c.Gaps) != 0 || len(c.Violations) != 0 {
			t.Fatalf("QV01 module-qualified shared name: %+v", c)
		}
	}
	r := withReferenceNames(t, nil,
		ModuleInput{"Consumer", body("If Provider.total Then\nProvider.total = 1\nEnd If\n"), true},
		ModuleInput{"Provider", "Option Explicit\nPublic total As Long\n", true})
	c := r.Modules[0].Result
	if len(c.Violations) != 0 || !slices.Contains(gapCodes(c), "compile.if-condition-unverified") || c.ir.coverage.complete() {
		t.Fatalf("QV10 Long Boolean conversion was invented: %+v", c)
	}
	b := c.ir.procedures[0].operations[0].branch
	if b.condition.typ != "Long" || b.condition.declaration.role != boundModuleVariableRole || b.conversion != nil || len(b.then) != 1 {
		t.Fatal("pending Boolean conversion erased known Long binding/body")
	}
}
