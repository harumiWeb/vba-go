package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Only inspect parser-produced statements here. In assembly and preparation
// they come from a fresh projection of the immutable source snapshot.
func doubleResultBody(module syntax.Module, proc *syntax.Item) doubleBody {
	if proc == nil || !uniquePairFormalNames(*proc) {
		return doubleBody{}
	}
	text := module.Source.Text()
	optionStart, optionEnd := module.Items[0].Span.Bounds()
	procStart, procEnd := proc.Span.Bounds()
	if module.Items[0].Span.Source() != module.Source || optionEnd > procStart ||
		!variantTrivia(text[:optionStart]) || !subtotalWords(text[optionStart:optionEnd], "Option Explicit") ||
		!variantLineGap(text[optionEnd:procStart]) || !variantTrivia(text[procEnd:]) {
		return doubleBody{}
	}
	body, invalid := strictDoubleBodySource(*proc)
	if invalid != nil {
		return doubleBody{}
	}
	for _, stmt := range proc.Body[body.locals:] {
		if rawLongResult(doubleAssignmentRHS(stmt), proc.Name.Text) {
			body.scope.resultReads = true
			return body
		}
	}
	return doubleBody{}
}

func (b doubleBody) matchesResultReadChecks(m *boundModule, original syntax.Module, r *Result) bool {
	if !r.runtimeVariantSlice || r.runtimeVariantArrayEntry || r.runtimeVariantSubtotal ||
		r.doubleIfSite.HasLocation() ||
		r.sourceModule.Source != original.Source || !sameResultArithmeticEvidence(original, r.sourceModule) ||
		len(r.Assignments)+len(r.Calls)+len(r.Jumps)+len(r.conditions)+len(r.exits)+len(r.loops)+len(r.dynamicRedims)+
			len(r.Gaps)+len(r.Violations)+len(r.labels)+len(r.selectorOrigins)+len(r.uncheckedCaseBodies)+len(r.mixedNamed) != 0 ||
		len(r.ValueAssignments) != len(b.scope.procedure.Body)-b.locals {
		return false
	}
	return b.matchesSymbols(original, m.symbols)
}

func (b doubleBody) resultReadProcedure() boundProcedure {
	proc := b.scope.procedure
	return boundProcedure{
		id: b.owner, span: proc.Span, result: b.destination(proc.Name).declaration.id,
		execution:  boundExecutionSupport{state: boundExecutionNotImplemented, span: proc.Span},
		parameters: []boundID{{proc.Parameters[0].Name.Span, boundParameterRole}, {proc.Parameters[1].Name.Span, boundParameterRole}},
	}
}

func assembleDoubleResultReads(module syntax.Module, r *Result, symbols map[boundID]boundSymbol, original syntax.Module, proc *syntax.Item) *boundModule {
	body := doubleResultBody(original, proc)
	if !body.scope.resultReads {
		return nil
	}
	statements := proc.Body[body.locals:]
	m := &boundModule{source: module.Source, symbols: symbols,
		execution: boundExecutionSupport{state: boundExecutionNotImplemented}}
	if r.doubleEntrySnapshot != original.Source || module.Source != original.Source || !sameResultArithmeticEvidence(original, module) ||
		!body.matchesResultReadChecks(m, original, r) {
		return incompleteBoundAt(module.Source, r, statements[0].Span)
	}
	modes := make([]resultReadMode, len(statements))
	for i, stmt := range statements {
		fact := &r.ValueAssignments[i]
		modes[i] = body.resultReadMode(stmt)
		if !body.destination(stmt.Name).matchesLet(m, fact, "Double") || !body.assignment(stmt, fact, nil) {
			return incompleteBoundAt(module.Source, r, stmt.Span)
		}
	}

	if !body.complete() {
		return incompleteBoundAt(module.Source, r, proc.Span)
	}

	// Build only after every checked RHS has matched. The mode at each
	// assignment records the result-store proof from before its RHS.
	procedure := body.resultReadProcedure()
	for i, stmt := range statements {
		fact := &r.ValueAssignments[i]
		value, ok := makeBoundOperand(fact.expression, symbols, resultContext{
			mode: modes[i], raw: doubleAssignmentRHS(stmt), doubleEntry: &body,
		})
		if !ok {
			return incompleteBoundAt(module.Source, r, stmt.Span)
		}
		assignment := body.destination(stmt.Name).bindLet(m, fact, value)
		if assignment == nil {
			return incompleteBoundAt(module.Source, r, stmt.Span)
		}
		procedure.operations = append(procedure.operations, boundOperation{span: stmt.Span, assignment: assignment})
	}
	m.original = retainBoundSourceEvidence(module, r)
	m.original.checks.sourceModule = r.sourceModule
	m.original.doubleResultAssignments = r.ValueAssignments
	for i := range m.original.checks.ValueAssignments {
		fact := &m.original.checks.ValueAssignments[i]
		fact.expression = freezeResultArithmeticExpression(fact.expression)
	}
	m.procedures = []boundProcedure{procedure}
	return m
}

func (m *boundModule) validateDoubleResultReads(owner *boundProcedure, isCallee bool) (map[int]*boundAssignment, error) {
	var original syntax.Module
	var proc *syntax.Item
	if strings.Contains(strings.ToLower(m.source.Text()), "double") {
		original, proc, _ = originalDoubleIf(m.source)
	}
	body := doubleResultBody(original, proc)
	if !body.scope.resultReads {
		if m.original != nil && len(m.original.doubleResultAssignments) != 0 {
			return nil, unsupported("Double result reads require their original source", owner.span)
		}
		return nil, nil
	}
	reject := unsupported("Double result reads do not match their checked source", owner.span)
	if isCallee || m.original == nil || !m.coverage.complete() || len(m.byrefArguments) != 0 ||
		m.doubleIfSnapshot.IsValid() || m.doubleIfSite.HasLocation() ||
		len(m.procedures) != 1 || owner != &m.procedures[0] ||
		m.original.checks.doubleEntrySnapshot.IsValid() ||
		m.original.module.Source != original.Source || !sameResultArithmeticEvidence(original, m.original.module) ||
		!body.matchesResultReadChecks(m, original, &m.original.checks) {
		return nil, reject
	}
	statements := proc.Body[body.locals:]
	if len(owner.operations) != len(statements) || len(m.original.doubleResultAssignments) != len(statements) {
		return nil, reject
	}
	header := *owner
	header.operations = nil
	if !sameResultArithmeticEvidence(body.resultReadProcedure(), header) {
		return nil, reject
	}
	reads := make(map[int]*boundAssignment)
	for i, stmt := range statements {
		op := owner.operations[i]
		live := &m.original.doubleResultAssignments[i]
		fact := &m.original.checks.ValueAssignments[i]
		dst := body.destination(stmt.Name)
		if op.assignment == nil || op != (boundOperation{span: stmt.Span, assignment: op.assignment}) ||
			op.assignment.association != live ||
			!dst.matchesLet(m, fact, "Double") ||
			!body.assignmentScope().matchesAssignment(stmt, dst, live, op.assignment) ||
			!body.assignment(stmt, fact, nil) {
			return nil, unsupported("Double assignment does not match its checked source", stmt.Span)
		}
		if rawLongResult(doubleAssignmentRHS(stmt), proc.Name.Text) {
			reads[i] = op.assignment
		}
	}
	if !body.complete() {
		return nil, reject
	}
	return reads, nil
}
