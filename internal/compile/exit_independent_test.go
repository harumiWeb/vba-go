package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// IX01..04: pinned MS-VBAL 5.4.2.17/18 require the matching procedure
// kind independently of a sibling's unsupported body. Unknown containing
// boundaries still defer; 5.4.2.5 loop proofs and successful IR stay gated.
func TestExitIndependentProcedureMismatch(t *testing.T) {
	unknownFor := "For i = 1 To 1\nConst hidden As Long = 1\nNext i\n"
	for _, function := range []bool{false, true} {
		head, tail, wrong, matching := "Sub Work()\n", "End Sub\n", "Exit Function", "Exit Sub"
		if function {
			head, tail, wrong, matching = "Function Work() As Long\n", "End Function\n", "Exit Sub", "Exit Function"
		}
		branch := "If True Then\n" + wrong + "\nElse\n" + wrong + "\nEnd If\n"
		for _, tc := range []struct {
			id, statements string
			mismatches     int
		}{
			{"IX01-before", branch + unknownFor, 2},
			{"IX01-after", unknownFor + branch, 2},
			{"IX01-flat-before", wrong + "\n" + unknownFor, 1},
			{"IX01-flat-after", unknownFor + wrong + "\n", 1},
			{"IX01-for-if", "For i = 1 To 1\n" + branch + "Next i\n" + unknownFor, 2},
			{"IX02-matching", unknownFor + matching + "\n", 0},
			{"IX02-loop-absent", unknownFor + "Exit For\n", 0},
			{"IX02-loop-present", unknownFor + "For i = 1 To 1\nExit For\nNext i\n", 0},
			{"IX03-containing-for", "For i = 1 To 1\n" + wrong + "\nConst hidden As Long = 1\nNext i\n", 0},
			{"IX03-containing-if-then", "If True Then\nConst hidden As Long = 1\n" + wrong + "\nElse\n" + wrong + "\nEnd If\n", 0},
			{"IX03-containing-if-else", "If True Then\n" + wrong + "\nElse\n" + wrong + "\nConst hidden As Long = 1\nEnd If\n", 0},
			{"IX03-nested", "If True Then\n" + branch + "End If\n", 0},
			{"IX03-opaque-before", "Const hidden As Long = 1\n" + branch, 0},
			{"IX03-opaque-after", branch + "Const hidden As Long = 1\n", 0},
		} {
			for _, nl := range []string{"\n", "\r\n"} {
				t.Run(tc.id+"/"+wrong+"/"+nl, func(t *testing.T) {
					// A later independent duplicate must also survive static exits.
					text := "\ufeff" + strings.ReplaceAll("Option Explicit\n' 日本語😀\n"+head+"Dim i As Long\n"+tc.statements+"Dim later As Long\nDim LATER As Long\n"+tail, "\n", nl)
					p, err := NewProject("ExperimentProject", []ModuleInput{{"FirstModule", text, true}, {"SecondModule", text, true}})
					if err != nil {
						t.Fatal(err)
					}
					project, err := CheckProject(p)
					if err != nil {
						t.Fatal(err)
					}
					if len(project.Gaps) != 2 || project.ir.complete() {
						t.Fatal("project scope widened")
					}
					for _, r := range []Result{checked(t, text), project.Modules[0].Result, project.Modules[1].Result} {
						want := []diagnostic.Code{"compile.duplicate-local"}
						for range tc.mismatches {
							want = append(want, "compile.exit-procedure-mismatch")
						}
						if !slices.Equal(codes(r), want) || len(r.exits) != 0 || len(r.Gaps) == 0 || r.ir.coverage.complete() {
							t.Fatalf("codes=%v gaps=%v exits=%v", codes(r), r.Gaps, r.exits)
						}
						if tc.mismatches > 0 && !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
							return g.Code == "compile.for-body-unverified"
						}) {
							t.Fatal("independent unsupported body gap lost")
						}
						for _, v := range r.Violations[1:] {
							a, b := v.Span.Bounds()
							c, d := v.Previous.Bounds()
							if text[a:b] != wrong || text[c:d] != "Work" || v.Span.Source() != r.ir.source || v.Previous.Source() != r.ir.source {
								t.Fatal("original sites or module identity lost")
							}
							if slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
								return g.Span == v.Span && g.Code == "compile.exit-context-unverified"
							}) {
								t.Fatal("proven mismatch also reported as uncertain")
							}
						}
					}
				})
			}
		}
	}
}

func TestExitIndependentRecoveryStillDeferred(t *testing.T) {
	for _, text := range []string{
		body("If True Then\nExit Function\nEnd If\nx =\n"),
		body("If True Then\nExit Function\nx =\nEnd If\n"),
		"Option Explicit\nSub Work()\nIf True Then\nExit Function\nEnd If\n",
	} {
		r := checked(t, text)
		if len(r.Violations) != 0 || len(r.exits) != 0 || len(r.Gaps) == 0 || r.ir.coverage.complete() {
			t.Fatalf("recovery acquired a proof: %+v", r)
		}
	}
}
