package compile

import (
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// This is a conditional, finite body claim, not a profile, environment inventory
// or whole-project verdict. Reference project NAMES remain a required input to
// the existing binder even when external type/member/signature data is unused.
type twoModuleDependencyProof struct {
	nameSetRequired bool
	audited         []dependencyAudit
	pending         []dependencyAudit
	unused          []string
}

type dependencyAudit struct {
	kind     string
	sites    []source.Span
	bindings []boundID // Original binder-selected declarations, never name lookup.
}

func auditTwoModuleDependencies(proof *twoModuleCheckProof, r ProjectResult) twoModuleDependencyProof {
	d := twoModuleDependencyProof{nameSetRequired: true}
	add := func(kind string, checked bool, sites []source.Span, bindings ...boundID) {
		a := dependencyAudit{kind, slices.Clone(sites), slices.Clone(bindings)}
		if checked {
			d.audited = append(d.audited, a)
		} else {
			d.pending = append(d.pending, a)
		}
	}
	var wholes []source.Span
	caller, provider := -1, -1
	for i, m := range proof.modules {
		whole, _ := m.input.source.Span(0, len(m.input.source.Text()))
		wholes = append(wholes, whole)
		// Shape is a closed CST/layout traversal, not parser-recovery absence.
		// Its rules also retain unknown attributes and non-target normalized forms.
		for _, rule := range m.rules {
			add(rule.id, rule.checked, rule.locations)
		}
		add("operation-coverage", m.coverage.complete(), []source.Span{whole})
		if m.callerForm {
			caller = i
		}
		if m.providerForm {
			provider = i
		}
	}
	roles := len(proof.modules) == 2 && caller >= 0 && provider >= 0 && caller != provider
	add("two-source-roles", roles, wholes)
	add("required-reference-name-set", proof.referenceOrigin == "caller-complete-name-set", nil)
	if !roles {
		return d
	}
	c, p := proof.modules[caller], proof.modules[provider]
	cp, pp := c.syntax.Items[1], p.syntax.Items[1]
	local := boundID{cp.Body[0].Name.Span, boundLocalRole}
	procedure := boundID{pp.Name.Span, boundProcedureRole}
	formal := boundID{pp.Parameters[0].Name.Span, boundParameterRole}
	result := boundID{pp.Name.Span, boundResultRole}
	// A builtin type does not search referenced class/UDT namespaces. Every type
	// in this grammar is accounted for, including both formal and return types.
	types := []source.Span{cp.Body[0].Type.Span, pp.Parameters[0].Type.Span, pp.Type.Span}
	add("builtin-long-types", strings.EqualFold(cp.Body[0].Type.Text, "Long") &&
		strings.EqualFold(pp.Parameters[0].Type.Text, "Long") && strings.EqualFold(pp.Type.Text, "Long"), types, local, formal, result)
	// Check the actual operation inventory too. A signature alone, an operand
	// without a declaration, or an unknown callee body can never close this claim.
	inventory := len(c.assignments) == 2 && len(p.assignments) == 1 && len(c.calls) == 1 && len(p.calls) == 0 &&
		len(r.ir.modules[caller].procedures) == 1 && len(r.ir.modules[provider].procedures) == 1
	add("operation-inventory", inventory, wholes)
	if !inventory {
		return d
	}
	ci, pi := r.ir.modules[caller].procedures[0], r.ir.modules[provider].procedures[0]
	ls := r.ir.modules[caller].symbols[local]
	add("procedure-ownership", ci.id == (boundID{cp.Name.Span, boundProcedureRole}) && pi.id == procedure &&
		ls.id == local && ls.owner == ci.id && ls.kind == syntax.Local && ls.typ.Span == cp.Body[0].Type.Span &&
		len(ci.operations) == 2 && len(pi.operations) == 1 && len(ci.parameters) == 0 &&
		slices.Equal(pi.parameters, []boundID{formal}) && pi.result == result, []source.Span{cp.Name.Span, pp.Name.Span}, ci.id, pi.id)
	i, v, ret := c.assignments[0], c.assignments[1], p.assignments[0]
	integer := i.integer
	add("small-integer-let", integer != nil && integer.Span == cp.Body[1].Span &&
		integer.Integer >= 0 && integer.Integer <= 32767 && i.target.id == local && i.target.typ == "Long" &&
		dependencyLeaf(i.value, "Integer", boundID{}) && i.value.site.Span == cp.Body[1].Value.Span,
		[]source.Span{cp.Body[1].Name.Span, cp.Body[1].Value.Span}, local)
	call := c.calls[0]
	b := call.bound
	linked := b != nil && b.target == procedure && b.result == result &&
		call.signature.id == procedure && call.signature.kind == syntax.Function &&
		call.signature.typ.Span == pp.Type.Span && len(call.formals) == 1 &&
		call.formals[0].id == formal && call.formals[0].owner == procedure &&
		call.formals[0].passingMode == syntax.ByVal && call.formals[0].typ.Span == pp.Parameters[0].Type.Span &&
		call.result.id == result && call.result.owner == procedure && call.result.typ.Span == pp.Type.Span &&
		call.fact.Declaration.Span == pp.Name.Span && call.fact.Span == cp.Body[2].Expression.Span &&
		call.fact.ArgumentsChecked && len(cp.Body[2].Expression.Arguments) == 1 &&
		len(b.arguments) == 1 && len(b.omitted) == 0 && b.paramArray == nil
	add("project-function-signature", linked, []source.Span{cp.Body[2].Expression.Qualifier.Span,
		cp.Body[2].Expression.Name.Span, pp.Name.Span, pp.Parameters[0].Name.Span, pp.Type.Span}, procedure, formal, result)
	if !linked {
		return d
	}
	a := b.arguments[0]
	add("local-byval-actual", a.parameter.id == formal && a.parameter.typ == "Long" &&
		dependencyLeaf(a.value, "Long", local) && a.fact.Declaration.Span == local.declaration &&
		a.fact.Parameter.Span == formal.declaration && a.value.site.Span == cp.Body[2].Expression.Arguments[0].Value.Span,
		[]source.Span{a.value.site.Span, a.parameter.site.Span}, local, formal)
	add("function-value-let", v.association != nil && v.association.Span == cp.Body[2].Span &&
		v.target.id == local && v.target.typ == "Long" && v.value.typ == "Long" &&
		v.value.call == b && v.value.binary == nil && v.value.group == nil && v.value.declaration == (boundID{}) &&
		v.conversion == (letConversion{"Long", "Long"}), []source.Span{v.target.site.Span, v.value.site.Span}, local, result)
	add("callee-parameter-result-let", ret.association != nil && ret.association.Span == pp.Body[0].Span &&
		ret.association.FunctionResult && ret.target.id == result && ret.target.typ == "Long" &&
		dependencyLeaf(ret.value, "Long", formal) && ret.value.site.Span == pp.Body[0].Value.Span &&
		ret.conversion == (letConversion{"Long", "Long"}), []source.Span{ret.target.site.Span, ret.value.site.Span}, result, formal)
	if len(d.pending) == 0 {
		// These categories concern only the submitted bodies and these operations.
		// In particular this does NOT say the standard library or host is absent.
		d.unused = []string{"external-types", "external-members-signatures", "host-values", "environment-conditions", "locale-operations"}
	}
	return d
}

func dependencyLeaf(v boundValue, typ string, declaration boundID) bool {
	return v.typ == typ && v.declaration == declaration && v.call == nil && v.binary == nil && v.group == nil
}
