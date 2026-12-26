package compile

import (
	"reflect"
	"slices"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Value-only source witnesses are independent of the checked condition and
// Bound inventories. They describe only the finite parameter-selector route.
type selectorSourceCall struct {
	owner, target boundID
	site          source.Span
}

func retainFormalSelectorSource(dst *boundSourceEvidence, r *Result) {
	for _, c := range r.conditions {
		p := c.singleCase
		if p == nil || p.formal == (selectorFormal{}) {
			continue
		}
		if dst.formalCases == nil {
			dst.formalCases = make(map[boundID][]caseEvidence)
		}
		copy := *p
		copy.yes, copy.no = slices.Clone(p.yes), slices.Clone(p.no)
		copy.rhs = make(map[source.Span][]caseOperand, len(p.rhs))
		for site, operands := range p.rhs {
			copy.rhs[site] = slices.Clone(operands)
		}
		dst.formalCases[p.owner] = append(dst.formalCases[p.owner], copy)
	}
	for _, c := range r.Calls {
		target := boundID{c.Declaration.Span, boundProcedureRole}
		if len(dst.formalCases[target]) == 0 {
			continue
		}
		for _, p := range dst.module.Items {
			if p.Kind != syntax.Function && p.Kind != syntax.Sub {
				continue
			}
			lo, hi := p.Span.Bounds()
			start, end := c.Span.Bounds()
			if p.Span.Source() == c.Span.Source() && start >= lo && end <= hi {
				dst.formalCalls = append(dst.formalCalls, selectorSourceCall{boundID{p.Name.Span, boundProcedureRole}, target, c.Span})
			}
		}
	}
}

func (m *boundModule) hasFormalSelector(id boundID) bool {
	return len(m.selectorOrigins[id]) != 0 || m.original != nil && len(m.original.formalCases[id]) != 0
}

// Run before generic result/formal checks, as well as directly before slot
// assignment. A mismatched ordinal must retain the original Case site.
func (m *boundModule) validateFormalSelectorPreparation(proc *boundProcedure) error {
	var originals []caseEvidence
	if m.original != nil {
		originals = m.original.formalCases[proc.id]
	}
	fail := func(site source.Span) error {
		return unsupported("parameter Select Case lacks matching original formal and Case evidence", site)
	}
	if len(originals) == 0 {
		for _, p := range proc.cases {
			if p.formal != (selectorFormal{}) {
				return fail(p.span)
			}
		}
		if site := m.invalidSelectorOrigin(proc); site.HasLocation() {
			return fail(site)
		}
		return nil
	}
	if m.original.module.Source != m.source {
		return fail(originals[0].span)
	}
	var raw *syntax.Item
	for i := range m.original.module.Items {
		p := &m.original.module.Items[i]
		if (boundID{p.Name.Span, boundProcedureRole}) == proc.id {
			if raw != nil {
				return fail(originals[0].span)
			}
			raw = p
		}
	}
	if raw == nil || proc.span != raw.Span || !uniqueStringResultMember(m.original.module, *raw) {
		return fail(originals[0].span)
	}
	count := 0
	for _, expected := range originals {
		if proc.result != (boundID{raw.Name.Span, boundResultRole}) || len(proc.parameters) != 1 ||
			proc.parameters[0] != expected.formal.id || !expected.symbolsMatch(m) || !expected.matchesResult(m, proc.result) {
			return fail(expected.span)
		}
		ordinal, found := 0, false
		for _, item := range raw.Body {
			if item.Kind == syntax.Local {
				continue
			}
			if item.Span == expected.span {
				proof, ok := caseSource(*raw, item)
				if !ok || !proof.sameSource(&expected) || found {
					return fail(expected.span)
				}
				found = true
				var actual *caseEvidence
				for i := range proc.cases {
					if p := &proc.cases[i]; p.span == expected.span {
						if actual != nil {
							return fail(expected.span)
						}
						actual = p
					}
				}
				if actual == nil || actual.index != ordinal || !actual.sameSource(&expected) ||
					!reflect.DeepEqual(actual.rhs, expected.rhs) || m.selectorOrigins[proc.id][expected.span] != expected.formal ||
					ordinal >= len(proc.operations) || proc.operations[ordinal].span != expected.span {
					return fail(expected.span)
				}
				count++
			}
			ordinal++
		}
		if !found {
			return fail(expected.span)
		}
	}
	marked := 0
	for _, p := range proc.cases {
		if p.formal != (selectorFormal{}) {
			marked++
		}
	}
	if count != marked || count != len(m.selectorOrigins[proc.id]) {
		return fail(originals[0].span)
	}
	return m.validateCases(proc)
}
