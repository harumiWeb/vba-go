package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// CC01..CC09 are specified in m1-conditional-expectations.md before implementation.
func TestConditionalLocalSelection(t *testing.T) {
	for _, condition := range []string{"True", "False", "tRuE", "fAlSe"} {
		for _, newline := range []string{"\n", "\r\n"} {
			t.Run(condition+newline, func(t *testing.T) {
				text := strings.ReplaceAll(body("' 日本語 😀\n  #If "+condition+" Then\nDim chosen As Long\nchosen = 1\n#Else\nDim chosen As Long\nchosen = 2\n#End If\nGoTo target\ntarget:\n"), "\n", newline)
				p, err := NewProject("ExperimentProject", []ModuleInput{{"ModuleOne", text, true}})
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					r, err := CheckProject(p)
					if err != nil {
						t.Fatal(err)
					}
					c := r.Modules[0].Result
					want := int16(2)
					if strings.EqualFold(condition, "True") {
						want = 1
					}
					if len(c.Assignments) != 1 || c.Assignments[0].Integer != want || len(c.Violations) != 0 || len(c.Gaps) != 0 || len(c.Jumps) != 1 {
						t.Fatalf("CC01/05/09: %+v", c)
					}
					a := c.Assignments[0]
					assertLabelAtom(t, a.Target, r.Modules[0].Source)
					assertLabelAtom(t, a.Declaration, r.Modules[0].Source)
					assertLabelAtom(t, a.Literal, r.Modules[0].Source)
					declStart, _ := a.Declaration.Span.Bounds()
					wantDecl := strings.Index(text, "Dim chosen") + len("Dim ")
					if want == 2 {
						wantDecl = strings.LastIndex(text, "Dim chosen") + len("Dim ")
					}
					if declStart != wantDecl {
						t.Fatalf("bound excluded declaration at %d, expected %d", declStart, wantDecl)
					}
					if a.Span.Source() != r.Modules[0].Source || r.Modules[0].Source.Text() != text {
						t.Fatal("changed source identity")
					}
				}
			})
		}
	}
	for _, block := range []string{
		"#If False Then\nDim x As Long\nx = 1\n#End If\n",
		"#If True Then\n#Else\nDim x As Long\nx = 1\n#End If\n",
		"#If False Then\n#Else\n#End If\n",
		"#If True Then\n#End If\n",
	} {
		r, err := Check(Input{"ExperimentProject", "ModuleOne", body(block), true})
		if err != nil || len(r.Assignments) != 0 || len(r.Violations) != 0 || len(r.Gaps) != 0 {
			t.Fatalf("CC01 empty: %+v %v", r, err)
		}
	}
}

func TestConditionalProjectDeclarationsAndCalls(t *testing.T) {
	for _, condition := range []string{"True", "False"} {
		provider := "Option Explicit\n#If " + condition + " Then\nSub Work(ByVal first As Long)\nEnd Sub\n#Else\nSub Work(ByVal second As Long)\nEnd Sub\n#End If\n"
		label := "first"
		if condition == "False" {
			label = "second"
		}
		r := withReferenceNames(t, nil,
			ModuleInput{"Consumer", body("#If True Then\nCall Provider.Work(" + label + ":=1)\n#Else\nDim Provider As Long\nCall Provider.Work(unknown:=2)\n#End If\n"), true},
			ModuleInput{"Provider", provider, true})
		c := r.Modules[0].Result
		if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || c.Calls[0].Arguments[0].Parameter.Text != label || len(c.Violations) != 0 || len(c.Gaps) != 0 || len(r.Modules[1].Result.Violations) != 0 || len(r.Modules[1].Result.Gaps) != 0 {
			t.Fatalf("CC02/03: %+v", r)
		}
		assertLabelAtom(t, c.Calls[0].Declaration, r.Modules[1].Source)
		assertLabelAtom(t, c.Calls[0].Member, r.Modules[0].Source)
		assertLabelAtom(t, c.Calls[0].Arguments[0].Parameter, r.Modules[1].Source)
	}
	r := withReferenceNames(t, nil,
		ModuleInput{"Consumer", body("Dim x As Long\n#If False Then\nCall Provider.Missing()\n#Else\nx = Provider.Value()\n#End If\n"), true},
		ModuleInput{"Provider", "Option Explicit\n#If True Then\nFunction Value() As Long\nValue = 1\nEnd Function\n#Else\nSub Value()\nEnd Sub\n#End If\n", true})
	if len(r.Modules[0].Result.ValueAssignments) != 1 || len(r.Modules[0].Result.Calls) != 1 || len(r.Modules[0].Result.Gaps) != 0 || len(r.Modules[1].Result.ValueAssignments) != 1 {
		t.Fatalf("CC02/09 function: %+v", r)
	}
}

func TestConditionalExistingViolations(t *testing.T) {
	for _, tc := range []struct {
		statements string
		codes      []diagnostic.Code
	}{
		{"#If True Then\nDim x As Long\nDim x As Long\nGoTo missing\n#Else\nDim y As Long\n#End If\n", []diagnostic.Code{"compile.duplicate-local", "compile.undefined-label"}},
		{"#If False Then\nDim x As Long\nDim x As Long\nGoTo missing\n#Else\nDim y As Long\ny = 1\n#End If\n", nil},
	} {
		r, err := Check(Input{"ExperimentProject", "ModuleOne", body(tc.statements), true})
		if err != nil || !slices.Equal(codes(r), tc.codes) || len(r.Gaps) != 0 {
			t.Fatalf("CC03/04: %+v %v", r, err)
		}
		for _, v := range r.Violations {
			if !v.Span.HasLocation() || !v.Previous.HasLocation() || v.Span.Source() != v.Previous.Source() {
				t.Fatal(v)
			}
		}
	}
	r, err := Check(Input{"ExperimentProject", "ModuleOne", "Option Explicit\n#If True Then\nSub Work()\nEnd Sub\nSub WORK()\nEnd Sub\n#Else\nSub Work()\nEnd Sub\n#End If\n", true})
	if err != nil || !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-sub"}) || len(r.Gaps) != 0 {
		t.Fatalf("CC04 declaration: %+v %v", r, err)
	}
	p := withReferenceNames(t, nil, ModuleInput{"Consumer", body("#If True Then\nCall Provider.Work(unknown:=1)\n#Else\nCall Provider.Work(first:=1)\n#End If\n"), true}, ModuleInput{"Provider", "Option Explicit\nSub Work(ByVal first As Long)\nEnd Sub\n", true})
	if !slices.Equal(codes(p.Modules[0].Result), []diagnostic.Code{"compile.argument-name"}) {
		t.Fatalf("CC04 arguments: %+v", p)
	}
}

func TestConditionalSequentialModuleSelection(t *testing.T) {
	text := "Option Explicit\n#If False Then\nSub Hidden()\nEnd Sub\n#End If\n#If True Then\nSub Visible()\nEnd Sub\n#End If\nSub Visible()\nEnd Sub\n"
	r, err := Check(Input{"ExperimentProject", "ModuleOne", text, true})
	if err != nil || !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-sub"}) || len(r.Gaps) != 0 {
		t.Fatalf("CC01/04 sequential: %+v %v", r, err)
	}
	v := r.Violations[0]
	start, end := v.Span.Bounds()
	previous, previousEnd := v.Previous.Bounds()
	if text[start:end] != "Visible" || text[previous:previousEnd] != "Visible" || previous != strings.Index(text, "Sub Visible")+4 || start != strings.LastIndex(text, "Sub Visible")+4 || v.Span.Source() != v.Previous.Source() {
		t.Fatalf("CC04 lost original duplicate sites: %+v", v)
	}
}

func TestConditionalIncompleteEvidence(t *testing.T) {
	for _, block := range []string{
		"#If FLAG Then\nDim hidden As Long\n#Else\nDim hidden As Long\n#End If\n",
		"#If Win64 Then\nDim hidden As Long\n#End If\n",
		"#If True And False Then\nDim hidden As Long\n#End If\n",
		"#If True Then\nDim hidden As Long\n#ElseIf False Then\nDim hidden As Long\n#End If\n",
		"#If True Then\nDim hidden As Long\n#Else\n#If False Then\nDim hidden As Long\n#End If\n#End If\n",
		"#If True Then\nDim hidden As Long\n#Else\n#Const FLAG = True\n#End If\n",
		"#If True Then\nDim hidden As Long\n#Else\nConst second As Long = 1\n#End If\n",
		"#If True Then\nDim hidden As Long\n#Else\nx =\n#End If\n",
		"#If True Then\nDim hidden As Long\n#Else\n' continued _\nEnd Sub\n#End If\n",
		"#If True Then\nDim hidden As Long\n#Else\n#Unknown directive\n#End If\n",
		"#If True Then: Dim hidden As Long\n#End If\n",
		"#If True Then\nDim hidden As Long #End If\n",
		"#If True Then\nDim hidden As Long\n#Else Dim other As Long\n#End If\n",
		"#If True Then\nDim hidden As Long\n#End If: Dim other As Long\n",
		"#If True Then\nDim hidden As Long\n#End _\nIf\n",
		"#If True Then ' directive comment outside initial shape\nDim hidden As Long\n#End If\n",
		"#IfTrue Then\nDim hidden As Long\n#End If\n",
		"#If TrueThen\nDim hidden As Long\n#End If\n",
		"#If True Then\nDim hidden As Long\n#EndIf\n",
		"#If True _\nThen\nDim hidden As Long\n#End If\n",
		"#If True\nDim hidden As Long\n#End If\n",
		"#If True Then\nDim hidden As Long\n",
	} {
		t.Run(block, func(t *testing.T) {
			r, err := Check(Input{"ExperimentProject", "ModuleOne", body(block + "GoTo missing\n"), true})
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Gaps) == 0 || len(r.Jumps) != 0 || len(r.Assignments) != 0 || len(r.Violations) != 0 {
				t.Fatalf("CC06..08 fabricated evidence: %+v", r)
			}
		})
	}
	for _, provider := range []string{
		"#If FLAG Then\nSub Work()\nEnd Sub\n#Else\nSub Work()\nEnd Sub\n#End If\n",
		"#If True Then\nSub Work()\n#Else\nSub Other()\n#End If\nEnd Sub\n",
		"#If True Then\nOption Explicit\n#End If\nSub Work()\nEnd Sub\n",
	} {
		r := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Call Provider.Work()\n"), true}, ModuleInput{"Provider", "Option Explicit\n" + provider, true})
		if len(r.Modules[0].Result.Calls) != 0 || len(r.Modules[0].Result.Gaps) == 0 || len(r.Modules[1].Result.Gaps) == 0 || len(r.Modules[1].Result.Violations) != 0 {
			t.Fatalf("CC06/08 declaration leakage: %+v", r)
		}
	}
}
