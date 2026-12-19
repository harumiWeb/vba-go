package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// GL01..GL09 derive from m1-goto-label-expectations.md, not engine output.
func TestLabelAssociations(t *testing.T) {
	for _, function := range []bool{false, true} {
		for _, tc := range []struct {
			id, statements string
			jumps          int
		}{
			{"GL01-forward", "GoTo target\ntarget:\n", 1},
			{"GL01-backward", "target:\nGoTo target\n", 1},
			{"GL01-multiple", "GoTo target\ntarget:\nGoTo target\n", 2},
			{"GL01-label-only", "target:\n", 0},
			{"GL02-case", "gOtO TaRgEt\ntarget:\n", 1},
			{"GL02-local", "Dim target As Long\ntarget = 1\nGoTo TARGET\ntarget:\ntarget = 2\n", 1},
			{"GL02-parameter", "GoTo incoming\nincoming:\n", 1},
			{"GL02-procedure", "GoTo Entry\nEntry:\n", 1},
			{"GL02-module", "GoTo ModuleOne\nModuleOne:\n", 1},
		} {
			for _, newline := range []string{"\n", "\r\n"} {
				t.Run(tc.id+"/"+newline+"/"+map[bool]string{false: "Sub", true: "Function"}[function], func(t *testing.T) {
					header, end := "Sub Entry(ByVal incoming As Long)\n", "End Sub\n"
					if function {
						header, end = "Function Entry(ByVal incoming As Long) As Long\n", "End Function\n"
					}
					text := strings.ReplaceAll("Option Explicit\n' 日本語 😀\n"+header+tc.statements+end, "\n", newline)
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
						if len(c.Jumps) != tc.jumps || len(c.Violations) != 0 || len(c.Gaps) != 0 {
							t.Fatalf("expected unique local label: %+v", c)
						}
						for _, jump := range c.Jumps {
							if !strings.EqualFold(jump.Reference.Text, jump.Declaration.Text) {
								t.Fatal(jump)
							}
							for _, a := range []syntax.Atom{jump.Reference, jump.Declaration} {
								assertLabelAtom(t, a, r.Modules[0].Source)
							}
							start, end := jump.Span.Bounds()
							if jump.Span.Source() != r.Modules[0].Source || !strings.EqualFold(text[start:end], "GoTo "+jump.Reference.Text) {
								t.Fatal(jump)
							}
						}
						if tc.id == "GL02-local" && len(c.Assignments) != 2 {
							t.Fatalf("label polluted local namespace: %+v", c)
						}
					}
				})
			}
		}
	}
}

func assertLabelAtom(t *testing.T, a syntax.Atom, snapshot source.Snapshot) {
	t.Helper()
	start, end := a.Span.Bounds()
	if !a.Span.HasLocation() || a.Span.Source() != snapshot || snapshot.Text()[start:end] != a.Text {
		t.Fatalf("lost atom ownership: %+v", a)
	}
}

func TestLabelViolationsAndProcedureBoundaries(t *testing.T) {
	for _, tc := range []struct {
		id, text string
		codes    []diagnostic.Code
		jumps    int
	}{
		{"GL03-separate", "Sub First()\ntarget:\nGoTo target\nEnd Sub\nFunction Second() As Long\ntarget:\nGoTo target\nEnd Function\n", nil, 2},
		{"GL03-other-procedure", "Sub First()\nGoTo target\nEnd Sub\nSub Second()\ntarget:\nEnd Sub\n", []diagnostic.Code{"compile.undefined-label"}, 0},
		{"GL04-identical", "Sub First()\ntarget:\nGoTo target\ntarget:\nEnd Sub\n", []diagnostic.Code{"compile.duplicate-label"}, 0},
		{"GL04-case", "Sub First()\nGoTo target\ntarget:\nTARGET:\nEnd Sub\n", []diagnostic.Code{"compile.duplicate-label"}, 0},
		{"GL05-missing", "Sub First()\nGoTo absent\nEnd Sub\n", []diagnostic.Code{"compile.undefined-label"}, 0},
		{"GL05-local-not-label", "Sub First()\nDim absent As Long\nGoTo absent\nEnd Sub\n", []diagnostic.Code{"compile.undefined-label"}, 0},
	} {
		t.Run(tc.id, func(t *testing.T) {
			r, err := Check(Input{"ExperimentProject", "ModuleOne", "Option Explicit\n" + tc.text, true})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(codes(r), tc.codes) || len(r.Jumps) != tc.jumps || len(r.Gaps) != 0 {
				t.Fatalf("%+v", r)
			}
			for _, v := range r.Violations {
				if !v.Span.HasLocation() || !v.Previous.HasLocation() || v.Span == v.Previous || v.Span.Source() != v.Previous.Source() {
					t.Fatalf("lost violation sites: %+v", v)
				}
				start, end := v.Span.Bounds()
				ps, pe := v.Previous.Bounds()
				if v.Code == "compile.duplicate-label" && (!strings.EqualFold(v.Span.Source().Text()[start:end], "target") || v.Previous.Source().Text()[ps:pe] != "target") {
					t.Fatal(v)
				}
				if v.Code == "compile.undefined-label" && v.Previous.Source().Text()[ps:pe] != "First" {
					t.Fatal(v)
				}
			}
		})
	}
	// A label in another module never satisfies a procedure-local reference.
	r := withReferenceNames(t, nil, ModuleInput{"Consumer", body("GoTo target\n"), true}, ModuleInput{"Provider", body("target:\nGoTo target\n"), true})
	if !slices.Equal(codes(r.Modules[0].Result), []diagnostic.Code{"compile.undefined-label"}) || len(r.Modules[1].Result.Jumps) != 1 || len(r.Modules[1].Result.Violations) != 0 {
		t.Fatalf("merged module label namespaces: %+v", r)
	}
}

func TestLabelIncompleteEvidence(t *testing.T) {
	for _, unsupported := range []string{
		"Const hidden As Long = 1\n", "Dim hidden() As Long\n", "x =\n",
		"If True Then\ntarget:\nEnd If\n", "Do\ntarget:\nLoop\n",
		"#If FLAG Then\ntarget:\n#End If\n", "GoSub target\n", "On Error GoTo target\n", "Resume target\n", "On 1 GoTo target\n",
		"#If FLAG Then\ntarget:\n#Else\nTARGET:\n#End If\n",
		"' continued _\nEnd Sub\n", "Rem continued _\nEnd Sub\n",
		"10:\n", "GoTo 10\n", "[target]:\n", "target%:\n", "Randomize:\n", "GoTo Randomize\n",
		"Go To target\n", "GoTo target:\n", "GoTo _\ntarget\n", "target: Dim hidden As Long\n",
		"Dim hidden As Long: GoTo target\n", "Dim hidden As Long target:\n", "target: other:\n",
	} {
		for _, before := range []bool{true, false} {
			for _, statements := range []string{"GoTo absent\n", "GoTo target\ntarget:\nTARGET:\n", "GoTo target\ntarget:\n"} {
				t.Run("GL06-07/"+unsupported+statements+map[bool]string{true: "before", false: "after"}[before], func(t *testing.T) {
					if before {
						statements = unsupported + statements
					} else {
						statements += unsupported
					}
					r, err := Check(Input{"ExperimentProject", "ModuleOne", body(statements), true})
					if err != nil {
						t.Fatal(err)
					}
					want := []diagnostic.Code(nil)
					if unsupported == "x =\n" {
						want = []diagnostic.Code{"compile.syntax.missing-let-expression"}
					}
					if !slices.Equal(codes(r), want) || len(r.Jumps) != 0 || len(r.Gaps) == 0 {
						t.Fatalf("incomplete source became label proof: %+v", r)
					}
				})
			}
		}
	}
	for _, unknown := range []string{"Const hidden As Long = 1\n", "#Const FLAG = True\n", "#If FLAG Then\n", "Sub Broken()\n"} {
		for _, before := range []bool{true, false} {
			text := body("GoTo absent\ntarget:\nTARGET:\n")
			if before {
				text = unknown + text
			} else {
				text += unknown
			}
			r, err := Check(Input{"ExperimentProject", "ModuleOne", text, true})
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Violations) != 0 || len(r.Jumps) != 0 || len(r.Gaps) == 0 {
				t.Fatalf("unknown module boundary became proof: %+v", r)
			}
		}
	}
	r, err := Check(Input{"ExperimentProject", "ModuleOne", body("GoTo absent\ntarget:\nTARGET:\n"), false})
	if err != nil || len(r.Violations) != 0 || len(r.Jumps) != 0 || len(r.Gaps) == 0 {
		t.Fatalf("unknown attributes became proof: %+v %v", r, err)
	}
	for _, text := range []string{
		"Option Explicit\n#If FLAG Then\nSub First()\nGoTo absent\ntarget:\nTARGET:\nEnd Sub\n#End If\n",
		"Option Explicit\nSub First()\nGoTo absent\nEnd Sub\n' continued _\nSub Second()\ntarget:\nTARGET:\nEnd Sub\n",
	} {
		r, err := Check(Input{"ExperimentProject", "ModuleOne", text, true})
		if err != nil || len(r.Violations) != 0 || len(r.Jumps) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("conditional or continued-comment boundaries became proof: %+v %v", r, err)
		}
	}
}

func TestLabelsPreserveCallsAndOtherProcedureGaps(t *testing.T) {
	r := withReferenceNames(t, nil,
		ModuleInput{"Consumer", body("GoTo target\nCall Provider.Work(second:=2, first:=1)\ntarget:\nGoTo target\n") + "Sub Other()\nConst hidden As Long = 1\nEnd Sub\n", true},
		ModuleInput{"Provider", "Option Explicit\nSub Work(ByVal first As Long, ByVal second As Long)\nEnd Sub\n", true})
	c := r.Modules[0].Result
	if len(c.Jumps) != 2 || len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || c.Calls[0].Arguments[0].Parameter.Text != "second" || len(c.Violations) != 0 || len(c.Gaps) == 0 {
		t.Fatalf("GL09: %+v", c)
	}
}
