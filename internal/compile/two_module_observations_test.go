package compile

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// O01..O06 expectations are specified in the item177 observation contract.
// They concern finite facts and missing evidence, not a new compile verdict.
func TestTwoModuleObservationsPositiveFacts(t *testing.T) {
	for _, tc := range []struct {
		name, literal, prefix, newline string
		swap                           bool
	}{
		{"O01-zero", "0", "", "\n", false},
		{"O01-upper", "32767", "", "\n", false},
		{"O01-layout-order", "1", "\ufeff' 日本語😀\n", "\r\n", true},
		{"O01-role-names", "1", "", "\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inputs := []ModuleInput{{"Caller", strings.ReplaceAll(tc.prefix+strings.ReplaceAll(proofCaller, "x = 1", "x = "+tc.literal), "\n", tc.newline), true}, {"Provider", strings.ReplaceAll(tc.prefix+proofProvider, "\n", tc.newline), true}}
			if tc.name == "O01-role-names" {
				rename := strings.NewReplacer("Provider", "Supplier", "Calculate", "EchoLong", " x", " localValue", "(x)", "(localValue)", "Probe", "Entry", "ByVal n As", "ByVal value As", " = n", " = value")
				inputs[0].Text, inputs[1].Text, inputs[1].Name = rename.Replace(inputs[0].Text), rename.Replace(inputs[1].Text), "Supplier"
			}
			if tc.swap {
				inputs[0], inputs[1] = inputs[1], inputs[0]
			}
			p, _ := NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
			r, o, err := inspectTwoModuleObservations(p, []supplierDeclaration{{"library", "test supplier", "synthetic VBA present"}, {"host", "test supplier", "synthetic no interference"}})
			if err != nil {
				t.Fatal(err)
			}
			assertStructureResultUnchanged(t, p, r)
			if len(o.checks.pending) != 8 || len(o.checks.projectGaps) != 2 || len(r.Gaps) != 2 {
				t.Fatal("independent general gaps changed")
			}
			groups := map[string]bool{}
			for _, record := range append(slices.Clone(o.records), o.claims...) {
				groups[record.group] = true
				if record.context != o.context || record.section == "" || record.basis == "" {
					t.Fatal("record lost execution/specification/basis")
				}
				for _, site := range record.sites {
					assertDependencySource(t, p, site)
				}
				for _, binding := range record.bindings {
					assertDependencySource(t, p, binding.declaration)
				}
			}
			for _, group := range []string{"input-structure", "physical-shape", "declarations-signatures", "binding-types-assignment", "call-callee", "dependencies-attribution"} {
				if !groups[group] {
					t.Fatal("missing obligation group", group)
				}
			}
			if len(groups) != 6 {
				t.Fatal("unexpected group denominator")
			}
			for _, id := range []string{"two-submitted-sources", "project-plain-identifier", "module-0/full-source-shape", "module-1/full-source-shape", "module-0/role-signature", "module-1/role-signature", "builtin-long-types", "small-integer-let", "function-value-let", "project-function-signature", "local-byval-actual", "callee-parameter-result-let", "same-invocation"} {
				assertObservationState(t, o, id, observationChecked)
			}
			for _, id := range []string{"external-types", "external-members-signatures", "host-values", "environment-conditions", "locale-operations", "lower-reference-tiers-and-relative-order"} {
				assertObservationState(t, o, id, observationUnused)
			}
			// Five named procedure-tier uses, qualifier/member, call result,
			// integer value and three builtin type operands account for the input.
			counts := map[string]int{}
			for _, operand := range o.operands {
				counts[operand.tier]++
				if operand.context != o.context {
					t.Fatal("operand detached from invocation")
				}
				assertDependencySource(t, p, operand.use)
				if operand.declaration != (boundID{}) {
					assertDependencySource(t, p, operand.declaration.declaration)
				}
				if operand.tier == "project" {
					providerIndex := 1
					if tc.swap {
						providerIndex = 0
					}
					if operand.targetModule != p.modules[providerIndex].source {
						t.Fatal("qualifier selected different input module")
					}
				}
			}
			if !reflect.DeepEqual(counts, map[string]int{"procedure": 5, "project": 1, "selected-module": 1, "bound-call-result": 1, "literal-no-namespace": 1, "builtin-type-no-namespace": 3}) {
				t.Fatal("operand/tier inventory", counts)
			}
			assertObservationUnresolvedEnvironment(t, o)
			for i, m := range o.context.modules {
				if m.snapshot != p.modules[i].source || m.name != inputs[i].Name || m.snapshot.Text() != inputs[i].Text {
					t.Fatal("input order or original bytes lost")
				}
			}
			if o.context.projectIdentity != p.identity || o.context.specification != BodySpecification || o.structure.specification != o.checks.specification {
				t.Fatal("identity or pin detached")
			}
		})
	}
}

func assertObservationState(t *testing.T, o twoModuleObservations, id string, state observationState) {
	t.Helper()
	index := slices.IndexFunc(o.records, func(v finiteObservation) bool { return v.id == id })
	if index < 0 || o.records[index].state != state {
		t.Fatalf("%s expected %s; record index %d", id, state, index)
	}
}

func assertObservationUnresolvedEnvironment(t *testing.T, o twoModuleObservations) {
	t.Helper()
	for _, id := range []string{"standard-library-presence", "direct-host-environment", "environment-assertion-consistency", "host-noninterference", "remaining-structure-rules", "remaining-static-rules"} {
		assertObservationState(t, o, id, observationPending)
	}
	for _, c := range o.claims {
		if c.state != observationClaimed || c.context != o.context {
			t.Fatal("supplier declaration promoted")
		}
	}
}

func TestTwoModuleObservationsUnknownEmptyAndClaims(t *testing.T) {
	for _, known := range []bool{false, true} {
		for _, refs := range [][]string{nil, {"VBA"}, {"VBA", "ExternalLib"}} {
			p, _ := NewProject("Demo", []ModuleInput{{"Caller", proofCaller, true}, {"Provider", proofProvider, true}})
			if known {
				p.referenceNamesKnown, p.referenceNames = true, slices.Clone(refs)
			}
			r, o, err := inspectTwoModuleObservations(p, []supplierDeclaration{{"contradiction", "supplier", "library absent and present; host interferes and does not interfere"}})
			if err != nil {
				t.Fatal(err)
			}
			assertStructureResultUnchanged(t, p, r)
			assertObservationUnresolvedEnvironment(t, o)
			state := observationPending
			if known {
				state = observationChecked
			}
			assertObservationState(t, o, "reference-names-known", state)
			if len(o.checks.modules[0].calls) != map[bool]int{false: 0, true: 1}[known] {
				t.Fatal("unknown and explicit empty conflated")
			}
			if o.structure.referenceOrigin != o.checks.referenceOrigin || !slices.Equal(o.structure.referenceNames, o.checks.referenceNames) {
				t.Fatal("name evidence detached")
			}
		}
	}
}

func TestTwoModuleObservationsPendingAndViolations(t *testing.T) {
	for _, tc := range []struct {
		id, caller, provider, pending, first, second string
		refs                                         []string
		violation                                    diagnostic.Code
		attributesUnknown                            bool
	}{
		{id: "O03-attributes", pending: "module-0/attribute-basis", attributesUnknown: true},
		{id: "O03-callee-const", provider: strings.ReplaceAll(proofProvider, "    Calculate = n", "    Const extra = 1\n    Calculate = n"), pending: "callee-parameter-result-let"},
		{id: "O03-unknown-attribute", provider: "Attribute VB_Unknown = True\n" + proofProvider, pending: "module-1/full-source-shape"},
		{id: "O03-extra-legal", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = 1\n    x = 2"), pending: "module-0/normalized-subset"},
		{id: "O03-recovery", caller: strings.ReplaceAll(proofCaller, "Calculate(x)", "Calculate(x"), pending: "module-0/full-source-shape"},
		{id: "O03-directive", caller: "#If FLAG Then\n" + proofCaller + "#End If\n", pending: "module-0/full-source-shape"},
		{id: "O03-32768", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = 32768"), pending: "small-integer-let"},
		{id: "O03-member", caller: strings.ReplaceAll(proofCaller, "Provider.Calculate", "ExternalLib.Calculate"), refs: []string{"VBA", "ExternalLib"}, pending: "project-function-signature"},
		{id: "O03-locale", caller: strings.ReplaceAll(proofCaller, "x = 1", "x = CLng(\"1,5\")"), pending: "small-integer-let"},
		{id: "O04-reference-collision", refs: []string{"VBA", "Provider"}, violation: "compile.module-reference-name-conflict", pending: "project-function-signature"},
		{id: "O04-reference-duplicate", refs: []string{"VBA", "vba"}, violation: "compile.duplicate-reference-name", pending: "project-function-signature"},
		{id: "O04-module-duplicate", second: "cALLER", violation: "compile.duplicate-module", pending: "project-function-signature"},
		{id: "O04-project-collision", first: "dEMO", violation: "compile.module-project-name-conflict", pending: "project-function-signature"},
		{id: "O04-local-duplicate", caller: strings.ReplaceAll(proofCaller, "Dim x As Long", "Dim x As Long\n    Dim X As Long"), violation: "compile.duplicate-local", pending: "small-integer-let"},
		{id: "O04-arity", caller: strings.ReplaceAll(proofCaller, "Calculate(x)", "Calculate(x, 2)"), violation: "compile.argument-count", pending: "project-function-signature"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			caller, provider, first, second, refs := tc.caller, tc.provider, tc.first, tc.second, tc.refs
			if caller == "" {
				caller = proofCaller
			}
			if provider == "" {
				provider = proofProvider
			}
			if first == "" {
				first = "Caller"
			}
			if second == "" {
				second = "Provider"
			}
			if refs == nil {
				refs = []string{"VBA"}
			}
			p, _ := NewProjectWithReferenceNames("Demo", []ModuleInput{{first, caller, !tc.attributesUnknown}, {second, provider, true}}, refs)
			r, o, err := inspectTwoModuleObservations(p, nil)
			if err != nil {
				t.Fatal(err)
			}
			assertStructureResultUnchanged(t, p, r)
			assertObservationState(t, o, tc.pending, observationPending)
			assertObservationUnresolvedEnvironment(t, o)
			if len(o.checks.dependencies.unused) != 0 {
				t.Fatal("incomplete body called unused")
			}
			if tc.id == "O03-extra-legal" && !r.Modules[0].Result.ir.coverage.complete() {
				t.Fatal("IR-complete counterexample no longer exercises IR-complete boundary")
			}
			violations := slices.Clone(r.Violations)
			for _, m := range r.Modules {
				violations = append(violations, m.Result.Violations...)
			}
			if tc.violation != "" && !slices.ContainsFunc(violations, func(v Violation) bool { return v.Code == tc.violation }) {
				t.Fatal("lost independent violation", tc.violation)
			}
			if tc.violation == "" && len(violations) != 0 {
				t.Fatal("legal unsupported/recovery became violation", violations)
			}
		})
	}
}

func TestTwoModuleObservationsNoCrossRunJoin(t *testing.T) {
	inputs := []ModuleInput{{"Caller", proofCaller, true}, {"Provider", proofProvider, true}}
	p, _ := NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
	_, a, err := inspectTwoModuleObservations(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := inspectTwoModuleObservations(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.context == b.context || a.context.projectIdentity != b.context.projectIdentity {
		t.Fatal("invocations merged")
	}
	for _, changed := range []bool{false, true} {
		if changed {
			inputs[0].Text = strings.ReplaceAll(proofCaller, "x = 1", "x = 2")
		}
		other, _ := NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
		_, c, err := inspectTwoModuleObservations(other, nil)
		if err != nil {
			t.Fatal(err)
		}
		if a.context.projectIdentity == c.context.projectIdentity || a.context.modules[0].snapshot == c.context.modules[0].snapshot {
			t.Fatal("different source project merged")
		}
	}
	// Returned evidence owns its slice containers. Mutating it cannot change
	// input knowledge or the next inspection, and no join API accepts it.
	a.context.modules[0].name = "forged"
	a.structure.referenceNames[0] = "forged"
	a.records[0].basis = "forged"
	_, again, err := inspectTwoModuleObservations(p, nil)
	if err != nil || !reflect.DeepEqual(b.context, again.context) || !reflect.DeepEqual(b.structure, again.structure) {
		t.Fatal("record changed input")
	}
	for _, count := range []int{0, 1, 3} {
		if _, _, err := inspectTwoModuleObservations(&Project{modules: make([]projectModule, count)}, nil); err == nil {
			t.Fatal("wrong module count accepted")
		}
	}
	if _, _, err := inspectTwoModuleObservations(nil, nil); err == nil {
		t.Fatal("nil accepted")
	}
}

func TestTwoModuleObservationsNamesAndKnownExternalType(t *testing.T) {
	for _, name := range []string{"VBA", "If", "外国語"} {
		p, _ := NewProjectWithReferenceNames(name, []ModuleInput{{"Caller", proofCaller, true}, {"Provider", proofProvider, true}}, []string{"VBA"})
		r, o, err := inspectTwoModuleObservations(p, nil)
		if err != nil {
			t.Fatal(err)
		}
		assertStructureResultUnchanged(t, p, r)
		if len(r.Violations) != 0 {
			t.Fatal("SHOULD or unsupported spelling converted to MUST violation")
		}
		if name == "VBA" {
			assertObservationState(t, o, "project-vba-advisory", observationPending)
		} else {
			assertObservationState(t, o, "project-plain-identifier", observationPending)
		}
	}
	caller := strings.ReplaceAll(proofCaller, "Dim x As Long", "Dim external As Widget\n    Dim x As Long")
	p, _ := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Caller", caller, true}, {"Provider", proofProvider, true}}, []string{"ExternalLib"})
	p = p.withTypeMetadata(externalTypeMetadata{references: []externalTypeReference{{name: "ExternalLib", identity: "synthetic-lib", priority: 1, modulesComplete: true, modules: []externalModule{{name: "Widget", identity: "synthetic-widget", kind: externalClass}}}}})
	r, o, err := inspectTwoModuleObservations(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Modules[0].Result.typeBindings) != 1 {
		t.Fatal("known external type control did not bind")
	}
	assertObservationState(t, o, "external-types", observationPending)
	assertObservationState(t, o, "external-members-signatures", observationPending)
	assertObservationUnresolvedEnvironment(t, o)
	// Export names actually read from the CST are observations, not supplier
	// declarations. Export/header completeness remains outside the finite form.
	p, _ = NewProjectFromStandardExports("Demo", []string{"Attribute VB_Name = \"Caller\"\n" + proofCaller, "Attribute VB_Name = \"Provider\"\n" + proofProvider})
	r, o, err = inspectTwoModuleObservations(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertStructureResultUnchanged(t, p, r)
	assertObservationState(t, o, "module-0/export-name", observationChecked)
	assertObservationState(t, o, "module-0/full-source-shape", observationPending)
	assertObservationState(t, o, "external-types", observationPending)
	for _, c := range o.claims {
		if c.id == "module-0/logical-name" {
			t.Fatal("acquired CST token classified as supplier name assertion")
		}
	}
}
