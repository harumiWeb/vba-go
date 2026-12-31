package compile

import (
	"maps"
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

type doubleBodyFlow struct {
	stored, read map[boundID]bool
	result       bool
}

type doubleBody struct {
	scope  doubleSourceScope
	owner  boundID
	locals int
}

func doubleBodySource(proc syntax.Item) (doubleBody, *syntax.Item) {
	body, invalid := strictDoubleBodySource(proc)
	if invalid == nil || body.locals != 0 {
		return body, invalid
	}

	// The old result-only path consumed the parser's selected statements.
	// A source gap can contain directives or a skipped branch. Before using
	// that path, recover the original projection on the same snapshot.
	for _, item := range proc.Body {
		if doubleResultRHS(proc, item) == nil {
			return body, invalid
		}
	}
	module, err := parseSourceInContext(proc.Span.Source(), nil, true)
	if err == nil {
		if original := doubleEntrySource(module); original != nil && reflect.DeepEqual(*original, proc) {
			return body, nil
		}
	}
	return body, invalid
}

func strictDoubleBodySource(proc syntax.Item) (doubleBody, *syntax.Item) {
	src := proc.Span.Source()
	text := src.Text()
	_, previous := proc.Type.Span.Bounds()
	_, end := proc.Span.Bounds()
	tail := strings.LastIndexByte(text[:end], '\n') + 1
	body := newDoubleBody(proc)
	body.scope.integerLocalStores = true
	if tail <= previous || !subtotalWords(text[tail:end], "End Function") {
		return body, &proc
	}
	for i, item := range proc.Body {
		lo, hi := item.Span.Bounds()
		if item.Span.Source() != src || lo < previous || hi > tail || hi <= lo ||
			!variantLineGap(text[previous:lo]) {
			return body, &item
		}
		previous = hi
		if item.Kind == syntax.Local {
			if i != body.locals || !body.addLocal(item) {
				return body, &item
			}
			continue
		}
		role := body.destination(item.Name).declaration.id.role
		if (role != boundLocalRole && role != boundResultRole) || doubleAssignmentRHS(item) == nil {
			return body, &item
		}
	}
	if !variantTrivia(text[previous:tail]) {
		return body, &proc
	}
	return body, nil
}

func newDoubleBody(proc syntax.Item) doubleBody {
	body := doubleBody{
		scope: doubleSourceScope{
			procedure: proc,
			names:     make(map[string]longLocalDeclaration),
			flow:      &doubleBodyFlow{stored: make(map[boundID]bool), read: make(map[boundID]bool)},
		},
		owner: boundID{proc.Name.Span, boundProcedureRole},
	}
	for _, parameter := range proc.Parameters {
		body.scope.names[strings.ToLower(parameter.Name.Text)] = subtotalDeclaration(parameter, boundParameterRole)
	}
	body.scope.names[strings.ToLower(proc.Name.Text)] = subtotalDeclaration(proc, boundResultRole)
	return body
}

func (b *doubleBody) addLocal(item syntax.Item) bool {
	key := strings.ToLower(item.Name.Text)
	if b.scope.names[key] != (longLocalDeclaration{}) || !doubleLocalSource(item) {
		return false
	}
	b.scope.names[key] = subtotalDeclaration(item, boundLocalRole)
	b.locals++
	return true
}

func doubleLocalSource(item syntax.Item) bool {
	src := item.Span.Source()
	lo, hi := item.Span.Bounds()
	ns, ne := item.Name.Span.Bounds()
	ts, te := item.Type.Span.Bounds()
	if !reflect.DeepEqual(item, syntax.Item{Kind: syntax.Local, Span: item.Span, Grammar: item.Grammar,
		Name: item.Name, Type: item.Type, SimpleType: item.SimpleType}) ||
		!syntax.IsPlainIdentifier(item.Name.Text) || !strings.EqualFold(item.Type.Text, "Double") ||
		!longLocalToken(src, item.Name, lo, hi) || !longLocalToken(src, item.Type, ne, hi) {
		return false
	}
	text := src.Text()
	return subtotalWords(text[lo:ns], "Dim") && subtotalWords(text[ne:ts], "As") &&
		strings.TrimSpace(text[te:hi]) == ""
}

func (b doubleBody) destination(use syntax.Atom) typedResultDestination {
	return typedResultDestination{b.owner, b.scope.names[strings.ToLower(use.Text)], use}
}

func (b doubleBody) resultReadMode(item syntax.Item) resultReadMode {
	if b.scope.flow.result && b.destination(item.Name).declaration.id.role == boundResultRole {
		return doubleResultRoot
	}
	return doubleResultInitial
}

func (b doubleBody) assignmentScope() doubleSourceScope {
	scope := b.scope
	flow := *scope.flow
	flow.read = make(map[boundID]bool)
	scope.flow = &flow
	return scope
}

func (b doubleBody) assignment(item syntax.Item, fact *ValueAssignment, bound *boundAssignment) bool {
	dst := b.destination(item.Name)
	scope := b.assignmentScope()
	if !scope.matchesAssignment(item, dst, fact, bound) {
		return false
	}
	// The entire RHS sees only earlier stores. Publish its reads and store
	// only after the assignment has matched.
	maps.Copy(b.scope.flow.read, scope.flow.read)
	if dst.declaration.id.role == boundLocalRole {
		b.scope.flow.stored[dst.declaration.id] = true
	} else {
		b.scope.flow.result = true
	}
	return true
}

func (b doubleBody) complete() bool {
	// Preserve the existing zero-local profile.
	return b.locals == 0 || b.scope.flow.result &&
		len(b.scope.flow.stored) == b.locals && len(b.scope.flow.read) == b.locals
}

// Compare the complete statement sequence before constructing recursive
// Bound operands from the checked expressions.
func (m *boundModule) verifiedDoubleBody(module syntax.Module, r *Result) (*syntax.Item, doubleBody) {
	var empty doubleBody
	if !r.runtimeVariantSlice || len(r.Assignments) != 0 || len(r.Calls) != 0 {
		return nil, empty
	}
	raw := doubleEntrySource(module)
	if raw == nil || !uniquePairFormalNames(*raw) {
		return nil, empty
	}
	body, invalid := doubleBodySource(*raw)
	if invalid != nil || !body.matchesSymbols(module, m.symbols) || len(r.ValueAssignments) != len(raw.Body)-body.locals {
		return nil, empty
	}
	if body.locals != 0 {
		original, originalProc, _ := originalDoubleIf(module.Source)
		if originalProc == nil || !sameResultArithmeticEvidence(original, module) ||
			!sameResultArithmeticEvidence(original, r.sourceModule) {
			return nil, empty
		}
	}
	for i, stmt := range raw.Body[body.locals:] {
		fact := &r.ValueAssignments[i]
		if !body.matchesCheckedAssignment(m, stmt, fact) {
			return nil, empty
		}
	}
	if !body.complete() {
		return nil, empty
	}
	return raw, body
}

// The source verifier derives the expression type before choosing the store
// conversion. Grouping does not change the root operation.
func doubleLetConversion(raw *syntax.Expression, typ string, role boundRole, integerLocalStores bool) letConversion {
	switch {
	case typ == "Double":
		return letConversion{"Double", "Double"}
	case typ == "Integer" && integerLocalStores && role == boundLocalRole:
		for raw != nil && raw.Kind == syntax.GroupExpression {
			raw = raw.Left
		}
		if raw != nil && raw.Kind == syntax.BinaryExpression {
			return letConversion{"Integer", "Double"}
		}
	}
	return letConversion{}
}

func (b doubleBody) matchesCheckedAssignment(m *boundModule, stmt syntax.Item, fact *ValueAssignment) bool {
	dst := b.destination(stmt.Name)
	return dst.matchesDeclaredDestination(m.source, m.symbols, fact) && b.assignment(stmt, fact, nil)
}

func (b doubleBody) bindAssignment(m *boundModule, stmt syntax.Item, fact *ValueAssignment, value boundValue) *boundAssignment {
	dst := b.destination(stmt.Name)
	conversion := doubleLetConversion(doubleAssignmentRHS(stmt), value.typ, dst.declaration.id.role, b.scope.integerLocalStores)
	if conversion.to != "Double" || fact.SourceType != conversion.from ||
		!dst.matchesDeclaredDestination(m.source, m.symbols, fact) {
		return nil
	}
	return &boundAssignment{
		target: boundLocation{id: dst.declaration.id, site: dst.use, typ: conversion.to},
		value:  value, association: fact, conversion: conversion,
	}
}

func (b doubleBody) matchesOperation(m *boundModule, stmt syntax.Item, op boundOperation, fact, live *ValueAssignment) bool {
	dst := b.destination(stmt.Name)
	if op.assignment == nil || op != (boundOperation{span: stmt.Span, assignment: op.assignment}) ||
		!dst.matchesDeclaredDestination(m.source, m.symbols, fact) {
		return false
	}
	if live == nil {
		return b.assignment(stmt, fact, op.assignment)
	}
	return op.assignment.association == live &&
		b.assignmentScope().matchesAssignment(stmt, dst, live, op.assignment) &&
		b.assignment(stmt, fact, nil)
}

func retainDoubleAssignments(evidence *boundSourceEvidence) {
	for i := range evidence.checks.ValueAssignments {
		fact := &evidence.checks.ValueAssignments[i]
		fact.expression = freezeResultArithmeticExpression(fact.expression)
	}
}

func (b doubleBody) matchesSymbols(module syntax.Module, symbols map[boundID]boundSymbol) bool {
	if len(symbols) != 2+len(b.scope.procedure.Parameters)+b.locals {
		return false
	}
	match := true
	visitBoundDeclarations(module, func(expected boundSymbol) {
		match = match && sameBoundSymbol(symbols[expected.id], expected)
	})
	return match
}
