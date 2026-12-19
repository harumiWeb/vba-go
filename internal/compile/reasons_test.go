package compile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// Independent boundary expectations are recorded in m1-internal-gap-reasons.md.
// They describe implementation/evidence boundaries, not new VBA outcomes.
func TestGapReasonsOrdinaryEntries(t *testing.T) {
	for _, tc := range []struct {
		id, text string
		code     diagnostic.Code
		reason   diagnostic.Reason
		site     string
	}{
		{"GR01-declaration", body("Const n As Long = 1\n"), "compile.unsupported", diagnostic.Unsupported, "Const n As Long = 1"},
		{"GR02-literal", body("Dim n As Long\nn = 2147483647\n"), "compile.unsupported-literal", diagnostic.Unsupported, "2147483647"},
		{"GR03-name", body("absent = 1\n"), "compile.name-lookup-unverified", diagnostic.Unverified, "absent"},
		{"GR04-type-support", body("Dim x As ExternalType\n"), "compile.unsupported-type", diagnostic.Unsupported, "ExternalType"},
		{"GR04-type-evidence", body("Dim x As ExternalType\n"), "compile.type-lookup-unverified", diagnostic.Unverified, "ExternalType"},
		{"GR05-recovery", "Sub Broken()\n    value =\nEnd Sub\n", "parser.recovery.missing", diagnostic.Unverified, ""},
		{"GR07-legacy", body("Dim n As Long\nDim N As Long\nn = 1\n"), "compile.ambiguous-local", diagnostic.Unclassified, "n"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			p, err := NewProject("ExperimentProject", []ModuleInput{{Name: "SampleModule", Text: tc.text, AttributesKnownEmpty: true}})
			if err != nil {
				t.Fatal(err)
			}
			project, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []Result{checked(t, tc.text), project.Modules[0].Result} {
				found := 0
				for _, g := range r.Gaps {
					if g.Code != tc.code {
						continue
					}
					found++
					start, end := g.Span.Bounds()
					if g.Kind != diagnostic.Incomplete || g.Reason != tc.reason || !g.Span.HasLocation() || g.Span.Source().Text() != tc.text || (tc.site != "" && tc.text[start:end] != tc.site) {
						t.Fatalf("gap = %+v [%d,%d), want %s at %q", g, start, end, tc.reason, tc.site)
					}
					if tc.code == "parser.recovery.missing" && (start != 24 || end != 24) {
						t.Fatalf("missing span = [%d,%d)", start, end)
					}
				}
				if found != 1 {
					t.Fatalf("want one %s, got %d: %+v", tc.code, found, r.Gaps)
				}
				if r.ir.coverage.complete() || !reflect.DeepEqual(r.Gaps, r.ir.coverage.gaps) {
					t.Fatal("incomplete evidence lost in IR")
				}
			}
		})
	}
}

func TestGapReasonsCoexistWithViolationAndIRHole(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll(body("' 結果😀\nDim x As ExternalType\nDim X As Long\n"), "\n", newline)
		r := checked(t, text)
		if len(r.Gaps) != 2 || r.Gaps[0].Reason != diagnostic.Unsupported || r.Gaps[1].Reason != diagnostic.Unverified || r.Gaps[0].Span != r.Gaps[1].Span || len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-local" {
			t.Fatalf("both same-site reasons and independent violation required: %+v", r)
		}
		v := r.Violations[0]
		start, end := r.Gaps[0].Span.Bounds()
		typeStart := strings.Index(text, "ExternalType")
		if start != typeStart || end != typeStart+len("ExternalType") {
			t.Fatalf("type span = [%d,%d)", start, end)
		}
		vs, ve := v.Span.Bounds()
		ps, pe := v.Previous.Bounds()
		if text[vs:ve] != "X" || text[ps:pe] != "x" || v.Previous.Source() != r.Gaps[0].Span.Source() {
			t.Fatal("violation positions lost")
		}
		if r.ir.coverage.complete() || !reflect.DeepEqual(r.ir.coverage.gaps, r.Gaps) || !reflect.DeepEqual(r.ir.coverage.violations, r.Violations) {
			t.Fatal("IR erased mixed evidence")
		}
	}
	// Both operands must be inspected even when one is outside the slice.
	r := checked(t, body("Dim n As Long\nn = 32768 + absent\n"))
	if len(r.Gaps) != 2 || r.Gaps[0].Reason != diagnostic.Unsupported || r.Gaps[1].Reason != diagnostic.Unverified || len(r.ValueAssignments) != 0 || len(r.ir.coverage.holes) != 1 {
		t.Fatalf("mixed expression evidence/IR hole lost: %+v", r)
	}
}

func TestGapReasonsProjectAndAttributeEvidence(t *testing.T) {
	for _, known := range []bool{false, true} {
		p, err := NewProject("ExperimentProject", []ModuleInput{{Name: "SampleModule", Text: body(""), AttributesKnownEmpty: known}})
		if err != nil {
			t.Fatal(err)
		}
		r, err := CheckProject(p)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Gaps) != 2 || r.Gaps[0].Reason != diagnostic.Unsupported || r.Gaps[1].Reason != diagnostic.Unverified || r.Gaps[0].Span.HasLocation() || r.Gaps[1].Span.HasLocation() || !reflect.DeepEqual(r.ir.coverage.gaps, r.Gaps) {
			t.Fatalf("project reasons lost: %+v", r.Gaps)
		}
		gaps := r.Modules[0].Result.Gaps
		single, err := Check(Input{ProjectName: "ExperimentProject", ModuleName: "SampleModule", Text: body(""), AttributesKnownEmpty: known})
		if err != nil || len(single.Gaps) != len(gaps) {
			t.Fatalf("single-module attribute evidence differs: %+v, %v", single.Gaps, err)
		}
		if !known && single.Gaps[0].Reason != diagnostic.Unverified {
			t.Fatal("single-module attribute gap is not unverified")
		}
		if known {
			if len(gaps) != 0 || !r.Modules[0].Result.ir.coverage.complete() {
				t.Fatal("clean module acquired a gap")
			}
		} else if len(gaps) != 1 || gaps[0].Code != "compile.context" || gaps[0].Reason != diagnostic.Unverified {
			t.Fatalf("attribute evidence = %+v", gaps)
		}
		again, err := CheckProject(p)
		// Result also contains resolver functions; compare owned evidence, not
		// function values (which are never DeepEqual except when nil).
		if err != nil || !reflect.DeepEqual(r.Gaps, again.Gaps) || !reflect.DeepEqual(gaps, again.Modules[0].Result.Gaps) {
			t.Fatalf("non-deterministic project evidence: %v", err)
		}
	}
	// Compound identity prerequisites have not been audited; do not classify
	// the entire context diagnostic from its attribute prerequisite alone.
	r, err := Check(Input{Text: body("")})
	if err != nil || len(r.Gaps) != 1 || r.Gaps[0].Reason != diagnostic.Unclassified {
		t.Fatalf("compound context = %+v, %v", r.Gaps, err)
	}
}

func TestCallGapReasonsAtAuditedBranches(t *testing.T) {
	// These are existing signature/lookup boundaries, not new VBA outcomes.
	for _, tc := range []struct {
		text   string
		reason diagnostic.Reason
	}{
		{"Option Explicit\nSub Main()\nDim n As Long\nn = Calculate(1)\nEnd Sub\nFunction Calculate(a As Long) As Long\nEnd Function\n", diagnostic.Unsupported},
		{"Option Explicit\nSub Main()\nDim n As Long\nn = Calculate(absent)\nEnd Sub\nFunction Calculate(ByVal a As Long) As Long\nCalculate = a\nEnd Function\n", diagnostic.Unverified},
	} {
		r := checked(t, tc.text)
		found := false
		for _, g := range r.Gaps {
			if g.Code == "compile.call-arguments-unverified" {
				found = true
				if g.Reason != tc.reason {
					t.Fatalf("%+v", g)
				}
			}
		}
		if !found || len(r.Violations) != 0 {
			t.Fatalf("call boundary lost: %+v", r)
		}
	}
}
