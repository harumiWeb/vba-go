package compile

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

// D01..06 are specification-derived finite body expectations, not Microsoft
// observations. The independent contract records their boundary and provenance.
func TestTwoModuleDependenciesFiniteBodies(t *testing.T) {
	for _, tc := range []struct {
		id                       string
		refs                     []string
		literal, newline, prefix string
		swap, rename             bool
	}{
		{id: "D01-empty", literal: "0", newline: "\n"},
		{id: "D01-vba", refs: []string{"VBA"}, literal: "32767", newline: "\n"},
		{id: "D01-names-only", refs: []string{"VBA", "ExternalLib"}, literal: "1", newline: "\n"},
		{id: "D02-layout", refs: []string{"VBA"}, literal: "1", newline: "\r\n", prefix: "\ufeff' 日本語😀\n"},
		{id: "D02-order", refs: []string{"VBA"}, literal: "1", newline: "\n", swap: true},
		{id: "D02-identifiers", refs: []string{"VBA"}, literal: "1", newline: "\n", rename: true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			caller := strings.ReplaceAll(proofCaller, "x = 1", "x = "+tc.literal)
			provider := proofProvider
			if tc.rename {
				rename := strings.NewReplacer("Provider", "sUpPlIeR", "Calculate", "Result", " x", " localValue", "(x)", "(localValue)", "Probe", "Entry")
				caller, provider = rename.Replace(caller), rename.Replace(provider)
			}
			inputs := []ModuleInput{{"Caller", strings.ReplaceAll(tc.prefix+caller, "\n", tc.newline), true}, {"Provider", strings.ReplaceAll(tc.prefix+provider, "\n", tc.newline), true}}
			if tc.rename {
				inputs[1].Name = "Supplier"
			}
			if tc.swap {
				inputs[0], inputs[1] = inputs[1], inputs[0]
			}
			p, err := NewProjectWithReferenceNames("Demo", inputs, tc.refs)
			if err != nil {
				t.Fatal(err)
			}
			r, proof, err := inspectTwoModuleChecks(p)
			if err != nil {
				t.Fatal(err)
			}
			assertStructureResultUnchanged(t, p, r)
			d := proof.dependencies
			want := []string{"external-types", "external-members-signatures", "host-values", "environment-conditions", "locale-operations"}
			if !d.nameSetRequired || !slices.Equal(d.unused, want) || len(d.pending) != 0 {
				t.Fatalf("finite non-use evidence: %+v", d)
			}
			if len(proof.projectGaps) != 2 || len(proof.pending) != 8 || proof.projectIdentity != p.identity {
				t.Fatal("body claim discharged independent project obligations")
			}
			for _, a := range d.audited {
				for _, site := range a.sites {
					assertDependencySource(t, p, site)
				}
				for _, b := range a.bindings {
					assertDependencySource(t, p, b.declaration)
				}
			}
			_, again, err := inspectTwoModuleChecks(p)
			if err != nil || !reflect.DeepEqual(d, again.dependencies) {
				t.Fatal("reinspection changed evidence")
			}
			other, _ := NewProjectWithReferenceNames("Demo", inputs, tc.refs)
			_, revision, err := inspectTwoModuleChecks(other)
			if err != nil || revision.projectIdentity == proof.projectIdentity || revision.modules[0].input.source == proof.modules[0].input.source ||
				revision.dependencies.audited[0].sites[0].Source() == d.audited[0].sites[0].Source() {
				t.Fatal("identical bytes merged project/source identities")
			}
		})
	}
}

func assertDependencySource(t *testing.T, p *Project, site source.Span) {
	t.Helper()
	for _, m := range p.modules {
		if site.HasLocation() && site.Source() == m.source {
			start, end := site.Bounds()
			if start >= 0 && end >= start && end <= len(m.source.Text()) {
				return
			}
		}
	}
	t.Fatalf("dependency site detached from source: %+v", site)
}

func TestTwoModuleDependenciesAuditSites(t *testing.T) {
	p, _ := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Caller", proofCaller, true}, {"Provider", proofProvider, true}}, []string{"VBA"})
	_, proof, err := inspectTwoModuleChecks(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		kind  string
		sites [][3]int // Submitted module index, original byte start/end.
	}{
		{"builtin-long-types", [][3]int{{0, 48, 52}, {1, 53, 57}, {1, 62, 66}}},
		{"small-integer-let", [][3]int{{0, 57, 58}, {0, 61, 62}}},
		{"project-function-signature", [][3]int{{0, 71, 79}, {0, 80, 89}, {1, 32, 41}, {1, 48, 49}, {1, 62, 66}}},
		{"local-byval-actual", [][3]int{{0, 90, 91}, {1, 48, 49}}},
		{"callee-parameter-result-let", [][3]int{{1, 71, 80}, {1, 83, 84}}},
	} {
		i := slices.IndexFunc(proof.dependencies.audited, func(a dependencyAudit) bool { return a.kind == want.kind })
		if i < 0 {
			t.Fatal("missing dependency requirement", want.kind)
		}
		a := proof.dependencies.audited[i]
		if len(a.sites) != len(want.sites) {
			t.Fatal("missing source sites", want.kind)
		}
		for j, w := range want.sites {
			start, end := a.sites[j].Bounds()
			if a.sites[j].Source() != p.modules[w[0]].source || start != w[1] || end != w[2] {
				t.Fatalf("%s source site %d: %d..%d", want.kind, j, start, end)
			}
		}
	}
}

func TestTwoModuleDependenciesPending(t *testing.T) {
	for _, tc := range []struct {
		id, caller, provider                          string
		refs                                          []string
		unknown, attributesUnknown, export, condition bool
		first, second                                 string
		providerAttributesUnknown                     bool
	}{
		{id: "D03-unknown-references", unknown: true},
		{id: "D03-reference-collision", refs: []string{"VBA", "pROVIDER"}},
		{id: "D03-reference-duplicate", refs: []string{"VBA", "vba"}},
		{id: "D03-foreign-reference", refs: []string{"外国語"}},
		{id: "D03-attributes", attributesUnknown: true},
		{id: "D03-provider-attributes", providerAttributesUnknown: true},
		{id: "D03-duplicate-module", second: "cALLER"},
		{id: "D03-own-name", first: "dEMO"},
		{id: "D03-export", export: true},
		{id: "D04-boundary", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = 32768")},
		{id: "D04-negative", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = -1")},
		{id: "D04-extra-legal-statement", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = 2\n    x = 1")},
		{id: "D04-extra-procedure", provider: proofProvider + "Public Sub Other()\nEnd Sub\n"},
		{id: "D04-duplicate-local", caller: strings.ReplaceAll(proofCaller, "Dim x As Long", "Dim x As Long\n    Dim X As Long")},
		{id: "D04-unknown-attribute", provider: "Attribute VB_Unknown = True\n" + proofProvider},
		{id: "D04-recovery", caller: strings.ReplaceAll(proofCaller, "Calculate(x)", "Calculate(x")},
		{id: "D04-colon", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = 1 : x = 2")},
		{id: "D04-continuation", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = 1 _\n + 2")},
		{id: "D05-unknown-actual", caller: strings.ReplaceAll(proofCaller, "Calculate(x)", "Calculate(y)")},
		{id: "D05-unknown-target", caller: strings.ReplaceAll(proofCaller, "x = 1", "y = 1")},
		{id: "D05-unknown-call", caller: strings.ReplaceAll(proofCaller, "Provider.Calculate", "Unknown.Calculate")},
		{id: "D05-reference-call", caller: strings.ReplaceAll(proofCaller, "Provider.Calculate", "ExternalLib.Calculate"), refs: []string{"VBA", "ExternalLib"}},
		{id: "D05-standard-library", caller: strings.ReplaceAll(proofCaller, "Provider.Calculate(x)", "VBA.CLng(x)")},
		{id: "D05-callee-hole", provider: strings.ReplaceAll(proofProvider, "    Calculate = n", "    Const extra = 1\n    Calculate = n")},
		{id: "D05-callee-operand", provider: strings.ReplaceAll(proofProvider, "Calculate = n", "Calculate = unknownValue")},
		{id: "D05-callee-external", provider: strings.ReplaceAll(proofProvider, "Calculate = n", "Calculate = ExternalLib.Value(n)"), refs: []string{"VBA", "ExternalLib"}},
		{id: "D05-type-mismatch", caller: strings.ReplaceAll(strings.ReplaceAll(proofCaller, "As Long", "As String"), "x = 1", "x = \"1\"")},
		{id: "D05-external-type-unknown", caller: strings.ReplaceAll(proofCaller, "As Long", "As Widget")},
		{id: "D05-byref", provider: strings.ReplaceAll(proofProvider, "ByVal", "ByRef")},
		{id: "D05-arity", caller: strings.ReplaceAll(proofCaller, "Calculate(x)", "Calculate(x, 2)")},
		{id: "D06-host-value", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = Application.Value")},
		{id: "D06-locale-conversion", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = CLng(\"1,5\")")},
		{id: "D06-conditional-unknown", caller: "#If HOSTFLAG Then\n" + proofCaller + "#End If\n"},
		{id: "D06-conditional-known", caller: "#If HOSTFLAG Then\n" + proofCaller + "#End If\n", condition: true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			caller, provider := tc.caller, tc.provider
			if caller == "" {
				caller = proofCaller
			}
			if provider == "" {
				provider = proofProvider
			}
			first, second := tc.first, tc.second
			if first == "" {
				first = "Caller"
			}
			if second == "" {
				second = "Provider"
			}
			inputs := []ModuleInput{{first, caller, !tc.attributesUnknown}, {second, provider, !tc.providerAttributesUnknown}}
			refs := tc.refs
			if refs == nil {
				refs = []string{"VBA"}
			}
			p, err := NewProjectWithReferenceNames("Demo", inputs, refs)
			if tc.unknown {
				p, err = NewProject("Demo", inputs)
			}
			if tc.export {
				p, err = NewProjectFromStandardExports("Demo", []string{"Attribute VB_Name = \"Caller\"\n" + caller, "Attribute VB_Name = \"Provider\"\n" + provider})
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.condition {
				p = withConditionalConstants(p, []conditionalConstant{{name: "HOSTFLAG", value: new(true), origin: conditionalOriginProject, precedenceKnown: true}})
				if !p.conditionalBooleans()["hostflag"] {
					t.Fatal("known project condition was not supplied")
				}
			}
			r, proof, err := inspectTwoModuleChecks(p)
			if err != nil {
				t.Fatal(err)
			}
			assertStructureResultUnchanged(t, p, r)
			if len(proof.dependencies.unused) != 0 || len(proof.dependencies.pending) == 0 {
				t.Fatalf("unresolved input promoted: %+v", proof.dependencies)
			}
			for _, a := range proof.dependencies.pending {
				for _, site := range a.sites {
					assertDependencySource(t, p, site)
				}
			}
		})
	}
}

func TestTwoModuleDependenciesKnownExternalType(t *testing.T) {
	// A real positive external type-binding fact is not an illegal program and
	// cannot be called unused simply because the IR has no executable type op.
	caller := strings.ReplaceAll(proofCaller, "Dim x As Long", "Dim external As Widget\n    Dim x As Long")
	p, _ := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Caller", caller, true}, {"Provider", proofProvider, true}}, []string{"ExternalLib"})
	p = p.withTypeMetadata(externalTypeMetadata{references: []externalTypeReference{{name: "ExternalLib", identity: "test-lib", priority: 1,
		modulesComplete: true, modules: []externalModule{{name: "Widget", identity: "test-widget", kind: externalClass}}}}})
	r, proof, err := inspectTwoModuleChecks(p)
	if err != nil {
		t.Fatal(err)
	}
	assertStructureResultUnchanged(t, p, r)
	if len(r.Modules[0].Result.typeBindings) != 1 || len(r.Modules[0].Result.Violations) != 0 || len(proof.dependencies.unused) != 0 {
		t.Fatal("external type was rejected or called unused")
	}
}
