package compile

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// ET01-10/14: expectations precede the implementation in the design record and
// derive from the pinned 5.6.10 tiers and 5.6.16.7 classifications. All metadata
// is synthetic; no reference installation, observed result or host is implied.
func syntheticTypeMetadata() externalTypeMetadata {
	return externalTypeMetadata{references: []externalTypeReference{
		{name: "AlphaLib", identity: "synthetic:alpha:v1", priority: 1, modulesComplete: true, typeMembersKnownEmpty: true},
		{name: "BetaLib", identity: "synthetic:beta:v1", priority: 2, modulesComplete: true, typeMembersKnownEmpty: true,
			modules: []externalModule{{"ExternalType", "beta:class:1", externalClass}}},
	}}
}

func externalProject(t *testing.T, modules []ModuleInput, names []string, metadata *externalTypeMetadata) *Project {
	t.Helper()
	p, err := NewProjectWithReferenceNames("ExperimentProject", modules, names)
	if err != nil {
		t.Fatal(err)
	}
	if metadata != nil {
		p = p.withTypeMetadata(*metadata)
	}
	return p
}

func checkExternal(t *testing.T, p *Project) ProjectResult {
	t.Helper()
	r, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	if r.ir == nil || r.ir.complete() || len(r.Gaps) == 0 {
		t.Fatal("Name binding must not establish whole-project/IR validity")
	}
	return r
}

func TestExternalTypeMetadataDecisions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		change    func(*externalTypeMetadata)
		bindingID string
		violation diagnostic.Code
		pending   bool
	}{
		{"ET01-unique", nil, "beta:class:1", "", false},
		{"ET03-incomplete-higher", func(m *externalTypeMetadata) { m.references[0].modulesComplete = false }, "", "", true},
		{"ET04-highest", func(m *externalTypeMetadata) {
			m.references[0].modules = []externalModule{{"EXTERNALtype", "alpha:class:1", externalClass}}
		}, "alpha:class:1", "", false},
		{"ET04-reverse-priority", func(m *externalTypeMetadata) {
			m.references[0].modules = []externalModule{{"ExternalType", "alpha:class:1", externalClass}}
			m.references[0].priority, m.references[1].priority = 2, 1
		}, "beta:class:1", "", false},
		{"ET04-array-order-irrelevant", func(m *externalTypeMetadata) { slices.Reverse(m.references) }, "beta:class:1", "", false},
		{"ET05-missing-order", func(m *externalTypeMetadata) { m.references[1].priority = 0 }, "", "", true},
		{"ET05-tied-order", func(m *externalTypeMetadata) { m.references[1].priority = 1 }, "", "", true},
		{"ET05-unknown-identity", func(m *externalTypeMetadata) { m.references[1].identity = "" }, "", "", true},
		{"ET05-repeated-identity", func(m *externalTypeMetadata) { m.references[1].identity = m.references[0].identity }, "", "", true},
		{"ET05-reference-mismatch", func(m *externalTypeMetadata) { m.references[1].name = "OtherLib" }, "", "", true},
		{"ET05-foreign-reference-spelling", func(m *externalTypeMetadata) { m.references[0].name = "ALPHALİB" }, "", "", true},
		{"ET05-missing-reference", func(m *externalTypeMetadata) { m.references = m.references[1:] }, "", "", true},
		{"ET05-repeated-reference", func(m *externalTypeMetadata) { m.references[1].name = "AlphaLib" }, "", "", true},
		{"ET06-incomplete-selected", func(m *externalTypeMetadata) { m.references[1].modulesComplete = false }, "", "", true},
		{"ET06-repeated-declaration-identity", func(m *externalTypeMetadata) {
			m.references[1].modules = append(m.references[1].modules, m.references[1].modules[0])
		}, "", "", true},
		{"ET06-unknown-declaration-identity", func(m *externalTypeMetadata) { m.references[1].modules[0].identity = "" }, "", "", true},
		{"ET06-unknown-classification", func(m *externalTypeMetadata) { m.references[1].modules[0].kind = 0 }, "", "", true},
		{"ET07-same-tier-ambiguity", func(m *externalTypeMetadata) {
			m.references[1].modules = append(m.references[1].modules, externalModule{"EXTERNALtype", "beta:class:2", externalClass})
		}, "", "compile.ambiguous-type", false},
		{"ET07-incomplete-ambiguity", func(m *externalTypeMetadata) {
			m.references[1].modules = append(m.references[1].modules, externalModule{"ExternalType", "beta:class:2", externalClass})
			m.references[1].modulesComplete = false
		}, "", "", true},
		{"ET08-procedural-not-type", func(m *externalTypeMetadata) { m.references[1].modules[0].kind = externalProcedural }, "", "compile.not-a-type", false},
		{"ET08-procedural-wins-lower-class", func(m *externalTypeMetadata) {
			m.references[0].modules = []externalModule{{"ExternalType", "alpha:module:1", externalProcedural}}
		}, "", "compile.not-a-type", false},
		{"ET09-proved-absence", func(m *externalTypeMetadata) { m.references[1].modules = nil }, "", "compile.type-not-found", false},
		{"ET10-unknown-final-tier", func(m *externalTypeMetadata) {
			m.references[1].modules = nil
			m.references[0].typeMembersKnownEmpty = false
		}, "", "", true},
		{"ET14-lower-incomplete", func(m *externalTypeMetadata) {
			m.references[0].modules = []externalModule{{"ExternalType", "alpha:class:1", externalClass}}
			m.references[1].modulesComplete = false
			m.references[0].typeMembersKnownEmpty = false
		}, "alpha:class:1", "", false},
		{"ET14-higher-type-members-unknown", func(m *externalTypeMetadata) {
			m.references[0].typeMembersKnownEmpty = false
		}, "beta:class:1", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata := syntheticTypeMetadata()
			if tc.change != nil {
				tc.change(&metadata)
			}
			p := externalProject(t, []ModuleInput{{"Consumer", body("Dim x As eXternalType\n"), true}}, []string{"BetaLib", "AlphaLib"}, &metadata)
			r := checkExternal(t, p).Modules[0].Result
			if (len(r.typeBindings) == 1) != (tc.bindingID != "") || len(r.typeBindings) > 1 {
				t.Fatalf("bindings = %+v", r.typeBindings)
			}
			if tc.bindingID != "" {
				b := r.typeBindings[0]
				if b.declarationID != tc.bindingID || b.typ.Text != "eXternalType" || b.local.Text != "x" {
					t.Fatalf("wrong declaration/source identity: %+v", b)
				}
				ref := metadata.references[slices.IndexFunc(metadata.references, func(ref externalTypeReference) bool { return ref.identity == b.referenceID })]
				if b.referenceName != ref.name || b.priority != ref.priority {
					t.Fatalf("lost reference provenance/precedence: %+v", b)
				}
			}
			want := []diagnostic.Code(nil)
			if tc.violation != "" {
				want = []diagnostic.Code{tc.violation}
			}
			if !slices.Equal(codes(r), want) || slices.Contains(gapCodes(r), "compile.type-lookup-unverified") != tc.pending || !slices.Contains(gapCodes(r), "compile.unsupported-type") || r.ir.coverage.complete() {
				t.Fatalf("violations=%v gaps=%v", codes(r), gapCodes(r))
			}
			for _, v := range r.Violations {
				start, end := v.Span.Bounds()
				if v.Span.Source() != p.modules[0].source || v.Span.Source().Text()[start:end] != "eXternalType" || v.Previous.HasLocation() {
					t.Fatal("Type violation must retain source use without inventing an external source span")
				}
			}
		})
	}
}

func TestExternalTypeMissingInputs(t *testing.T) {
	metadata := syntheticTypeMetadata()
	modules := []ModuleInput{{"Consumer", body("Dim x As ExternalType\n"), true}}
	unknown, err := NewProject("ExperimentProject", modules)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*Project{
		unknown,
		unknown.withTypeMetadata(metadata),
		externalProject(t, modules, []string{"AlphaLib", "BetaLib"}, nil),
		externalProject(t, modules, []string{"BetaLib"}, &metadata),
		externalProject(t, modules, []string{"AlphaLib", "aLPHALib"}, &metadata),
		externalProject(t, modules, []string{"ExperimentProject", "BetaLib"}, &metadata),
		externalProject(t, modules, []string{"Consumer", "BetaLib"}, &metadata),
	} {
		r := checkExternal(t, p).Modules[0].Result
		if len(r.typeBindings) != 0 || len(r.Violations) != 0 || !slices.Contains(gapCodes(r), "compile.type-lookup-unverified") {
			t.Fatalf("incomplete input fabricated a result: %+v", r)
		}
	}
}

func TestExternalTypeSourceTiers(t *testing.T) {
	for _, tc := range []struct {
		name, text, module, other string
		attributes                bool
		binding                   bool
		violation                 diagnostic.Code
	}{
		{"ET08-project", body("Dim x As ExperimentProject\n"), "Consumer", "", true, false, "compile.not-a-type"},
		{"ET08-module", body("Dim x As Consumer\n"), "Consumer", "", true, false, "compile.not-a-type"},
		{"ET08-reference-project", body("Dim x As BetaLib\n"), "Consumer", "", true, false, "compile.not-a-type"},
		{"ET08-module-shadows-class", body("Dim x As ExternalType\n"), "ExternalType", "", true, false, "compile.not-a-type"},
		{"ET11-enclosing-UDT", "Option Explicit\nPrivate Type ExternalType\nx As Long\nEnd Type\nSub Calculate()\nDim x As ExternalType\nEnd Sub\n", "Consumer", "", true, false, ""},
		{"ET11-other-Enum", body("Dim x As ExternalType\n"), "Consumer", "Option Explicit\nPublic Enum ExternalType\nMember = 1\nEnd Enum\n", true, false, ""},
		{"ET11-unknown-module", "Option Explicit\nConst Unknown As Long = 1\nSub Calculate()\nDim x As ExternalType\nEnd Sub\n", "Consumer", "", true, false, ""},
		{"ET11-unknown-attributes", body("Dim x As ExternalType\n"), "Consumer", "", false, false, ""},
		{"ET11-recovery", body("Dim x As ExternalType\nx =\n"), "Consumer", "", true, false, "compile.syntax.missing-let-expression"},
		{"ET12-local", body("Dim ExternalType As Long\nDim x As ExternalType\n"), "Consumer", "", true, true, ""},
		{"ET12-later-local", body("Dim x As ExternalType\nDim ExternalType As Long\n"), "Consumer", "", true, true, ""},
		{"ET12-parameter", "Option Explicit\nSub Calculate(ByVal ExternalType As Long)\nDim x As ExternalType\nEnd Sub\n", "Consumer", "", true, true, ""},
		{"ET12-procedure", body("Dim x As ExternalType\n") + "Sub ExternalType()\nEnd Sub\n", "Consumer", "", true, true, ""},
		{"QV09-public-variable", "Option Explicit\nPublic ExternalType As Long\nSub Calculate()\nDim x As ExternalType\nEnd Sub\n", "Consumer", "", true, true, ""},
		{"ET12-local-constant", body("Const ExternalType As Long = 1\nDim x As ExternalType\n"), "Consumer", "", true, true, ""},
		{"ET12-implicit-mode", "Sub Calculate()\nDim x As ExternalType\nEnd Sub\n", "Consumer", "", true, true, ""},
		{"ET13-qualified", body("Dim x As BetaLib.ExternalType\n"), "Consumer", "", true, false, ""},
		{"ET13-new", body("Dim x As New ExternalType\n"), "Consumer", "", true, false, ""},
		{"ET13-array", body("Dim x(1) As ExternalType\n"), "Consumer", "", true, false, ""},
		{"ET13-type-array", body("Dim x As ExternalType()\n"), "Consumer", "", true, false, ""},
		{"ET13-fixed-length", body("Dim x As ExternalType * 8\n"), "Consumer", "", true, false, ""},
		{"ET13-foreign", body("Dim x As 外部型\n"), "Consumer", "", true, false, ""},
		{"ET13-built-in", body("Dim x As String\n"), "Consumer", "", true, false, ""},
		{"ET13-built-in-boolean", body("Dim x As Boolean\n"), "Consumer", "", true, false, ""},
		{"ET15-selected-neighbor", body("#If True Then\nDim selected As Long\n#Else\nDim excluded As Long\n#End If\nDim x As ExternalType\n"), "Consumer", "", true, true, ""},
		{"ET15-conditional-type-outside-shape", "Option Explicit\n#If True Then\nSub Calculate()\nDim x As ExternalType\nEnd Sub\n#Else\nSub Other()\nEnd Sub\n#End If\n", "Consumer", "", true, false, ""},
		{"ET15-excluded-unknown", "Option Explicit\n#If True Then\nSub Calculate()\nDim x As ExternalType\nEnd Sub\n#Else\nPublic Type ExternalType\nx As Long\nEnd Type\n#End If\n", "Consumer", "", true, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata := syntheticTypeMetadata()
			modules := []ModuleInput{{tc.module, tc.text, tc.attributes}}
			if tc.other != "" {
				modules = append(modules, ModuleInput{"Other", tc.other, true})
			}
			r := checkExternal(t, externalProject(t, modules, []string{"AlphaLib", "BetaLib"}, &metadata)).Modules[0].Result
			want := []diagnostic.Code(nil)
			if tc.violation != "" {
				want = []diagnostic.Code{tc.violation}
			}
			if (len(r.typeBindings) == 1) != tc.binding || !slices.Equal(codes(r), want) {
				t.Fatalf("bindings=%+v violations=%v gaps=%v", r.typeBindings, codes(r), gapCodes(r))
			}
			// BL01: these built-in locals now complete their local checks and
			// must never be sent through external type metadata lookup.
			if strings.HasPrefix(tc.name, "ET13-built-in") {
				if len(r.Gaps) != 0 || !r.ir.coverage.complete() {
					t.Fatalf("built-in local sent to external lookup: %+v", r)
				}
			} else if len(r.Gaps) == 0 {
				t.Fatal("unsupported type/shape coverage lost")
			}
		})
	}
}

func TestExternalTypeOwnershipAndOperations(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll(body("' 結果😀\nDim x As eXternalType\nx = 1\nCall x.Work\n"), "\n", nl)
		metadata := syntheticTypeMetadata()
		modules := []ModuleInput{{"Consumer", text, true}, {"Other", text, true}}
		p := externalProject(t, modules, []string{"AlphaLib", "BetaLib"}, &metadata)
		metadata.references[1].identity = "changed"
		metadata.references[1].modules[0].identity = "changed"
		metadata.references[1].modules[0].name = "Changed"
		for range 2 {
			r := checkExternal(t, p)
			for i, module := range r.Modules {
				local := module.Result
				if len(local.typeBindings) != 1 || len(local.Assignments)+len(local.ValueAssignments)+len(local.Calls)+len(local.Violations) != 0 {
					t.Fatalf("Name fact became a checked operation: %+v", local)
				}
				b := local.typeBindings[0]
				start, end := b.typ.Span.Bounds()
				if b.referenceID != "synthetic:beta:v1" || b.declarationID != "beta:class:1" || b.typ.Span.Source() != module.Source || b.local.Span.Source() != module.Source || text[start:end] != b.typ.Text || start != strings.Index(text, "eXternalType") {
					t.Fatal("Input copying, provenance or exact use span lost")
				}
				if i == 1 && b.typ.Span.Source() == r.Modules[0].Result.typeBindings[0].typ.Span.Source() {
					t.Fatal("Same-text modules must have distinct source identities")
				}
				if len(local.ir.procedures[0].operations) != 0 || len(local.ir.coverage.holes) != 2 || !slices.Contains(gapCodes(local), "compile.assignment-type") || !slices.Contains(gapCodes(local), "compile.call-lookup-unverified") {
					t.Fatal("Pending assignments/members must remain non-executable holes")
				}
			}
		}
	}
}

func TestExternalClosedFixtureWithExplicitMetadata(t *testing.T) {
	// Reuse the independent source unchanged. Its original metadata-free fixture
	// remains pending in TestSpecificationFixtures. This is a new synthetic closed
	// type-namespace input, not a new engine/reference observation of that fixture.
	text, err := os.ReadFile("../../conformance/fixtures/compile-single-module/sources/external-closed.bas")
	if err != nil {
		t.Fatal(err)
	}
	metadata := syntheticTypeMetadata()
	metadata.references[1].modules = nil
	p := externalProject(t, []ModuleInput{{"Main", string(text), true}}, []string{"AlphaLib", "BetaLib"}, &metadata)
	r := checkExternal(t, p).Modules[0].Result
	if !slices.Equal(codes(r), []diagnostic.Code{"compile.type-not-found"}) || !slices.Contains(gapCodes(r), "compile.unsupported-type") {
		t.Fatalf("%+v", r)
	}
}
