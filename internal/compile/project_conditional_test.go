package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// PC01..09 expectations precede implementation in
// docs/design/m1-project-conditional-expectations.md; no Microsoft observations.
func conditionalProject(t *testing.T, constants []conditionalConstant, modules ...ModuleInput) *Project {
	t.Helper()
	p, err := NewProject("ExperimentProject", modules)
	if err != nil {
		t.Fatal(err)
	}
	return withConditionalConstants(p, constants)
}

func checkConditionalProject(t *testing.T, p *Project) ProjectResult {
	t.Helper()
	r, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	if r.ir == nil || r.ir.complete() || len(r.Gaps) != 2 {
		t.Fatalf("PC09 project-wide gaps disappeared: %+v", r)
	}
	return r
}

func TestProjectConditionalBooleanSelection(t *testing.T) {
	for _, value := range []bool{true, false} {
		for _, newline := range []string{"\n", "\r\n"} {
			text := strings.ReplaceAll(body("' 日本語 😀\n#If fEaTuRe Then\nDim chosen As Long\nchosen = 1\n#Else\nDim chosen As Long\nchosen = 2\n#End If\n"), "\n", newline)
			input := []conditionalConstant{{"FEATURE", new(value), conditionalOriginProject, true}}
			p := conditionalProject(t, input, ModuleInput{"ModuleOne", text, true})
			// PC09: neither caller-owned values nor the provider slice stay live.
			*input[0].value = !value
			input[0].name = "Other"
			for range 2 {
				r := checkConditionalProject(t, p)
				c := r.Modules[0].Result
				want := int16(2)
				start := strings.LastIndex(text, "Dim chosen") + len("Dim ")
				if value {
					want = 1
					start = strings.Index(text, "Dim chosen") + len("Dim ")
				}
				if len(c.Assignments) != 1 || c.Assignments[0].Integer != want || !c.ir.coverage.complete() || len(c.ir.procedures) != 1 || len(c.ir.procedures[0].operations) != 1 {
					t.Fatalf("PC01/09 selection: %+v", c)
				}
				a := c.Assignments[0]
				actual, _ := a.Declaration.Span.Bounds()
				if actual != start || a.Span.Source() != r.Modules[0].Source || r.Modules[0].Source.Text() != text {
					t.Fatalf("PC01/09 position: %+v", a)
				}
				assertLabelAtom(t, a.Declaration, r.Modules[0].Source)
				assertLabelAtom(t, a.Literal, r.Modules[0].Source)
				if op := c.ir.procedures[0].operations[0]; op.assignment == nil || op.assignment.integer.Integer != want || op.assignment.target.id.declaration != a.Declaration.Span {
					t.Fatalf("PC01 IR: %+v", op)
				}
			}
		}
	}
}

func TestProjectConditionalUnknownProviders(t *testing.T) {
	text := body("#If Feature Then\nDim x As Long\nx = 1\n#Else\nDim x As Long\nx = 2\n#End If\n")
	for _, constants := range [][]conditionalConstant{
		nil,
		{{"Other", new(true), conditionalOriginProject, true}},
		{{"Feature", nil, conditionalOriginProject, true}},
		{{"Feature", new(true), conditionalOriginProject, false}},
		{{"Feature", new(true), conditionalOriginUnknown, true}},
		{{"Feature", new(true), conditionalOriginBuiltin, true}},
		{{"Feature", new(true), conditionalOriginHost, true}},
		{{"Feature", new(true), conditionalOriginProject, true}, {"FEATURE", new(false), conditionalOriginProject, true}},
		{{"Feature", new(true), conditionalOriginProject, true}, {"FEATURE", nil, conditionalOriginUnknown, true}},
		{{"Feature", new(true), conditionalOriginProject, true}, {"FEATURE", new(true), conditionalOriginProject, true}, {"feature", new(true), conditionalOriginProject, true}},
		{{"Feature%", new(true), conditionalOriginProject, true}},
	} {
		r := checkConditionalProject(t, conditionalProject(t, constants, ModuleInput{"ModuleOne", text, true}))
		c := r.Modules[0].Result
		if len(c.Assignments) != 0 || len(c.Violations) != 0 || len(c.Gaps) == 0 || c.ir.coverage.complete() || len(c.ir.procedures[0].operations) != 0 || len(c.ir.coverage.holes) == 0 {
			t.Fatalf("PC02 unknown provider selected a branch: %+v", c)
		}
	}
	for _, name := range []string{"Win64", "Win32", "VBA7", "Mac"} {
		module := ModuleInput{"ModuleOne", strings.ReplaceAll(text, "Feature", name), true}
		c := checkConditionalProject(t, conditionalProject(t, nil, module)).Modules[0].Result
		if len(c.Assignments) != 0 || len(c.Gaps) == 0 {
			t.Fatalf("PC02 inferred %s from machine", name)
		}
		c = checkConditionalProject(t, conditionalProject(t, []conditionalConstant{{name, new(false), conditionalOriginProject, true}}, module)).Modules[0].Result
		if len(c.Assignments) != 1 || c.Assignments[0].Integer != 2 {
			t.Fatalf("PC01 explicit project value %s: %+v", name, c)
		}
	}
}

func TestProjectConditionalModuleShadowCandidates(t *testing.T) {
	conditional := body("#If Feature Then\nDim x As Long\nx = 1\n#Else\nDim x As Long\nx = 2\n#End If\n")
	for _, text := range []string{
		"#Const Feature = False\n" + conditional,
		conditional + "#Const Feature = False\n",
		"#Const Other = Unknown\n" + conditional,
		"#If False Then\n#Const Feature = False\n#End If\n" + conditional,
		"#Const Feature% = False\n" + conditional,
		"#Const = \n" + conditional,
		conditional + "Sub Broken(\n",
	} {
		p := conditionalProject(t, []conditionalConstant{{"Feature", new(true), conditionalOriginProject, true}}, ModuleInput{"Uncertain", text, true}, ModuleInput{"Independent", conditional, true})
		r := checkConditionalProject(t, p)
		uncertain, independent := r.Modules[0].Result, r.Modules[1].Result
		if len(uncertain.Assignments) != 0 || len(uncertain.Gaps) == 0 || len(uncertain.Violations) != 0 || uncertain.ir.coverage.complete() {
			t.Fatalf("PC03 retained project binding through definition/recovery %q: %+v", text, uncertain)
		}
		if len(independent.Assignments) != 1 || independent.Assignments[0].Integer != 1 || !independent.ir.coverage.complete() {
			t.Fatalf("PC04 other module polluted: %+v", independent)
		}
		baseline := checkConditionalProject(t, conditionalProject(t, nil, ModuleInput{"Uncertain", text, true})).Modules[0].Result
		if !slices.Equal(gapCodes(uncertain), gapCodes(baseline)) {
			t.Fatalf("PC03/08 recovery/gap codes changed: %v != %v", gapCodes(uncertain), gapCodes(baseline))
		}
	}
}

func TestProjectConditionalDeclarationsAndReferenceBoundary(t *testing.T) {
	for _, knownReferences := range []bool{false, true} {
		for _, value := range []bool{true, false} {
			label := "second"
			if value {
				label = "first"
			}
			p := conditionalProject(t, []conditionalConstant{{"Feature", new(value), conditionalOriginProject, true}},
				ModuleInput{"Consumer", body("#If Feature Then\nCall Provider.Work(" + label + ":=1)\n#Else\nCall Provider.Work(" + label + ":=2)\n#End If\n"), true},
				ModuleInput{"Provider", "Option Explicit\n#If Feature Then\nSub Work(ByVal first As Long)\nEnd Sub\n#Else\nSub Work(ByVal second As Long)\nEnd Sub\n#End If\n", true})
			p.referenceNamesKnown = knownReferences
			r := checkConditionalProject(t, p)
			c := r.Modules[0].Result
			if len(r.Modules[1].Result.Violations) != 0 || len(r.Modules[1].Result.ir.procedures) != 1 || !r.Modules[1].Result.ir.coverage.complete() {
				t.Fatalf("PC05 excluded declaration collected: %+v", r.Modules[1])
			}
			if knownReferences {
				if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || c.Calls[0].Arguments[0].Parameter.Text != label || !c.ir.coverage.complete() || len(c.ir.procedures[0].operations) != 1 || c.ir.procedures[0].operations[0].call == nil {
					t.Fatalf("PC05 selected signature/IR: %+v", c)
				}
				assertLabelAtom(t, c.Calls[0].Declaration, r.Modules[1].Source)
			} else if len(c.Calls) != 0 || len(c.Gaps) == 0 || c.ir.coverage.complete() || len(c.ir.procedures[0].operations) != 0 {
				t.Fatalf("PC07 fabricated reference completeness: %+v", c)
			}
		}
	}
}

func TestProjectConditionalSelectedDiagnostics(t *testing.T) {
	for _, value := range []bool{true, false} {
		text := body("#If Feature Then\nDim x As Long\nDim X As Long\nGoTo missing\nCall Provider.Work(wrong:=1)\n#Else\nDim y As Long\ny = 2\n#End If\n")
		p := conditionalProject(t, []conditionalConstant{{"Feature", new(value), conditionalOriginProject, true}}, ModuleInput{"Consumer", text, true}, ModuleInput{"Provider", "Option Explicit\nSub Work(ByVal right As Long)\nEnd Sub\n", true})
		p.referenceNamesKnown = true
		c := checkConditionalProject(t, p).Modules[0].Result
		if value {
			want := []diagnostic.Code{"compile.duplicate-local", "compile.argument-name", "compile.undefined-label"}
			if !slices.Equal(codes(c), want) || len(c.Assignments) != 0 || c.ir.coverage.complete() || len(c.ir.coverage.holes) == 0 {
				t.Fatalf("PC06 selected diagnostics: %+v", c)
			}
			for _, violation := range c.Violations {
				if !violation.Span.HasLocation() || violation.Span.Source().Text() != text {
					t.Fatal("PC06 lost source location")
				}
			}
			duplicate := c.Violations[0]
			previous, _ := duplicate.Previous.Bounds()
			current, _ := duplicate.Span.Bounds()
			if duplicate.Previous.Source() != duplicate.Span.Source() || previous != strings.Index(text, "Dim x")+len("Dim ") || current != strings.Index(text, "Dim X")+len("Dim ") {
				t.Fatalf("PC06 duplicate locations: %+v", duplicate)
			}
		} else if len(c.Violations) != 0 || len(c.Assignments) != 1 || c.Assignments[0].Integer != 2 || !c.ir.coverage.complete() || len(c.ir.procedures[0].operations) != 1 {
			t.Fatalf("PC06 excluded diagnostics/IR: %+v", c)
		}
	}
}

func TestProjectConditionalExistingShapeBoundary(t *testing.T) {
	for _, statements := range []string{
		"#If 1 Then\nDim x As Long\nx = 1\n#End If\n",
		"#If (Feature) Then\nDim x As Long\nx = 1\n#End If\n",
		"#If Feature = True Then\nDim x As Long\nx = 1\n#End If\n",
		"#If Feature And True Then\nDim x As Long\nx = 1\n#End If\n",
		"#If Feature Then\n#If True Then\nDim x As Long\n#End If\n#End If\n",
		"#If Feature Then\nDim x As Long\nx = 1\n#Else\nStop\n#End If\n",
		"#If Feature Then\nDim x As Long\nx = 1\n#ElseIf False Then\nDim y As Long\n#End If\n",
		"#If Feature Then\nDim x As Long\nx = 1\n#Else\nDim y As\n#End If\n",
	} {
		c := checkConditionalProject(t, conditionalProject(t, []conditionalConstant{{"Feature", new(true), conditionalOriginProject, true}}, ModuleInput{"ModuleOne", body(statements), true})).Modules[0].Result
		if len(c.Assignments) != 0 || len(c.Gaps) == 0 || len(c.Violations) != 0 || c.ir.coverage.complete() {
			t.Fatalf("PC08 expanded supported shape %q: %+v", statements, c)
		}
	}
	// An uncertain project provider cannot replace literal tokens.
	p := conditionalProject(t, []conditionalConstant{{"True", new(false), conditionalOriginProject, true}}, ModuleInput{"ModuleOne", "#Const Feature = Unknown\n" + body("#If True Then\nDim x As Long\nx = 1\n#Else\nDim x As Long\nx = 2\n#End If\n"), true})
	c := checkConditionalProject(t, p).Modules[0].Result
	if len(c.Assignments) != 1 || c.Assignments[0].Integer != 1 {
		t.Fatalf("PC08 existing literal behavior changed: %+v", c)
	}
}

func TestProjectConditionalEnvironmentIsolation(t *testing.T) {
	// Ordinary locals do not enter the conditional-compilation namespace.
	text := body("Dim Feature As Long\nFeature = 0\n#If Feature Then\nDim x As Long\nx = 1\n#Else\nDim x As Long\nx = 2\n#End If\n")
	original, err := NewProject("ExperimentProject", []ModuleInput{{"ModuleOne", text, true}})
	if err != nil {
		t.Fatal(err)
	}
	configured := withConditionalConstants(original, []conditionalConstant{{"Feature", new(true), conditionalOriginProject, true}})
	c := checkConditionalProject(t, configured).Modules[0].Result
	if len(c.Assignments) != 2 || c.Assignments[1].Integer != 1 || !c.ir.coverage.complete() {
		t.Fatalf("PC01/04 ordinary local shadowed conditional binding: %+v", c)
	}
	if c := checkConditionalProject(t, original).Modules[0].Result; len(c.Gaps) == 0 || len(c.ir.procedures[0].operations) != 0 {
		t.Fatalf("PC09 source project mutated: %+v", c)
	}
	for _, value := range []bool{true, false} {
		c := checkConditionalProject(t, conditionalProject(t, []conditionalConstant{{"Feature", new(value), conditionalOriginProject, true}}, ModuleInput{"ModuleOne", body("#If Feature Then\nDim x As Long\nx = 1\n#End If\n"), true})).Modules[0].Result
		want := 0
		if value {
			want = 1
		}
		if len(c.Assignments) != want || len(c.ir.procedures[0].operations) != want || !c.ir.coverage.complete() {
			t.Fatalf("PC01 omitted Else: %+v", c)
		}
	}
}
