package compile

import (
	"reflect"
	"slices"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Retain the finite named facts independently of both Bound and the mutable
// checked call inventory. Finite actuals are pointer-free name/literal leaves.
func cloneMixedNamedCall(c *Call) *Call {
	if c == nil {
		return nil
	}
	copy := new(*c)
	copy.parameters = slices.Clone(c.parameters)
	copy.associations = slices.Clone(c.associations)
	copy.Arguments = slices.Clone(c.Arguments)
	return copy
}

func retainMixedNamedChecks(dst, src *Result) {
	if len(src.mixedNamed) == 0 {
		return
	}
	dst.mixedNamed = make(map[source.Span]mixedOrigin, len(src.mixedNamed))
	for site, origin := range src.mixedNamed {
		dst.mixedNamed[site] = origin
	}
	dst.Calls = make([]Call, len(src.Calls))
	for i := range src.Calls {
		dst.Calls[i] = *cloneMixedNamedCall(&src.Calls[i])
	}
	for i := range dst.ValueAssignments {
		a := &dst.ValueAssignments[i]
		if _, named := dst.mixedNamed[a.Span]; !named {
			continue
		}
		a.Call = cloneMixedNamedCall(a.Call)
		if a.expression != nil {
			a.expression = new(*a.expression)
			a.expression.call = cloneMixedNamedCall(a.expression.call)
		}
	}
}

// The source body determines ancestry and ordinal at the actual preparation
// boundary. A retained label cannot silently become a positional call when a
// later association no longer carries its marker.
func (m *boundModule) validateMixedNamedSource(proc *boundProcedure) error {
	fail := func(site source.Span) error {
		return unsupported("named mixed call lacks independent source and checked evidence", site)
	}
	if m.original == nil || m.original.module.Source != m.source {
		if len(proc.mixedNamed) != 0 || len(m.mixedSites) != 0 {
			return fail(proc.span)
		}
		return nil
	}
	var original *syntax.Item
	for i := range m.original.module.Items {
		p := &m.original.module.Items[i]
		if (boundID{p.Name.Span, boundProcedureRole}) == proc.id {
			if original != nil {
				return fail(proc.span)
			}
			original = p
		}
	}
	if original == nil {
		return fail(proc.span)
	}
	checks := &m.original.checks
	// Independently retained parser metadata must agree before reconstructing
	// the association view; the checked copy cannot attest to itself.
	if !slices.Equal(m.original.module.NamedStringCandidates, checks.moduleNames.literalCandidates) {
		return fail(proc.span)
	}
	hasNamed := false
	for _, item := range original.Body {
		hasNamed = hasNamed || rawMixedNamed(checks.moduleNames, item)
	}
	if !hasNamed && len(proc.mixedNamed) == 0 {
		return nil
	}
	if proc.span != original.Span || proc.result != (boundID{original.Name.Span, boundResultRole}) || len(proc.parameters) != len(original.Parameters) {
		return fail(proc.span)
	}
	for i, p := range original.Parameters {
		if proc.parameters[i] != (boundID{p.Name.Span, boundParameterRole}) {
			return fail(p.Name.Span)
		}
	}
	originalSymbols := boundSymbols(m.original.module)
	index, namedCount := 0, 0
	for _, item := range original.Body {
		if item.Kind == syntax.Local {
			continue
		}
		if index >= len(proc.operations) || proc.operations[index].span != item.Span {
			return fail(item.Span)
		}
		op := &proc.operations[index]
		ordinal := index
		index++
		if !rawMixedNamed(checks.moduleNames, item) {
			continue
		}
		namedCount++
		origin := mixedNamedSource(checks.moduleNames, *original, *item.Expression)
		retained, ok := checks.mixedNamed[item.Span]
		if origin == nil || !ok || *origin != retained || op.assignment == nil || *op != (boundOperation{span: item.Span, assignment: op.assignment}) {
			return fail(item.Expression.Span)
		}
		var proof *mixedProof
		for i := range proc.mixedNamed {
			p := &proc.mixedNamed[i]
			if p.index == ordinal {
				if proof != nil {
					return fail(origin.value.Span)
				}
				proof = p
			}
		}
		if proof == nil || proof.origin != *origin {
			return fail(origin.value.Span)
		}
		var assignment *ValueAssignment
		for i := range checks.ValueAssignments {
			if a := &checks.ValueAssignments[i]; a.Span == item.Span {
				if assignment != nil {
					return fail(origin.value.Span)
				}
				assignment = a
			}
		}
		fact := origin.assignmentCall(assignment)
		if !origin.matchesCall(fact) || !reflect.DeepEqual(assignment, op.assignment.association) || !reflect.DeepEqual(fact, proof.listed) {
			return fail(origin.value.Span)
		}
		expected := boundAssignment{
			target:      boundLocation{id: origin.destination.id, site: origin.target, typ: "Long"},
			value:       boundValue{site: origin.value, typ: "Long", call: assembleBoundCall(fact, m.symbols, false)},
			association: assignment, conversion: letConversion{"Long", "Long"},
		}
		if expected.value.call == nil || !reflect.DeepEqual(*op.assignment, expected) {
			return fail(origin.value.Span)
		}
		for id, symbol := range originalSymbols {
			if (symbol.owner == proc.id || symbol.owner == origin.helper.id) && !reflect.DeepEqual(m.symbols[id], symbol) {
				return fail(symbol.name.Span)
			}
		}
		for id, symbol := range m.symbols {
			if symbol.owner == proc.id || symbol.owner == origin.helper.id {
				if _, ok := originalSymbols[id]; !ok {
					return fail(symbol.name.Span)
				}
			}
		}
	}
	if index != len(proc.operations) || namedCount != len(proc.mixedNamed) {
		return fail(proc.span)
	}
	return nil
}
