package compile

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// No verdict, completion predicate, profile, serializer or adapter is provided.
// A recorded check is only the named finite fact, never its entire spec clause.
type observationState string

const (
	observationChecked observationState = "checked"
	observationUnused  observationState = "evidenced-unused"
	observationPending observationState = "pending"
	observationClaimed observationState = "supplier-declaration"
)

type observationContext struct {
	projectIdentity *byte
	projectName     string
	specification   string
	modules         []structureModuleInput // Original order and exact snapshots.
}

type finiteObservation struct {
	context   *observationContext // One checker invocation, including repeated checks of p.
	group, id string
	section   string
	state     observationState
	basis     string
	sites     []source.Span
	bindings  []boundID
}

// These are unverified statements supplied for THIS invocation, not imported
// environment evidence. Even a detailed synthetic declaration cannot close a gate.
type supplierDeclaration struct {
	subject, supplier, basis string
}

// A module qualifier selects an input module, which has no invented source
// declaration token. Other named operands retain the binder's declaration ID.
type operandObservation struct {
	context      *observationContext
	use          source.Span
	tier, typ    string
	declaration  boundID
	targetModule source.Snapshot
}

type twoModuleObservations struct {
	context   *observationContext
	structure projectStructureProof
	checks    twoModuleCheckProof
	records   []finiteObservation
	claims    []finiteObservation
	operands  []operandObservation
}

// This is the only assembly entrance. It accepts source input, never independently
// obtained results/proofs. Different runs/projects/snapshots cannot be joined.
func inspectTwoModuleObservations(p *Project, declarations []supplierDeclaration) (ProjectResult, twoModuleObservations, error) {
	if p == nil || len(p.modules) != 2 {
		return ProjectResult{}, twoModuleObservations{}, errors.New("compile: observations require exactly two submitted standard modules")
	}
	var o twoModuleObservations
	r, err := checkProjectInspected(p, false, &o.structure, &o.checks)
	if err != nil {
		return ProjectResult{}, twoModuleObservations{}, err
	}
	o.context = &observationContext{p.identity, p.name, BodySpecification, slices.Clone(o.structure.modules)}
	add := func(group, id, section string, state observationState, basis string, sites []source.Span, bindings ...boundID) {
		o.records = append(o.records, finiteObservation{o.context, group, id, section, state, basis, slices.Clone(sites), slices.Clone(bindings)})
	}
	checked := func(group, id, section string, ok bool, basis string, sites ...source.Span) {
		state := observationPending
		if ok {
			state = observationChecked
		}
		add(group, id, section, state, basis, sites)
	}
	claim := func(id, section, basis string, sites ...source.Span) {
		o.claims = append(o.claims, finiteObservation{context: o.context, group: "input-structure", id: id, section: section, state: observationClaimed, basis: basis, sites: slices.Clone(sites)})
	}
	dateStringAbsent := len(o.checks.modules) == 2
	callerShapes, providerShapes := 0, 0
	var dateStringSites []source.Span
	for _, module := range o.checks.modules {
		whole, _ := module.input.source.Span(0, len(module.input.source.Text()))
		dateStringSites = append(dateStringSites, whole)
		roleShape := module.callerForm != module.providerForm
		if module.callerForm {
			callerShapes++
		}
		if module.providerForm {
			providerShapes++
		}
		dateStringAbsent = dateStringAbsent && roleShape && module.syntax.Source == module.input.source && module.shape.Complete && len(module.syntax.Recovery) == 0 && module.syntax.TokenInventoryComplete && len(module.syntax.StringDateTokens) == 0
		for _, token := range module.syntax.StringDateTokens {
			dateStringSites = append(dateStringSites, token.Span)
			dateStringAbsent = dateStringAbsent && token.Span.HasLocation() && token.Span.Source() == module.input.source
		}
	}
	dateStringAbsent = dateStringAbsent && callerShapes == 1 && providerShapes == 1
	checked("physical-shape", "date-string-tokens-absent", "3.3.3/3.3.4", dateStringAbsent,
		"original CST string/date literal leaves are inventoried for both accepted module shapes; comments are trivia, and recovery or an actual literal keeps absence pending", dateStringSites...)
	checked("input-structure", "two-submitted-sources", "4.1/4.2", true, "exactly two submitted inputs; not a workbook inventory")
	claim("source-project", "4.1", "caller constructed an abstract source project")
	claim("project-logical-name", "4.1", p.name)
	checked("input-structure", "project-plain-identifier", "3.3.5.2/4.1", syntax.IsPlainIdentifier(p.name), "supported plain Latin IDENTIFIER only; outside subset stays pending")
	// SHOULD NOT is recorded as an advisory observation, never a new violation.
	checked("input-structure", "project-vba-advisory", "4.1", !strings.EqualFold(p.name, "VBA"), "SHOULD NOT name project VBA; not a MUST rejection")
	for i, m := range o.structure.modules {
		whole, _ := m.snapshot.Span(0, len(m.snapshot.Text()))
		prefix := fmt.Sprintf("module-%d/", i)
		if m.nameOrigin == "caller-logical-name" {
			claim(prefix+"logical-name", "4.2", m.nameOrigin+": "+m.name)
		} else {
			checked("input-structure", prefix+"export-name", "4.2", m.nameOrigin == "cst-vb-name", m.nameOrigin+": "+m.name, m.nameSite)
		}
		claim(prefix+"standard-kind", "4.2", m.kindOrigin)
		if m.attributesKnownEmpty {
			claim(prefix+"additional-attributes-empty", "4.2", "caller assertion, not acquired header", whole)
		}
		checked("input-structure", prefix+"attribute-basis", "4.2", m.attributesKnownEmpty && !p.modules[i].standardExport, "presence of caller empty-attribute assertion only", whole)
		checked("input-structure", prefix+"plain-identifier", "3.3.5.2/4.2", syntax.IsPlainIdentifier(m.name), "finite supported spelling; reserved-name SHOULD NOT is not a new invalid result")
	}
	for rule, id := range []string{"module-length", "module-distinct", "module-project-conflict", "module-reference-conflict", "reference-distinct"} {
		v := o.structure.rules[rule]
		checked("input-structure", id, "4.1/4.2", v.checked > 0 && v.pending == 0, fmt.Sprintf("existing gate visits checked=%d pending=%d violations=%d; checked does not mean satisfied", v.checked, v.pending, len(v.violations)))
	}
	if p.referenceNamesKnown {
		claim("reference-name-set", "4.1", fmt.Sprintf("caller-complete-name-set: %q; names do not establish identities, order or members", p.referenceNames))
	}
	checked("input-structure", "reference-names-known", "4.1", p.referenceNamesKnown, "unknown differs from explicit empty")
	for _, gate := range []struct{ id, section, basis string }{
		{"standard-library-presence", "2.7.1/6.1", "required VBA library identity and availability unacquired; name VBA or empty names cannot prove presence"},
		{"direct-host-environment", "2.7.2/2.7.3", "direct host publication mechanisms unacquired"},
		{"environment-assertion-consistency", "2.7/6.1", "no environment-assumption policy adopted or checked"},
		{"remaining-structure-rules", "4.1/4.2", "full project, module and attribute static semantics not implemented"},
	} {
		checked("input-structure", gate.id, gate.section, false, gate.basis)
	}
	for i, m := range o.checks.modules {
		whole, _ := m.input.source.Span(0, len(m.input.source.Text()))
		prefix := fmt.Sprintf("module-%d/", i)
		operand := func(use source.Span, tier, typ string, id boundID) {
			o.operands = append(o.operands, operandObservation{context: o.context, use: use, tier: tier, typ: typ, declaration: id})
		}
		procedureOperand := func(use source.Span, typ string, id boundID) {
			switch id.role {
			case boundLocalRole, boundParameterRole, boundResultRole:
				operand(use, "procedure", typ, id)
			}
		}
		// Observe existing bound operands, without performing another lookup.
		value := func(v boundValue) {
			if v.declaration != (boundID{}) {
				procedureOperand(v.site.Span, v.typ, v.declaration)
			} else if v.call != nil {
				operand(v.site.Span, "bound-call-result", v.typ, v.call.result)
			}
		}
		for _, a := range m.assignments {
			procedureOperand(a.target.site.Span, a.target.typ, a.target.id)
			value(a.value)
			if a.integer != nil {
				operand(a.value.site.Span, "literal-no-namespace", a.value.typ, boundID{})
			}
		}
		for _, c := range m.calls {
			if c.signature.id != (boundID{}) {
				operand(c.fact.Member.Span, "selected-module", c.signature.typ.Text, c.signature.id)
				if c.fact.Qualifier.Span.HasLocation() {
					// The target module comes from the selected declaration's source,
					// never from a fresh name comparison or reference list order.
					o.operands = append(o.operands, operandObservation{context: o.context, use: c.fact.Qualifier.Span, tier: "project", targetModule: c.signature.id.declaration.Source()})
				}
			}
			if c.bound != nil {
				for _, a := range c.bound.arguments {
					value(a.value)
				}
			}
		}
		for _, rule := range m.rules {
			group, section := "binding-types-assignment", "5.4.3.8/5.5.1.1"
			switch rule.id {
			case "input-attributes":
				continue // Assertion presence is recorded separately above.
			case "full-source-shape", "normalized-subset":
				group, section = "physical-shape", "3.1/3.2/5.1"
			case "call-target-signature", "actual-formal-byval-long":
				group, section = "call-callee", "5.6.10/5.6.12/5.6.13"
			}
			checked(group, prefix+rule.id, section, rule.checked, "existing finite checker fact; see retained module proof", rule.locations...)
		}
		form := m.callerForm || m.providerForm
		checked("physical-shape", prefix+"recovery-free", "3.1/3.2/5.1", len(m.syntax.Recovery) == 0, "normalized parser recovery inventory only; does not replace full CST/layout", whole)
		checked("physical-shape", prefix+"explicit-procedure-only", "5.1/5.2.1.3", form && m.shape.Complete, "full CST/layout and normalized finite role, including end token and no extra directives/statements", whole)
		checked("declarations-signatures", prefix+"role-signature", "5.3.1.6/5.3.1.11", form && m.shape.Complete, "Public parameterless Sub OR Public Function(required ByVal Long) As Long", whole)
		if !form {
			checked("declarations-signatures", prefix+"role-names", "3.3.5.2/5.4.3.1/5.5.1.1", false, "finite declaration roles unavailable", whole)
			checked("declarations-signatures", prefix+"finite-context-name-separation", "5.3/5.4/5.6.10", false, "finite declaration roles unavailable", whole)
			checked("binding-types-assignment", prefix+"local-precedes-use", "5.4.3.1/5.6.10", false, "finite declaration roles unavailable", whole)
			continue
		}
		proc := m.syntax.Items[1]
		if m.shape.Complete {
			if m.callerForm {
				operand(proc.Body[0].Type.Span, "builtin-type-no-namespace", "Long", boundID{})
			} else {
				operand(proc.Parameters[0].Type.Span, "builtin-type-no-namespace", "Long", boundID{})
				operand(proc.Type.Span, "builtin-type-no-namespace", "Long", boundID{})
			}
		}
		names := []string{proc.Name.Text}
		sites := []source.Span{proc.Name.Span}
		if m.callerForm {
			names = append(names, proc.Body[0].Name.Text)
			sites = append(sites, proc.Body[0].Name.Span)
			_, end := proc.Body[0].Span.Bounds()
			start, _ := proc.Body[1].Span.Bounds()
			checked("binding-types-assignment", prefix+"local-precedes-use", "5.4.3.1/5.6.10", end <= start, "original declaration and use byte order", proc.Body[0].Name.Span, proc.Body[1].Name.Span)
		} else {
			names = append(names, proc.Parameters[0].Name.Text)
			sites = append(sites, proc.Parameters[0].Name.Span)
			state := observationPending
			if m.shape.Complete {
				state = observationUnused
			}
			add("binding-types-assignment", prefix+"local-precedes-use", "5.4.3.1/5.6.10", state, "closed provider form has no local variable declarations; parameter/result binding audited separately", []source.Span{whole})
		}
		ok := true
		for j, name := range names {
			ok = ok && syntax.IsPlainIdentifier(name)
			for _, prior := range names[:j] {
				ok = ok && !strings.EqualFold(name, prior)
			}
		}
		checked("declarations-signatures", prefix+"role-names", "3.3.5.2/5.4.3.1/5.5.1.1", ok, "plain Latin distinct procedure/local or procedure/parameter roles only; result shares Function name by design", sites...)
		contextNames := []string{o.context.projectName, o.context.modules[0].name, o.context.modules[1].name}
		for _, name := range names {
			for _, contextName := range contextNames {
				ok = ok && !strings.EqualFold(name, contextName)
			}
		}
		checked("declarations-signatures", prefix+"finite-context-name-separation", "5.3/5.4/5.6.10", ok, "conservative finite support range: role names separate from project/module names; failure is pending, never a new VBA prohibition", sites...)
	}
	// Fixed audit denominator: early return in the dependency proof leaves the
	// unvisited obligations pending rather than silently removing them.
	for _, entry := range []struct{ id, group, section string }{
		{"two-source-roles", "call-callee", "4.1/5.3.1.11"},
		{"required-reference-name-set", "call-callee", "4.1/5.6.10"},
		{"builtin-long-types", "binding-types-assignment", "5.6.16.7"},
		{"operation-inventory", "dependencies-attribution", "5.1/5.5.1.1"},
		{"procedure-ownership", "declarations-signatures", "5.3.1.6/5.3.1.11/5.4.3.1"},
		{"small-integer-let", "binding-types-assignment", "3.3.2/5.4.3.8"},
		{"project-function-signature", "call-callee", "5.6.10/5.6.12/5.6.13.1"},
		{"local-byval-actual", "call-callee", "5.3.1.11/5.6.13.1"},
		{"function-value-let", "binding-types-assignment", "5.4.3.8"},
		{"callee-parameter-result-let", "call-callee", "5.4.3.8/5.5.1.1"},
	} {
		state, basis := observationPending, "audit not reached or finite obligation unresolved"
		var sites []source.Span
		var bindings []boundID
		for _, a := range o.checks.dependencies.audited {
			if a.kind == entry.id {
				state, basis, sites, bindings = observationChecked, "existing dependency audit with original selected declaration IDs", a.sites, a.bindings
			}
		}
		for _, a := range o.checks.dependencies.pending {
			if a.kind == entry.id {
				sites, bindings = a.sites, a.bindings
			}
		}
		add(entry.group, entry.id, entry.section, state, basis, sites, bindings...)
	}
	var wholes []source.Span
	for _, m := range p.modules {
		whole, _ := m.source.Span(0, len(m.source.Text()))
		wholes = append(wholes, whole)
	}
	for _, id := range []string{"external-types", "external-members-signatures", "host-values", "environment-conditions", "locale-operations", "lower-reference-tiers-and-relative-order"} {
		state := observationPending
		if slices.Contains(o.checks.dependencies.unused, id) || id == "lower-reference-tiers-and-relative-order" && len(o.checks.dependencies.unused) == 5 {
			state = observationUnused
		}
		add("dependencies-attribution", id, "5.6.10/5.6.12/5.6.13/5.6.16.7", state, "finite body audit only; selected procedure/project/module declarations retained; no lower reference member lookup or relative ordering used; not proof of host noninterference", wholes)
	}
	checked("dependencies-attribution", "same-invocation", "4.1/4.2", true, "structure, syntax, binding, callee and dependency proofs produced by one checker call", wholes...)
	checked("dependencies-attribution", "host-noninterference", "2.7.2/2.7.3/5.6.10", false, "host-values unused does not establish absence of same/earlier-tier host entities", wholes...)
	checked("declarations-signatures", "remaining-static-rules", "5.3/5.4/5.5", false, "finite signatures and operation proof do not enumerate all applicable static rules", wholes...)
	for _, d := range declarations {
		claim("environment/"+d.subject, "2.7/4.1/6.1", "supplier="+d.supplier+"; basis="+d.basis)
	}
	return r, o, nil
}
