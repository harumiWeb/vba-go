package compile

import (
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type trimActualUse struct {
	raw, checked, receipts int
	receipt                trimActualReceipt
	call                   *boundCall
	consumed               bool
}

// Match the retained source and checked records to each emitted root call,
// then consume the call at its actual position. This state belongs to one
// preparation, including calls made before the reachable visited shortcut.
func (m *boundModule) validateTrimActualPreparation(proc *boundProcedure) error {
	fail := func(s source.Span) error {
		return unsupported("Trim actual lacks independent direct source, checked and Bound evidence", s)
	}
	uses := make(map[source.Span]trimActualUse)
	var rawOrder, checkedOrder []source.Span
	if m.original != nil {
		rawOrder = m.original.trimActualOrder[proc.id]
		checkedOrder = m.original.trimCheckedOrder[proc.id]
	}
	for _, span := range rawOrder {
		u := uses[span]
		u.raw++
		uses[span] = u
	}
	for _, span := range checkedOrder {
		u := uses[span]
		u.checked++
		uses[span] = u
	}
	for _, receipt := range proc.trimActuals {
		u := uses[receipt.statement]
		u.receipt = receipt
		u.receipts++
		uses[receipt.statement] = u
	}
	if m.original != nil {
		for _, raw := range m.original.module.Items {
			if (boundID{raw.Name.Span, boundProcedureRole}) != proc.id {
				continue
			}
			for _, item := range raw.Body {
				if !rawLongExpression(m.original.checks.moduleNames, item) {
					continue
				}
				p, ok := m.original.checks.trimActualSource(raw, *item.Expression)
				if !ok || !p.matchesCaller(proc) {
					return fail(item.Span)
				}
				u := uses[item.Span]
				if u.receipts != 1 || u.receipt.owner != proc.id || u.receipt.index != p.index ||
					u.receipt.index < 0 || u.receipt.index >= len(proc.operations) {
					return fail(item.Span)
				}
				op := proc.operations[u.receipt.index]
				if op.assignment == nil || op != (boundOperation{span: p.statement, assignment: op.assignment}) {
					return fail(item.Span)
				}
				if u.raw != 1 || u.checked != 1 || u.call != nil || !m.matchesTrimAssignment(p, item, op.assignment) {
					return fail(p.value.Span)
				}
				u.call = op.assignment.value.call
				uses[item.Span] = u
			}
		}
	}
	for i, op := range proc.operations {
		u := uses[op.span]
		for _, call := range operationCalls(op) {
			if trimExpressionCall(call.fact) || call == u.call {
				if u.call != call || u.receipt.index != i || u.consumed {
					return fail(op.span)
				}
				u.consumed = true
			}
		}
		if u.call != nil {
			if u.receipt.index == i && !u.consumed {
				return fail(op.span)
			}
			uses[op.span] = u
		}
	}

	// Report retained source and checked residues in source order, and then
	// unconsumed receipts in the order in which the assembler appended them.
	site := func(span source.Span) source.Span {
		if !trimContains(proc.span, span) {
			return proc.span
		}
		return span
	}
	var firstDiagnostic, firstPosition source.Span
	found, positioned := false, false
	consider := func(diagnostic, position source.Span) {
		located := trimContains(proc.span, position)
		if !found || located && (!positioned || earlierArithmeticSpan(position, firstPosition)) {
			firstDiagnostic, firstPosition = diagnostic, position
			found, positioned = true, located
		}
	}
	for _, order := range [][]source.Span{rawOrder, checkedOrder} {
		for _, span := range order {
			if uses[span].call == nil {
				consider(span, span)
			}
		}
	}
	if m.original != nil {
		for _, residue := range m.original.trimCheckedResidue[proc.id] {
			consider(residue.diagnostic, residue.position)
		}
	}
	if found {
		return fail(site(firstDiagnostic))
	}
	for _, receipt := range proc.trimActuals {
		if !uses[receipt.statement].consumed {
			return fail(site(receipt.statement))
		}
	}
	// An unowned occurrence must also be rejected, after the existing
	// procedure-scoped diagnostics and receipt checks have had priority.
	if m.original != nil && len(m.original.trimCheckedResidue[boundID{}]) != 0 {
		return fail(proc.span)
	}
	return nil
}

func (p trimActualEvidence) matchesCaller(proc *boundProcedure) bool {
	if p.caller != proc.span || p.owner.id != proc.id ||
		proc.result != (boundID{p.owner.name.Span, boundResultRole}) || len(proc.parameters) != p.parameterCount {
		return false
	}
	for i, id := range proc.parameters {
		if id != p.callerParameters[i].id {
			return false
		}
	}
	return p.leafDeclaration.id.role != boundParameterRole ||
		p.leafFormal >= 0 && p.leafFormal < len(proc.parameters) && proc.parameters[p.leafFormal] == p.leafDeclaration.id
}

func (m *boundModule) matchesTrimAssignment(p trimActualEvidence, item syntax.Item, a *boundAssignment) bool {
	if m.original.module.Source != m.source || a.integer != nil ||
		a.target != (boundLocation{id: p.destination.id, site: p.target, typ: "Long"}) ||
		a.conversion != (letConversion{"Long", "Long"}) {
		return false
	}
	live, frozen := m.trimCheckedCalls(p, item, a.association)
	rhs := a.value
	call := rhs.call
	rhs.call = nil
	if live == nil || !(declaredRead{use: p.value, typ: "Long"}).matchesBoundLeaf(rhs) ||
		!p.matchesSymbols(m) || !p.matchesBoundCall(call, live, frozen) {
		return false
	}
	found := false
	for i := range m.procedures {
		callee := &m.procedures[i]
		if callee.id != p.helper.id {
			continue
		}
		if found || callee.span != p.callee || callee.result != (boundID{p.helper.name.Span, boundResultRole}) ||
			len(callee.parameters) != 1 || callee.parameters[0] != p.formal.id {
			return false
		}
		found = true
	}
	return found
}
