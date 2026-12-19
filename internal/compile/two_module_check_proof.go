package compile

import (
	"errors"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// These private records describe only submitted snapshots and actual checker
// facts. There is no aggregate Complete/Verdict, persistence or CLI projection.
type twoModuleCheckProof struct {
	projectIdentity   *byte
	specification     string
	referenceOrigin   string
	referenceNames    []string
	modules           []moduleCheckProof // Submitted order, never role/name sorted.
	projectGaps       []diagnostic.Diagnostic
	projectViolations []Violation
	pending           []string                 // Independent obligations, not discharged by IR coverage.
	dependencies      twoModuleDependencyProof // Finite body claim only; pending above remains general.
}

type checkRuleProof struct {
	id        string
	checked   bool // This named, narrow obligation only; not the entire language rule.
	locations []source.Span
	pending   []source.Span
}

type moduleCheckProof struct {
	input                    projectModule
	syntax                   syntax.Module
	shape                    syntax.BodyShape
	callerForm, providerForm bool // Normalized subset only; full CST shape is separate.
	rules                    []checkRuleProof
	calls                    []checkCallProof
	assignments              []boundAssignment
	coverage                 boundCoverage
}

type checkCallProof struct {
	fact      Call // Also preserves known signature when argument checks fail.
	signature boundSymbol
	formals   []boundSymbol
	result    boundSymbol
	bound     *boundCall // Actual IR, nil when only target/signature was resolved.
}

func inspectTwoModuleChecks(p *Project) (ProjectResult, twoModuleCheckProof, error) {
	if p == nil || len(p.modules) != 2 {
		return ProjectResult{}, twoModuleCheckProof{}, errors.New("compile: check experiment requires exactly two submitted standard modules")
	}
	var proof twoModuleCheckProof
	r, err := checkProjectInspected(p, false, nil, &proof)
	if err != nil {
		return ProjectResult{}, twoModuleCheckProof{}, err
	}
	return r, proof, nil
}

func (proof *twoModuleCheckProof) capture(p *Project, modules []syntax.Module, shapes []syntax.BodyShape, r ProjectResult) {
	proof.projectIdentity, proof.specification = p.identity, BodySpecification
	proof.referenceOrigin = "unknown"
	if p.referenceNamesKnown {
		proof.referenceOrigin = "caller-complete-name-set"
	}
	proof.referenceNames = slices.Clone(p.referenceNames)
	proof.projectGaps = slices.Clone(r.Gaps)
	proof.projectViolations = slices.Clone(r.Violations)
	proof.pending = []string{"general-body-semantics", "general-project-structure", "dependency-non-use", "standard-library", "direct-host", "target-profile", "reference-identity-order-members", "microsoft-observation"}
	for i, module := range modules {
		ir := r.Modules[i].Result.ir
		m := moduleCheckProof{input: p.modules[i], syntax: module, shape: shapes[i], coverage: boundCoverage{
			gaps: slices.Clone(ir.coverage.gaps), violations: slices.Clone(ir.coverage.violations), holes: slices.Clone(ir.coverage.holes),
		}}
		whole, _ := module.Source.Span(0, len(module.Source.Text()))
		add := func(id string, checked bool, sites ...source.Span) {
			if len(sites) == 0 {
				sites = []source.Span{whole}
			}
			rule := checkRuleProof{id: id, checked: checked, locations: slices.Clone(sites)}
			if !checked {
				rule.pending = slices.Clone(sites)
			}
			m.rules = append(m.rules, rule)
		}
		add("input-attributes", p.modules[i].attributesKnownEmpty && !p.modules[i].standardExport)
		add("full-source-shape", m.shape.Complete, m.shape.Pending...)
		var proc syntax.Item
		if len(module.Items) == 2 && module.Items[0].Kind == syntax.Explicit && len(module.Recovery) == 0 {
			proc = module.Items[1]
		}
		m.callerForm = proc.Kind == syntax.Sub && !proc.Private && len(proc.Parameters) == 0 && len(proc.Body) == 3 &&
			proc.Body[0].Kind == syntax.Local && strings.EqualFold(proc.Body[0].Type.Text, "Long") &&
			proc.Body[1].Kind == syntax.Assignment && proc.Body[2].Kind == syntax.ValueAssignment &&
			proc.Body[2].Expression != nil && proc.Body[2].Expression.Kind == syntax.QualifiedValueCall
		m.providerForm = proc.Kind == syntax.Function && !proc.Private && strings.EqualFold(proc.Type.Text, "Long") &&
			len(proc.Parameters) == 1 && proc.Parameters[0].PassingMode == syntax.ByVal &&
			proc.Parameters[0].Optional.Text == "" && proc.Parameters[0].ParamArray.Text == "" &&
			strings.EqualFold(proc.Parameters[0].Type.Text, "Long") &&
			len(proc.Body) == 1 && proc.Body[0].Kind == syntax.Assignment
		add("normalized-subset", m.callerForm || m.providerForm)
		// Inventory all real facts, even for a non-target shape or an invalid
		// signature application. This is inspection, never another resolver.
		boundCalls := map[source.Span]*boundCall{}
		for _, bp := range ir.procedures {
			for _, op := range bp.operations {
				if op.call != nil {
					boundCalls[op.call.fact.Span] = op.call
				}
				if a := op.assignment; a != nil {
					m.assignments = append(m.assignments, *a)
					if a.value.call != nil {
						boundCalls[a.value.call.fact.Span] = a.value.call
					}
				}
			}
		}
		for _, c := range r.Modules[i].Result.Calls {
			cp := checkCallProof{fact: c, signature: ir.symbols[boundID{c.Declaration.Span, boundProcedureRole}],
				result: ir.symbols[boundID{c.Declaration.Span, boundResultRole}], bound: boundCalls[c.Span]}
			for _, f := range c.parameters {
				cp.formals = append(cp.formals, ir.symbols[boundID{f.Name.Span, boundParameterRole}])
			}
			m.calls = append(m.calls, cp)
		}
		if proc.Kind == syntax.Sub {
			var integer, value *boundAssignment
			for j := range m.assignments {
				a := &m.assignments[j]
				if m.callerForm && a.integer != nil && a.value.typ == "Integer" && a.target.typ == "Long" && a.integer.Span == proc.Body[1].Span && a.target.id == (boundID{proc.Body[0].Name.Span, boundLocalRole}) {
					integer = a
				}
				if m.callerForm && a.association != nil && a.value.typ == "Long" && a.target.typ == "Long" && a.association.Span == proc.Body[2].Span && a.value.call != nil && a.target.id == (boundID{proc.Body[0].Name.Span, boundLocalRole}) {
					value = a
				}
			}
			add("integer-to-long-local", integer != nil, assignmentProofSites(integer, whole)...)
			// Target, arguments and result application have independent evidence.
			// In particular an arity violation leaves a resolved target visible.
			for _, c := range m.calls {
				add("call-target-signature", c.signature.id == (boundID{c.fact.Declaration.Span, boundProcedureRole}), c.fact.Span, c.fact.Declaration.Span)
				sites := []source.Span{c.fact.Span, c.fact.Declaration.Span}
				for _, a := range c.fact.Arguments {
					sites = append(sites, a.Expression.Span, a.Declaration.Span, a.Parameter.Span)
				}
				add("actual-formal-byval-long", c.bound != nil && c.fact.ArgumentsChecked && len(c.bound.arguments) == 1 && len(c.formals) == 1 && c.formals[0].passingMode == syntax.ByVal && strings.EqualFold(c.formals[0].typ.Text, "Long") && c.bound.arguments[0].parameter.typ == "Long" && c.bound.arguments[0].value.typ == "Long", sites...)
			}
			if len(m.calls) == 0 {
				add("call-target-signature", false)
				add("actual-formal-byval-long", false)
			}
			add("function-value-to-long-local", value != nil, assignmentProofSites(value, whole)...)
		} else if proc.Kind == syntax.Function {
			var value *boundAssignment
			for j := range m.assignments {
				a := &m.assignments[j]
				if m.providerForm && a.association != nil && a.association.FunctionResult && a.target.id == (boundID{proc.Name.Span, boundResultRole}) && a.value.declaration == (boundID{proc.Parameters[0].Name.Span, boundParameterRole}) && a.value.typ == "Long" {
					value = a
				}
			}
			add("long-parameter-to-function-result", value != nil, assignmentProofSites(value, whole)...)
		}
		proof.modules = append(proof.modules, m)
	}
	proof.dependencies = auditTwoModuleDependencies(proof, r)
}

func assignmentProofSites(a *boundAssignment, fallback source.Span) []source.Span {
	if a == nil {
		return []source.Span{fallback}
	}
	return []source.Span{a.target.site.Span, a.target.id.declaration, a.value.site.Span}
}
