package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// FL07-R1..R4 derive from the pinned specification and the existing FL07
// deferral contract, independently of implementation or Microsoft observations.
func TestFunctionDimDeclarationPending(t *testing.T) {
	for _, localName := range []string{"Calculate", "cAlCuLaTe"} {
		for _, newline := range []string{"\n", "\r\n"} {
			for _, tc := range []struct {
				id, statements string
				collision      bool
				assignments    int
				values         int
				otherGap       diagnostic.Code
			}{
				{"declaration-only", "Dim NAME As Long\n", true, 0, 0, ""},
				{"other-local", "Dim NAME As Long\nDim value As Long\nvalue = 1\n", true, 1, 0, ""},
				{"result-assignment", "Dim NAME As Long\nCalculate = 1\n", true, 0, 0, ""},
				{"selected-true", "#If True Then\nDim NAME As Long\n#End If\n", true, 0, 0, ""},
				{"selected-else", "#If False Then\nDim value As Long\n#Else\nDim NAME As Long\n#End If\n", true, 0, 0, ""},
				{"excluded", "#If False Then\nDim NAME As Long\n#End If\nCalculate = 1\n", false, 0, 1, ""},
				{"excluded-else", "#If True Then\nDim value As Long\n#Else\nDim NAME As Long\n#End If\nCalculate = 1\n", false, 0, 1, ""},
				{"different-name", "Dim value As Long\nCalculate = 1\n", false, 0, 1, ""},
				{"unknown-alongside", "Const hidden As Long = 1\nDim NAME As Long\n", true, 0, 0, "compile.unsupported"},
				{"unknown-condition", "#If FLAG Then\nDim NAME As Long\n#End If\n", false, 0, 0, "compile.unsupported"},
				{"unsupported-declaration", "Dim NAME() As Long\n", false, 0, 0, "compile.unsupported"},
			} {
				for _, entry := range []string{"Check", "CheckProject"} {
					t.Run(tc.id+"/"+localName+"/"+newline+"/"+entry, func(t *testing.T) {
						statements := strings.ReplaceAll(tc.statements, "NAME", localName)
						text := strings.ReplaceAll(functionModule("", "' 日本語😀\n"+statements).Text, "\n", newline)
						p, err := NewProjectWithReferenceNames("ExperimentProject", []ModuleInput{{"Consumer", text, true}}, nil)
						if err != nil {
							t.Fatal(err)
						}
						for range 2 {
							var r Result
							if entry == "Check" {
								r, err = Check(Input{"ExperimentProject", "Consumer", text, true})
							} else {
								project, e := CheckProject(p)
								if e != nil {
									t.Fatal(e)
								}
								r = project.Modules[0].Result
							}
							if err != nil {
								t.Fatal(err)
							}
							if len(r.Violations) != 0 || len(r.Assignments) != tc.assignments || len(r.ValueAssignments) != tc.values {
								t.Fatalf("changed partial evidence: %+v", r)
							}
							var sites []int
							for _, gap := range r.Gaps {
								if gap.Code != "compile.function-result-unverified" {
									continue
								}
								start, end := gap.Span.Bounds()
								if gap.Kind != diagnostic.Incomplete || !gap.Span.HasLocation() || gap.Span.Source().Text() != text {
									t.Fatalf("lost incomplete/source: %+v", gap)
								}
								if gap.Span.Source() != r.Gaps[0].Span.Source() {
									t.Fatal("related positions lost shared snapshot identity")
								}
								if text[start:end] == localName || text[start:end] == "Calculate" {
									sites = append(sites, start)
								}
								if entry == "CheckProject" && gap.Span.Source() != p.modules[0].source {
									t.Fatal("lost project snapshot")
								}
							}
							if tc.collision {
								want := []int{strings.Index(text, "Function Calculate") + len("Function "), strings.Index(text, "Dim "+localName) + len("Dim ")}
								slices.Sort(want)
								slices.Sort(sites)
								if !slices.Equal(sites, want) {
									t.Fatalf("missing declaration/result positions: got %v want %v, result %+v", sites, want, r)
								}
							} else if len(sites) != 0 {
								t.Fatalf("fabricated collision from excluded/unknown/different declaration: %+v", r)
							}
							if tc.otherGap != "" && !slices.Contains(gapCodes(r), tc.otherGap) {
								t.Fatalf("lost unsupported evidence: %+v", r)
							}
							if tc.id == "result-assignment" {
								if len(r.Gaps) != 3 {
									t.Fatalf("lost original assignment deferral: %+v", r)
								}
								assertFunctionSite(t, r.Gaps[2].Span, r.Gaps[0].Span.Source(), "Calculate = 1", strings.Index(text, "Calculate ="))
							}
							if !tc.collision && tc.otherGap == "" && len(r.Gaps) != 0 {
								t.Fatalf("normal control gained gaps: %+v", r)
							}
						}
					})
				}
			}
		}
	}
}

func TestFunctionDimCollisionPreservesKnownCalls(t *testing.T) {
	text := functionModule("", "Dim Calculate As Long\nCall Provider.Work(1)\n").Text
	provider := ModuleInput{"Provider", "Option Explicit\nSub Work(ByVal first As Long)\nEnd Sub\n", true}
	r := withReferenceNames(t, nil, ModuleInput{"Consumer", text, true}, provider).Modules[0].Result
	if len(r.Calls) != 1 || !r.Calls[0].ArgumentsChecked || len(r.Gaps) != 2 || !slices.Equal(gapCodes(r), []diagnostic.Code{"compile.function-result-unverified", "compile.function-result-unverified"}) || len(r.Violations) != 0 {
		t.Fatalf("FL07-R2 call evidence: %+v", r)
	}
	single, err := Check(Input{"ExperimentProject", "Consumer", text, true})
	if err != nil || len(single.Gaps) != 3 || !slices.Contains(gapCodes(single), "compile.call-project-unverified") {
		t.Fatalf("single entry lost gaps: %+v %v", single, err)
	}
}
