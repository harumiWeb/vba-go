package compile

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// C01..08 are specified expectations recorded in the
// item171 contract. They are not saved Microsoft reference observations.
func TestTwoModuleChecksCases(t *testing.T) {
	for _, tc := range []struct {
		id, caller, provider, first, second string
		known, attributes                   bool
		refs                                []string
		calls                               int
		bound, callerShape, providerShape   bool
		violation                           diagnostic.Code
	}{
		{id: "C01-unknown", caller: proofCaller, provider: proofProvider, attributes: true, callerShape: true, providerShape: true},
		{id: "C01-empty", caller: proofCaller, provider: proofProvider, attributes: true, known: true, calls: 1, bound: true, callerShape: true, providerShape: true},
		{id: "C01-vba", caller: proofCaller, provider: proofProvider, attributes: true, known: true, refs: []string{"VBA"}, calls: 1, bound: true, callerShape: true, providerShape: true},
		{id: "C02-reference-conflict", caller: proofCaller, provider: proofProvider, attributes: true, known: true, refs: []string{"VBA", "pROVIDER"}, callerShape: true, providerShape: true, violation: "compile.module-reference-name-conflict"},
		{id: "C02-reference-duplicate", caller: proofCaller, provider: proofProvider, attributes: true, known: true, refs: []string{"VBA", "vba"}, callerShape: true, providerShape: true, violation: "compile.duplicate-reference-name"},
		{id: "C02-T04", caller: proofCaller, provider: proofProvider, second: "cALLER", attributes: true, callerShape: true, providerShape: true, violation: "compile.duplicate-module"},
		{id: "C02-T05", caller: proofCaller, provider: proofProvider, first: "dEMO", attributes: true, callerShape: true, providerShape: true, violation: "compile.module-project-name-conflict"},
		{id: "C03-T02-unknown", caller: strings.ReplaceAll(proofCaller, "Calculate(x)", "Calculate(x, 2)"), provider: proofProvider, attributes: true, providerShape: true},
		{id: "C03-T02-known", caller: strings.ReplaceAll(proofCaller, "Calculate(x)", "Calculate(x, 2)"), provider: proofProvider, attributes: true, known: true, refs: []string{"VBA"}, calls: 1, providerShape: true, violation: "compile.argument-count"},
		{id: "C03-T03", caller: strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(proofCaller, "As Long", "As String"), "x = 1", "x = \"1\""), "x = Provider.Calculate(x)", "Call Provider.Calculate(x)"), provider: strings.ReplaceAll(proofProvider, "ByVal", "ByRef"), attributes: true, known: true, refs: []string{"VBA"}, calls: 1, violation: "compile.argument-type"},
		{id: "C03-byval-string", caller: strings.ReplaceAll(strings.ReplaceAll(proofCaller, "As Long", "As String"), "x = 1", "x = \"1\""), provider: proofProvider, attributes: true, known: true, refs: []string{"VBA"}, calls: 1, providerShape: true},
		{id: "C04-T07", caller: proofCaller, provider: strings.ReplaceAll(proofProvider, "    Calculate = n", "    Const extra = 1\n    Calculate = n"), attributes: true, known: true, refs: []string{"VBA"}, calls: 1, bound: true, callerShape: true},
		{id: "C05-attributes", caller: proofCaller, provider: proofProvider, known: true, refs: []string{"VBA"}, callerShape: true, providerShape: true},
		{id: "C05-extra-caller", caller: strings.ReplaceAll(proofCaller, "    x = 1", "    x = 2\n    x = 1"), provider: proofProvider, attributes: true, known: true, refs: []string{"VBA"}, calls: 1, bound: true, providerShape: true},
		{id: "C05-T06", caller: strings.ReplaceAll(proofCaller, "Dim x As Long", "Dim x As Long\n    Dim X As Long"), provider: proofProvider, attributes: true, known: true, refs: []string{"VBA"}, calls: 1, providerShape: true, violation: "compile.duplicate-local"},
		{id: "C05-unknown-syntax", caller: strings.ReplaceAll(proofCaller, "    x = 1", "    ReDim x(2)\n    x = 1"), provider: proofProvider, attributes: true, known: true, refs: []string{"VBA"}, providerShape: true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			first, second := tc.first, tc.second
			if first == "" {
				first = "Caller"
			}
			if second == "" {
				second = "Provider"
			}
			inputs := []ModuleInput{{first, tc.caller, tc.attributes}, {second, tc.provider, tc.attributes}}
			p, err := NewProject("Demo", inputs)
			if tc.known {
				p, err = NewProjectWithReferenceNames("Demo", inputs, tc.refs)
			}
			if err != nil {
				t.Fatal(err)
			}
			r, proof, err := inspectTwoModuleChecks(p)
			if err != nil {
				t.Fatal(err)
			}
			assertStructureResultUnchanged(t, p, r)
			if proof.projectIdentity != p.identity || proof.specification != BodySpecification || !reflect.DeepEqual(proof.projectGaps, r.Gaps) || !reflect.DeepEqual(proof.projectViolations, r.Violations) || len(proof.pending) != 8 {
				t.Fatal("project obligations lost")
			}
			origin := "unknown"
			if tc.known {
				origin = "caller-complete-name-set"
			}
			if proof.referenceOrigin != origin || !slices.Equal(proof.referenceNames, tc.refs) {
				t.Fatal("reference origin changed")
			}
			for i, m := range proof.modules {
				if m.input != p.modules[i] || m.syntax.Source != p.modules[i].source || !reflect.DeepEqual(m.coverage, r.Modules[i].Result.ir.coverage) {
					t.Fatal("module evidence detached")
				}
				want := tc.callerShape
				if i == 1 {
					want = tc.providerShape
				}
				if m.shape.Complete != want {
					t.Fatalf("module %d shape=%+v want=%v", i, m.shape, want)
				}
				assertCheckShapePartition(t, m)
				for _, rule := range m.rules {
					if rule.checked && len(rule.pending) > 0 || !rule.checked && len(rule.pending) == 0 {
						t.Fatalf("lost pending rule %+v", rule)
					}
				}
			}
			c := proof.modules[0]
			if len(c.calls) != tc.calls {
				t.Fatalf("calls=%d want=%d", len(c.calls), tc.calls)
			}
			if len(c.calls) > 0 {
				call := c.calls[0]
				if (call.bound != nil) != tc.bound || call.signature.name.Span.Source() != p.modules[1].source || call.fact.Span.Source() != p.modules[0].source || len(call.formals) != 1 || call.formals[0].owner != call.signature.id {
					t.Fatalf("call evidence=%+v", call)
				}
			}
			var violations []diagnostic.Code
			for _, v := range r.Violations {
				violations = append(violations, v.Code)
			}
			for _, m := range r.Modules {
				violations = append(violations, codes(m.Result)...)
			}
			if tc.violation != "" && !slices.Contains(violations, tc.violation) || tc.violation == "" && len(violations) != 0 {
				t.Fatalf("violations=%v want=%s", violations, tc.violation)
			}
			if tc.id == "C04-T07" && (proof.modules[1].coverage.complete() || checkedRule(proof.modules[1], "long-parameter-to-function-result") || !checkedRule(c, "function-value-to-long-local")) {
				t.Fatal("caller success promoted callee")
			}
			if tc.id == "C05-extra-caller" && (!c.coverage.complete() || checkedRule(c, "function-value-to-long-local") || c.callerForm) {
				t.Fatal("IR completion promoted source subset")
			}
			if tc.id == "C03-T02-known" && (c.calls[0].fact.ArgumentsChecked || c.calls[0].bound != nil || !checkedRule(c, "call-target-signature")) {
				t.Fatal("arity violation lost known target or gained application")
			}
			if tc.id == "C03-byval-string" && (c.calls[0].fact.ArgumentsChecked || !slices.Contains(gapCodes(r.Modules[0].Result), "compile.call-arguments-unverified")) {
				t.Fatal("unsupported conversion promoted")
			}
			if tc.id == "C01-unknown" && (!checkedRule(c, "integer-to-long-local") || checkedRule(c, "call-target-signature") || !checkedRule(proof.modules[1], "long-parameter-to-function-result") || len(c.coverage.holes) != 1) {
				t.Fatal("independent local facts lost with unknown references")
			}
		})
	}
}

func checkedRule(m moduleCheckProof, id string) bool {
	for _, r := range m.rules {
		if r.id == id {
			return r.checked
		}
	}
	return false
}

func assertCheckShapePartition(t *testing.T, m moduleCheckProof) {
	t.Helper()
	if !m.shape.Complete {
		if len(m.shape.Pending) == 0 && !m.input.standardExport {
			t.Fatal("no shape pending site")
		}
		return
	}
	end := 0
	for _, part := range m.shape.Parts {
		s, e := part.Span.Bounds()
		if s != end || e <= s || part.Span.Source() != m.input.source {
			t.Fatalf("shape partition at %d: %+v", end, part)
		}
		end = e
	}
	if end != len(m.input.source.Text()) {
		t.Fatal("unconsumed bytes")
	}
}

func TestTwoModuleChecksExactFacts(t *testing.T) {
	p, err := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Caller", proofCaller, true}, {"Provider", proofProvider, true}}, []string{"VBA"})
	if err != nil {
		t.Fatal(err)
	}
	_, proof, err := inspectTwoModuleChecks(p)
	if err != nil {
		t.Fatal(err)
	}
	c, callee := proof.modules[0], proof.modules[1]
	for _, m := range proof.modules {
		for _, rule := range m.rules {
			if !rule.checked {
				t.Fatalf("base obligation pending: %+v", rule)
			}
		}
	}
	if len(c.assignments) != 2 || len(callee.assignments) != 1 {
		t.Fatal("missing actual IR operations")
	}
	integer, value, result := c.assignments[0], c.assignments[1], callee.assignments[0]
	if integer.integer == nil || integer.integer.Integer != 1 || integer.value.typ != "Integer" || integer.target.typ != "Long" || integer.target.id.role != boundLocalRole {
		t.Fatal("integer let evidence")
	}
	call := c.calls[0]
	if call.bound == nil || call.bound != value.value.call || call.signature.kind != syntax.Function || call.signature.typ.Text != "Long" || call.formals[0].passingMode != syntax.ByVal || call.formals[0].typ.Text != "Long" || call.result.id.role != boundResultRole || call.bound.result != call.result.id {
		t.Fatal("signature/return identity")
	}
	a := call.bound.arguments[0]
	if a.parameter.id != call.formals[0].id || a.value.declaration != integer.target.id || a.value.typ != "Long" || a.parameter.typ != "Long" || a.fact.SourceType != "Long" || a.fact.Declaration.Span != integer.target.id.declaration {
		t.Fatal("actual/formal relation")
	}
	if value.conversion != (letConversion{"Long", "Long"}) || value.target.id != integer.target.id || result.conversion != (letConversion{"Long", "Long"}) || result.value.declaration != call.formals[0].id || result.target.id != call.result.id {
		t.Fatal("result assignment relation")
	}
	assertSite := func(s source.Span, m int, start, end int) {
		t.Helper()
		a, b := s.Bounds()
		if s.Source() != p.modules[m].source || a != start || b != end {
			t.Fatalf("site %d..%d want module=%d %d..%d", a, b, m, start, end)
		}
	}
	assertSite(call.fact.Span, 0, 71, 92)
	assertSite(call.fact.Declaration.Span, 1, 32, 41)
	assertSite(a.value.site.Span, 0, 90, 91)
	assertSite(call.formals[0].name.Span, 1, 48, 49)
	assertSite(result.target.site.Span, 1, 71, 80)
	assertSite(result.value.site.Span, 1, 83, 84)
}

func TestTwoModuleChecksShapeBoundaries(t *testing.T) {
	for _, v := range []string{"0", "32767", "32768"} {
		text := strings.ReplaceAll(proofCaller, "x = 1", "x = "+v)
		p, _ := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Caller", text, true}, {"Provider", proofProvider, true}}, nil)
		_, proof, err := inspectTwoModuleChecks(p)
		if err != nil {
			t.Fatal(err)
		}
		if !proof.modules[0].shape.Complete || checkedRule(proof.modules[0], "integer-to-long-local") != (v != "32768") {
			t.Fatalf("literal boundary %s", v)
		}
	}
	for _, extra := range []string{"x = 1 : x = 2", "x = 1 _\n + 2", "x = 1\n#If DEBUG Then\nx = 2\n#End If", "x = 1\nOn Error Resume Next"} {
		text := strings.ReplaceAll(proofCaller, "x = 1", extra)
		p, _ := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Caller", text, true}, {"Provider", proofProvider, true}}, nil)
		_, proof, err := inspectTwoModuleChecks(p)
		if err != nil {
			t.Fatal(err)
		}
		if proof.modules[0].shape.Complete {
			t.Fatalf("extra syntax accepted %q", extra)
		}
	}
}

func TestTwoModuleChecksIdentityAndLayout(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		caller := "\ufeff' 日本語😀\n" + proofCaller
		provider := "\ufeff' 日本語😀\n" + proofProvider
		inputs := []ModuleInput{{"Caller", strings.ReplaceAll(caller, "\n", nl), true}, {"Provider", strings.ReplaceAll(provider, "\n", nl), true}}
		p, _ := NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
		_, base, err := inspectTwoModuleChecks(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range base.modules {
			if !m.shape.Complete {
				t.Fatal("layout rejected")
			}
			assertCheckShapePartition(t, m)
		}
		_, again, err := inspectTwoModuleChecks(p)
		if err != nil || !reflect.DeepEqual(base, again) {
			t.Fatal("reinspection changed evidence")
		}
		p.modules[0], p.modules[1] = p.modules[1], p.modules[0]
		r, swap, err := inspectTwoModuleChecks(p)
		if err != nil {
			t.Fatal(err)
		}
		assertStructureResultUnchanged(t, p, r)
		if !reflect.DeepEqual(swap.modules[0], base.modules[1]) || !reflect.DeepEqual(swap.modules[1], base.modules[0]) {
			t.Fatal("role order merged")
		}
		inputs[0].Text = strings.ReplaceAll(inputs[0].Text, "x = 1", "x = 2")
		other, _ := NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
		_, revised, err := inspectTwoModuleChecks(other)
		if err != nil || revised.projectIdentity == base.projectIdentity || revised.modules[0].input.source == base.modules[0].input.source {
			t.Fatal("revision reused")
		}
	}
	for _, count := range []int{0, 1, 3} {
		if _, _, err := inspectTwoModuleChecks(&Project{modules: make([]projectModule, count)}); err == nil {
			t.Fatal("accepted module count", count)
		}
	}
	if _, _, err := inspectTwoModuleChecks(nil); err == nil {
		t.Fatal("accepted nil")
	}
}

func TestTwoModuleChecksInputEvidence(t *testing.T) {
	for _, unknown := range []int{0, 1} {
		inputs := []ModuleInput{{"Caller", proofCaller, true}, {"Provider", proofProvider, true}}
		inputs[unknown].AttributesKnownEmpty = false
		p, _ := NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
		_, proof, err := inspectTwoModuleChecks(p)
		if err != nil {
			t.Fatal(err)
		}
		if len(proof.modules[0].calls) != 0 || checkedRule(proof.modules[unknown], "input-attributes") || !proof.modules[unknown].shape.Complete {
			t.Fatal("attribute gap confused with source shape")
		}
	}
	inputs := []ModuleInput{{"Caller", proofCaller, true}, {"Caller", proofCaller, true}}
	p, _ := NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
	_, proof, err := inspectTwoModuleChecks(p)
	if err != nil || proof.modules[0].input.source == proof.modules[1].input.source || proof.modules[0].input.source.Text() != proof.modules[1].input.source.Text() {
		t.Fatal("identical bytes merged distinct inputs")
	}
	proof.referenceNames[0] = "Provider"
	_, again, err := inspectTwoModuleChecks(p)
	if err != nil || !slices.Equal(again.referenceNames, []string{"VBA"}) {
		t.Fatal("proof mutated project knowledge")
	}
	for _, extra := range []string{"Attribute VB_Unknown = True\n", "Option Private Module\n"} {
		inputs = []ModuleInput{{"Caller", extra + proofCaller, true}, {"Provider", proofProvider, true}}
		p, _ = NewProjectWithReferenceNames("Demo", inputs, []string{"VBA"})
		r, proof, err := inspectTwoModuleChecks(p)
		if err != nil {
			t.Fatal(err)
		}
		assertStructureResultUnchanged(t, p, r)
		if proof.modules[0].shape.Complete || len(proof.modules[0].coverage.gaps) == 0 {
			t.Fatal("unknown attributes/directive discarded")
		}
	}
	// Explicit export input remains outside the new body-only shape experiment.
	p, _ = NewProjectFromStandardExports("Demo", []string{"Attribute VB_Name = \"Caller\"\n" + proofCaller, "Attribute VB_Name = \"Provider\"\n" + proofProvider})
	r, exported, err := inspectTwoModuleChecks(p)
	if err != nil {
		t.Fatal(err)
	}
	assertStructureResultUnchanged(t, p, r)
	for _, m := range exported.modules {
		if !m.input.standardExport || m.shape.Complete || checkedRule(m, "input-attributes") || checkedRule(m, "full-source-shape") {
			t.Fatal("export promoted")
		}
	}
}
