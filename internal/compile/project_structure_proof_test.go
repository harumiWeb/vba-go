package compile

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

const proofCaller = "Option Explicit\nPublic Sub Probe()\n    Dim x As Long\n    x = 1\n    x = Provider.Calculate(x)\nEnd Sub\n"
const proofProvider = "Option Explicit\nPublic Function Calculate(ByVal n As Long) As Long\n    Calculate = n\nEnd Function\n"

// P01..07 expectations are fixed in m1-project-structure-proof.md and the
// pinned specification; these are not observed Microsoft VBA outcomes.
func TestStructureProofNameObligations(t *testing.T) {
	for _, tc := range []struct {
		id, project, first, second                                                 string
		known                                                                      bool
		refs                                                                       []string
		want                                                                       []diagnostic.Code
		lengthPending, distinctPending, ownPending, refPending, refDistinctPending int
	}{
		{id: "P01-unknown", project: "Demo", first: "Caller", second: "Provider", refPending: 2, refDistinctPending: 1},
		{id: "P01-empty", project: "Demo", first: "Caller", second: "Provider", known: true},
		{id: "P01-vba", project: "Demo", first: "Caller", second: "Provider", known: true, refs: []string{"VBA"}},
		{id: "P02-own", project: "Demo", first: "dEMO", second: "Provider", want: []diagnostic.Code{"compile.module-project-name-conflict"}, refPending: 2, refDistinctPending: 1},
		{id: "P02-duplicate", project: "Demo", first: "Caller", second: "cALLER", want: []diagnostic.Code{"compile.duplicate-module"}, refPending: 2, refDistinctPending: 1},
		{id: "P02-reference", project: "Demo", first: "Caller", second: "Provider", known: true, refs: []string{"日本語", "pROVIDER", "Lib", "lIB"}, want: []diagnostic.Code{"compile.duplicate-reference-name", "compile.module-reference-name-conflict"}, refPending: 2, refDistinctPending: 1},
		{id: "P03-31", project: "Demo", first: strings.Repeat("A", 31), second: "Provider", known: true},
		{id: "P03-32", project: "Demo", first: strings.Repeat("A", 32), second: "Provider", known: true, want: []diagnostic.Code{"compile.module-name-length"}},
		{id: "P03-256", project: "Demo", first: strings.Repeat("A", 256), second: "Provider", known: true, want: []diagnostic.Code{"compile.module-name-length"}, distinctPending: 1, ownPending: 1, refPending: 1},
		{id: "P03-foreign", project: "日本語", first: "日本語", second: "Provider", known: true, refs: []string{"日本語"}, lengthPending: 1, distinctPending: 1, ownPending: 2, refPending: 2, refDistinctPending: 1},
		{id: "P04-vba-unknown", project: "Demo", first: "VBA", second: "Provider", refPending: 2, refDistinctPending: 1},
		{id: "P04-vba-empty", project: "Demo", first: "VBA", second: "Provider", known: true},
		{id: "P04-vba-explicit", project: "Demo", first: "vBa", second: "Provider", known: true, refs: []string{"VBA"}, want: []diagnostic.Code{"compile.module-reference-name-conflict"}},
		{id: "P04-project-vba", project: "VBA", first: "Caller", second: "Provider", known: true, refs: []string{"vba"}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			inputs := []ModuleInput{{tc.first, proofCaller, false}, {tc.second, proofProvider, true}}
			var p *Project
			var err error
			if tc.known {
				p, err = NewProjectWithReferenceNames(tc.project, inputs, tc.refs)
			} else {
				p, err = NewProject(tc.project, inputs)
			}
			if err != nil {
				t.Fatal(err)
			}
			r, proof, err := inspectTwoModuleStructure(p)
			if err != nil {
				t.Fatal(err)
			}
			assertStructureResultUnchanged(t, p, r)
			var got []diagnostic.Code
			for _, v := range r.Violations {
				got = append(got, v.Code)
				if v.Span.HasLocation() || v.Previous.HasLocation() {
					t.Fatal("logical name gained a location")
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("violations=%v want=%v", got, tc.want)
			}
			pending := []int{tc.lengthPending, tc.distinctPending, tc.ownPending, tc.refPending, tc.refDistinctPending}
			for rule, want := range pending {
				if proof.rules[rule].pending != want {
					t.Fatalf("rule %d pending=%d want=%d", rule, proof.rules[rule].pending, want)
				}
			}
			if proof.rules[moduleLength].checked != 2-tc.lengthPending || proof.rules[moduleDistinct].checked != 2-tc.distinctPending || proof.rules[moduleProjectConflict].checked != 2-tc.ownPending {
				t.Fatalf("rule execution not recorded: %+v", proof.rules)
			}
			wantRefChecked := 0
			if tc.known {
				wantRefChecked = 2 - tc.distinctPending
			}
			wantDistinctChecked := len(tc.refs)
			if tc.known {
				wantDistinctChecked -= tc.refDistinctPending
			}
			if proof.rules[moduleReferenceConflict].checked != wantRefChecked || proof.rules[referenceDistinct].checked != wantDistinctChecked {
				t.Fatalf("reference execution not recorded: %+v", proof.rules)
			}
			var recorded []diagnostic.Code
			for _, rule := range proof.rules {
				for _, v := range rule.violations {
					recorded = append(recorded, v.Code)
				}
			}
			slices.Sort(recorded)
			slices.Sort(got)
			if !slices.Equal(recorded, got) {
				t.Fatalf("proof lost violations: %v vs %v", recorded, got)
			}
			origin := "unknown"
			if tc.known {
				origin = "caller-complete-name-set"
			}
			if proof.projectIdentity != p.identity || proof.projectName != tc.project || proof.specification != BodySpecification || proof.referenceOrigin != origin || !slices.Equal(proof.referenceNames, tc.refs) || !proof.standardLibraryPending || !proof.directHostPending || !proof.generalStructurePending {
				t.Fatalf("input provenance/promoted unknowns: %+v", proof)
			}
			for i, m := range proof.modules {
				if m.snapshot != p.modules[i].source || m.name != inputs[i].Name || m.nameOrigin != "caller-logical-name" || m.kindOrigin != "caller-standard-module-body" || m.nameSite.HasLocation() || m.attributesKnownEmpty != inputs[i].AttributesKnownEmpty {
					t.Fatalf("module provenance: %+v", m)
				}
			}
			if !slices.Contains(gapCodes(r.Modules[0].Result), "compile.context") {
				t.Fatal("unknown attributes lost")
			}
		})
	}
}

func assertStructureResultUnchanged(t *testing.T, p *Project, got ProjectResult) {
	t.Helper()
	want, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	// Resolver closures are fresh on every ordinary inspection and Go cannot
	// compare non-nil functions. Compare all stored facts/IR/diagnostics instead.
	got.Modules = slices.Clone(got.Modules)
	for i := range got.Modules {
		got.Modules[i].Result.qualifiedLong = nil
		want.Modules[i].Result.qualifiedLong = nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("private inspection changed ordinary result")
	}
	if len(got.Gaps) != 2 || got.Gaps[0].Code != "compile.project-checks-unverified" || got.Gaps[1].Code != "compile.references-unverified" || got.ir.complete() {
		t.Fatal("project gaps promoted")
	}
}

func TestStructureProofSnapshotAndExportOrigins(t *testing.T) {
	for _, export := range []bool{false, true} {
		text := proofCaller
		if export {
			text = "\ufeffAttribute VB_Name = \"Caller\"\r\n" + strings.ReplaceAll(text, "\n", "\r\n")
		}
		makeProject := func() *Project {
			var p *Project
			var err error
			if export {
				p, err = NewProjectFromStandardExports("Demo", []string{text, text})
			} else {
				p, err = NewProject("Demo", []ModuleInput{{"Caller", text, false}, {"Caller", text, false}})
			}
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		p, other := makeProject(), makeProject()
		r, proof, err := inspectTwoModuleStructure(p)
		if err != nil {
			t.Fatal(err)
		}
		assertStructureResultUnchanged(t, p, r)
		if len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-module" {
			t.Fatal(r.Violations)
		}
		if proof.modules[0].snapshot == proof.modules[1].snapshot || proof.modules[0].snapshot == other.modules[0].source || proof.projectIdentity == other.identity {
			t.Fatal("separate identities merged")
		}
		for i, m := range proof.modules {
			if m.snapshot != p.modules[i].source || m.snapshot.Text() != text || m.nameSite.HasLocation() != export || m.attributesKnownEmpty {
				t.Fatal("snapshot/attribute provenance lost")
			}
			if export {
				start, end := m.nameSite.Bounds()
				if m.nameOrigin != "cst-vb-name" || m.kindOrigin != "caller-standard-module-export" || m.nameSite.Source() != m.snapshot || start != 24 || end != 30 {
					t.Fatalf("export site=%+v", m)
				}
			}
		}
		if r.Violations[0].Span != proof.modules[1].nameSite || r.Violations[0].Previous != proof.modules[0].nameSite || !reflect.DeepEqual(proof.rules[moduleDistinct].violations, r.Violations) {
			t.Fatal("violation origin detached")
		}
		_, again, err := inspectTwoModuleStructure(p)
		if err != nil || !reflect.DeepEqual(proof, again) {
			t.Fatal("repeated inspection changed proof")
		}
		// Swapping the submitted order must swap the snapshot evidence, not merge it.
		p.modules[0], p.modules[1] = p.modules[1], p.modules[0]
		_, swapped, err := inspectTwoModuleStructure(p)
		if err != nil || swapped.modules[0].snapshot != proof.modules[1].snapshot || swapped.modules[1].snapshot != proof.modules[0].snapshot {
			t.Fatal("module order lost")
		}
	}
}

func TestStructureProofCallAndBodyIndependence(t *testing.T) {
	for _, tc := range []struct {
		id, caller, provider, violation, gap string
		known, attributes, checked           bool
		calls                                int
	}{
		{"T01-unknown", proofCaller, proofProvider, "", "compile.call-lookup-unverified", false, true, false, 0},
		{"T01-vba", proofCaller, proofProvider, "", "", true, true, true, 1},
		{"T02-arity", strings.ReplaceAll(proofCaller, "Calculate(x)", "Calculate(x, 2)"), proofProvider, "compile.argument-count", "", true, true, false, 1},
		{"T03-byref", strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(proofCaller, "As Long", "As String"), "x = 1", "x = \"1\""), "x = Provider.Calculate(x)", "Call Provider.Calculate(x)"), strings.ReplaceAll(proofProvider, "ByVal", "ByRef"), "compile.argument-type", "compile.call-arguments-unverified", true, true, false, 1},
		{"T07-callee", proofCaller, strings.ReplaceAll(proofProvider, "    Calculate = n", "    Const extra = 1\n    Calculate = n"), "", "", true, true, true, 1},
		{"attributes-unknown", proofCaller, proofProvider, "", "compile.call-lookup-unverified", true, false, false, 0},
	} {
		t.Run(tc.id, func(t *testing.T) {
			inputs := []ModuleInput{{"Caller", tc.caller, tc.attributes}, {"Provider", tc.provider, tc.attributes}}
			p, err := NewProject("Demo", inputs)
			if tc.known {
				p, err = NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
			}
			if err != nil {
				t.Fatal(err)
			}
			r, proof, err := inspectTwoModuleStructure(p)
			if err != nil {
				t.Fatal(err)
			}
			assertStructureResultUnchanged(t, p, r)
			c := r.Modules[0].Result
			if len(c.Calls) != tc.calls || len(r.Violations) != 0 {
				t.Fatalf("calls=%d structure=%v", len(c.Calls), r.Violations)
			}
			if tc.calls > 0 {
				call := c.Calls[0]
				if call.ArgumentsChecked != tc.checked || call.Span.Source() != proof.modules[0].snapshot || call.Declaration.Span.Source() != proof.modules[1].snapshot {
					t.Fatal("call signature proof changed")
				}
			}
			if tc.violation != "" && !slices.Contains(codes(c), diagnostic.Code(tc.violation)) {
				t.Fatalf("missing violation %s: %v", tc.violation, codes(c))
			}
			if tc.violation == "" && len(c.Violations) != 0 {
				t.Fatal(c.Violations)
			}
			if tc.gap != "" && !slices.Contains(gapCodes(c), diagnostic.Code(tc.gap)) {
				t.Fatalf("missing gap %s: %v", tc.gap, gapCodes(c))
			}
			if tc.id == "T07-callee" && (r.Modules[1].Result.ir.coverage.complete() || !slices.Contains(gapCodes(r.Modules[1].Result), "compile.function-result-unverified")) {
				t.Fatal("callee body promoted by caller binding")
			}
			if tc.id == "T01-vba" && (!c.ir.coverage.complete() || !r.Modules[1].Result.ir.coverage.complete()) {
				t.Fatal("expected narrow module IR facts missing")
			}
			if !proof.generalStructurePending || !proof.standardLibraryPending || !proof.directHostPending {
				t.Fatal("binding promoted structure")
			}
		})
	}
}

func TestStructureProofOwnsReferencesAndRejectsOtherCounts(t *testing.T) {
	refs := []string{"VBA"}
	p, err := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Caller", proofCaller, true}, {"Provider", proofProvider, true}}, refs)
	if err != nil {
		t.Fatal(err)
	}
	refs[0] = "Caller"
	_, proof, err := inspectTwoModuleStructure(p)
	if err != nil {
		t.Fatal(err)
	}
	proof.referenceNames[0] = "Provider"
	_, again, err := inspectTwoModuleStructure(p)
	if err != nil || !slices.Equal(again.referenceNames, []string{"VBA"}) {
		t.Fatal("reference storage aliased")
	}
	for _, count := range []int{0, 1, 3} {
		bad := &Project{modules: make([]projectModule, count)}
		if _, _, err := inspectTwoModuleStructure(bad); err == nil {
			t.Fatalf("accepted %d modules", count)
		}
	}
	if _, _, err := inspectTwoModuleStructure(nil); err == nil {
		t.Fatal("accepted nil project")
	}
}

func TestStructureProofDifferentSourceOrderAndRevision(t *testing.T) {
	inputs := []ModuleInput{{"Caller", proofCaller, true}, {"Provider", proofProvider, true}}
	p, err := NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
	if err != nil {
		t.Fatal(err)
	}
	r, proof, err := inspectTwoModuleStructure(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Modules[0].Result.Calls) != 1 {
		t.Fatal("missing base call")
	}
	p.modules[0], p.modules[1] = p.modules[1], p.modules[0]
	swapped, swappedProof, err := inspectTwoModuleStructure(p)
	if err != nil {
		t.Fatal(err)
	}
	assertStructureResultUnchanged(t, p, swapped)
	if swappedProof.modules[0] != proof.modules[1] || swappedProof.modules[1] != proof.modules[0] || len(swapped.Modules[1].Result.Calls) != 1 {
		t.Fatal("order or source ownership changed")
	}
	call := swapped.Modules[1].Result.Calls[0]
	if call.Span.Source() != proof.modules[0].snapshot || call.Declaration.Span.Source() != proof.modules[1].snapshot || !call.ArgumentsChecked {
		t.Fatal("swapped call lost source identity")
	}
	inputs[0].Text = strings.ReplaceAll(proofCaller, "x = 1", "x = 2")
	revised, err := NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
	if err != nil {
		t.Fatal(err)
	}
	_, revision, err := inspectTwoModuleStructure(revised)
	if err != nil {
		t.Fatal(err)
	}
	if revision.projectIdentity == proof.projectIdentity || revision.modules[0].snapshot == proof.modules[0].snapshot || revision.modules[0].snapshot.Text() != inputs[0].Text {
		t.Fatal("old proof reused for revised source")
	}
}

func TestStructureProofViolationAndGapsCoexist(t *testing.T) {
	p, err := NewProject("Demo", []ModuleInput{
		{"dEMO", body("Dim x As Long\nDim X As Long\nDim other As ExternalType\n"), false},
		{"Provider", proofProvider, true},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, proof, err := inspectTwoModuleStructure(p)
	if err != nil {
		t.Fatal(err)
	}
	assertStructureResultUnchanged(t, p, r)
	if len(proof.rules[moduleProjectConflict].violations) != 1 || proof.rules[moduleReferenceConflict].pending != 2 || proof.rules[referenceDistinct].pending != 1 || !slices.Contains(codes(r.Modules[0].Result), "compile.duplicate-local") || !slices.Contains(gapCodes(r.Modules[0].Result), "compile.type-lookup-unverified") || !slices.Contains(gapCodes(r.Modules[0].Result), "compile.context") {
		t.Fatal("positive violations or independent gaps lost")
	}
}

func TestStructureProofUncertainExportName(t *testing.T) {
	text := "Attribute VB_Name = \"Caller\"\nAttribute VB_Name = \"Other\"\n" + proofCaller
	p, err := NewProjectFromStandardExports("Demo", []string{text, "Attribute VB_Name = \"Provider\"\n" + proofProvider})
	if err != nil {
		t.Fatal(err)
	}
	r, proof, err := inspectTwoModuleStructure(p)
	if err != nil {
		t.Fatal(err)
	}
	assertStructureResultUnchanged(t, p, r)
	m := proof.modules[0]
	if m.name != "" || m.nameOrigin != "unverified-export-name" || m.nameSite.HasLocation() || proof.rules[moduleLength].pending != 1 || proof.rules[moduleDistinct].pending != 1 || len(r.Violations) != 0 || !hasExportGap(r.Modules[0].Result, "compile.export-name-unverified") {
		t.Fatal("ambiguous header became identity evidence")
	}
}
