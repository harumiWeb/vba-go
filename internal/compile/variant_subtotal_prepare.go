package compile

import (
	"reflect"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Fresh parsing authenticates the detached syntax and its snapshot only.
// The semantic checks below walk original occurrences against the live facts.
func subtotalSyntaxFromSnapshot(module syntax.Module, checks *Result) (syntax.Module, *syntax.Item) {
	if !checks.runtimeVariantSlice || !checks.runtimeVariantSubtotal {
		return syntax.Module{}, nil
	}
	raw, err := parseSource(module.Source)
	if err != nil {
		return syntax.Module{}, nil
	}
	proc := variantSubtotalDeclaration(raw)
	if proc == nil || !sameSubtotalSyntax(module, raw) || !sameSubtotalSyntax(checks.sourceModule, raw) || !validSubtotalBody(*proc) {
		return syntax.Module{}, nil
	}
	return raw, proc
}

func matchesSubtotalChecks(module syntax.Module, checks *Result, symbols map[boundID]boundSymbol) bool {
	raw, proc := subtotalSyntaxFromSnapshot(module, checks)
	return proc != nil && verifySubtotal(raw, proc, checks, symbols, nil)
}

func (m *boundModule) hasVariantSubtotalSource() bool {
	return m.original != nil && (m.original.checks.runtimeVariantSubtotal || variantSubtotalDeclaration(m.original.module) != nil)
}

func (m *boundModule) validateVariantSubtotalEntry(proc *boundProcedure, isCallee bool) (bool, error) {
	reject := unsupported("Variant subtotal entry does not match its checked source", proc.span)
	if isCallee || len(m.procedures) != 1 || proc != &m.procedures[0] || m.original.module.Source != m.source {
		return false, reject
	}
	rest := *m
	rest.original, rest.procedures, rest.symbols = nil, nil, nil
	if !reflect.DeepEqual(rest, boundModule{source: m.source, execution: boundExecutionSupport{state: boundExecutionNotImplemented}}) {
		return false, reject
	}
	checks := &m.original.checks
	raw, declaration := subtotalSyntaxFromSnapshot(m.original.module, checks)
	if declaration == nil || !verifySubtotal(raw, declaration, checks, m.symbols, proc) {
		return false, reject
	}
	return true, nil
}

type subtotalVerification struct {
	procedure                   syntax.Item
	owner                       boundID
	array                       longLocalDeclaration
	names                       map[string]longLocalDeclaration
	symbols                     map[boundID]boundSymbol
	checks                      *Result
	bound                       bool
	assignment, condition, loop int
}

func subtotalDeclaration(item syntax.Item, role boundRole) longLocalDeclaration {
	return longLocalDeclaration{boundID{item.Name.Span, role}, item.Name, item.Type, item.Passing}
}

func verifySubtotal(raw syntax.Module, proc *syntax.Item, checks *Result, symbols map[boundID]boundSymbol, live *boundProcedure) bool {
	if !subtotalCheckInventory(raw, proc, checks) {
		return false
	}
	owner := subtotalDeclaration(*proc, boundProcedureRole)
	result := subtotalDeclaration(*proc, boundResultRole)
	array := subtotalDeclaration(proc.Parameters[0], boundParameterRole)
	v := subtotalVerification{
		procedure: *proc, owner: owner.id, array: array, symbols: symbols, checks: checks, bound: live != nil,
		names: map[string]longLocalDeclaration{strings.ToLower(result.name.Text): result},
	}
	parameters := []boundID{array.id}
	if mixedVariantFormals(*proc) {
		rate := subtotalDeclaration(proc.Parameters[1], boundParameterRole)
		v.names[strings.ToLower(rate.name.Text)] = rate
		parameters = append(parameters, rate.id)
	}
	body := proc.Body
	for len(body) > 0 && body[0].Kind == syntax.Local {
		local := subtotalDeclaration(body[0], boundLocalRole)
		v.names[strings.ToLower(local.name.Text)] = local
		body = body[1:]
	}
	if len(symbols) != len(v.names)+2 || !owner.matchesSymbol(symbols, owner.id, false) || !array.matchesSymbol(symbols, owner.id, false) {
		return false
	}
	for _, decl := range v.names {
		if !decl.matchesSymbol(symbols, owner.id, false) {
			return false
		}
	}
	var operations []boundOperation
	if live != nil {
		header := *live
		operations, header.operations = header.operations, nil
		if header.id != owner.id || header.span != proc.Span || header.result != result.id ||
			!slices.Equal(header.parameters, parameters) || header.execution.span != proc.Span ||
			!reflect.DeepEqual(header, boundProcedure{
				id: owner.id, span: proc.Span, result: result.id, parameters: parameters,
				execution: boundExecutionSupport{state: boundExecutionNotImplemented, span: proc.Span},
			}) {
			return false
		}
	}
	return v.statements(body, operations, longLocalDeclaration{}) &&
		v.assignment == len(checks.ValueAssignments) && v.condition == len(checks.conditions) && v.loop == len(checks.loops)
}

func subtotalCheckInventory(raw syntax.Module, proc *syntax.Item, checks *Result) bool {
	// These generic catalogs are syntax inventories. Compare their original
	// occurrences before consulting the checked semantic facts.
	catalog := checks.moduleNames
	decls := catalog.procedures[strings.ToLower(proc.Name.Text)]
	if !catalog.explicit || !catalog.complete || len(catalog.procedures) != 1 || len(decls) != 1 ||
		!sameSubtotalSyntax(decls[0], *proc) || len(catalog.variables) != 0 ||
		!sameSubtotalSyntax(catalog.literalCandidates, raw.NamedStringCandidates) ||
		!sameSubtotalSyntax(catalog.stringTokens, raw.StringDateTokens) ||
		len(checks.stringLocalSites) != len(proc.Body) {
		return false
	}
	ordinal := 0
	for i, statement := range proc.Body {
		sites := checks.stringLocalSites[statement.Span]
		if len(sites) != 1 || !sameSubtotalSyntax(sites[0], stringLocalDirectSite{
			procedure: proc.Span, statement: statement, sourceIndex: i, opIndex: ordinal,
		}) {
			return false
		}
		if statement.Kind != syntax.Local {
			ordinal++
		}
	}
	rest := *checks
	rest.moduleNames, rest.stringLocalSites, rest.sourceModule = moduleDeclarations{}, nil, syntax.Module{}
	rest.ValueAssignments, rest.conditions, rest.loops = nil, nil, nil
	return reflect.DeepEqual(rest, Result{runtimeVariantSlice: true, runtimeVariantSubtotal: true})
}

func (v *subtotalVerification) local(use syntax.Atom) longLocalDeclaration {
	return v.names[strings.ToLower(use.Text)]
}

func (v *subtotalVerification) statements(items []syntax.Item, ops []boundOperation, counter longLocalDeclaration) bool {
	if v.bound && len(items) != len(ops) {
		return false
	}
	for i, item := range items {
		var op boundOperation
		if v.bound {
			op = ops[i]
		}
		switch item.Kind {
		case syntax.Assignment, syntax.ArithmeticAssignment, syntax.ValueAssignment:
			if v.bound && (op.assignment == nil || op != (boundOperation{span: item.Span, assignment: op.assignment})) ||
				!v.assignmentAt(item, op.assignment, counter) {
				return false
			}
		case syntax.ForNext:
			if v.bound && (op.loop == nil || op != (boundOperation{span: item.Span, loop: op.loop})) || !v.loopAt(item, op.loop) {
				return false
			}
		case syntax.BlockIf:
			if v.bound && (op.branch == nil || op != (boundOperation{span: item.Span, branch: op.branch})) || !v.conditionAt(item, op.branch, counter) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

var subtotalDoubleLet = letConversion{"Double", "Double"}

func (v *subtotalVerification) assignmentAt(item syntax.Item, bound *boundAssignment, counter longLocalDeclaration) bool {
	if v.assignment >= len(v.checks.ValueAssignments) {
		return false
	}
	fact := &v.checks.ValueAssignments[v.assignment]
	v.assignment++
	decl := v.local(item.Name)
	dst := typedResultDestination{v.owner, decl, item.Name}
	expected := ValueAssignment{Span: item.Span, Target: item.Name, Declaration: decl.name, TargetType: decl.typ,
		Value: item.Value, SourceType: "Double", FunctionResult: decl.id.role == boundResultRole}
	head := *fact
	head.expression = nil
	if head != expected || !dst.matchesDeclaredLet(item.Span.Source(), v.symbols, fact, "Double") {
		return false
	}
	var value *boundValue
	if bound != nil {
		if bound.association != fact || bound.integer != nil || bound.conversion != subtotalDoubleLet ||
			bound.target != (boundLocation{id: decl.id, site: item.Name, typ: "Double"}) {
			return false
		}
		value = &bound.value
	}
	if decl.id.role == boundResultRole && mixedVariantFormals(v.procedure) {
		raw := doubleResultRHS(v.procedure, item)
		if raw == nil || raw.Site != item.Value {
			return false
		}
		start, end := item.Value.Span.Bounds()
		scope := doubleSourceScope{procedure: v.procedure, names: v.names}
		return scope.expressionType(raw, fact.expression, value, start, end, item.Expression != nil, true) == "Double"
	}
	if item.Kind == syntax.Assignment {
		return v.read(item.Value, v.local(item.Value), "Double", fact.expression, value)
	}
	return v.double(item.Arithmetic, fact.expression, value, counter, subtotalSumRoot)
}

func (v *subtotalVerification) loopAt(item syntax.Item, bound *boundFor) bool {
	if v.loop >= len(v.checks.loops) {
		return false
	}
	fact := v.checks.loops[v.loop]
	v.loop++
	raw := item.For
	counter := v.local(item.Name)
	next := v.local(raw.NextName)
	if fact.span != item.Span || fact.counter != counter.name || fact.next != next.name || !fact.defaultStep || fact.step != nil {
		return false
	}
	var start, end *boundValue
	var body []boundOperation
	if bound != nil {
		if bound.counter != (boundLocation{id: counter.id, site: item.Name, typ: "Long"}) ||
			bound.next != next.id || bound.nextName != raw.NextName || bound.nextSite != raw.NextSite || !bound.defaultStep ||
			!subtotalConversion(bound.start.conversion, "Long", "Double") ||
			!subtotalConversion(bound.limit.conversion, "Long", "Double") ||
			!subtotalConversion(bound.step.conversion, "Integer", "Double") ||
			!reflect.DeepEqual(bound.step.value, boundValue{typ: "Integer"}) {
			return false
		}
		start, end, body = &bound.start.value, &bound.limit.value, bound.body
	}
	return v.arrayBound(raw.Start, fact.start, start, intrinsic.LBound) &&
		v.arrayBound(raw.Limit, fact.limit, end, intrinsic.UBound) && v.statements(item.Body, body, counter)
}

func (v *subtotalVerification) conditionAt(item syntax.Item, bound *boundIf, counter longLocalDeclaration) bool {
	if v.condition >= len(v.checks.conditions) {
		return false
	}
	fact := &v.checks.conditions[v.condition]
	v.condition++
	if fact.span != item.Span || fact.singleCase != nil || !subtotalConversion(fact.conversion, "Boolean", "Boolean") {
		return false
	}
	var value *boundValue
	var thenOps, elseOps []boundOperation
	if bound != nil {
		if bound.contextType != "Boolean" || !subtotalConversion(bound.conversion, "Boolean", "Boolean") ||
			bound.elseSite != item.Else || bound.endSite != item.End {
			return false
		}
		value, thenOps, elseOps = &bound.condition, bound.then, bound.otherwise
	}
	return v.elementCall(item.Condition, &fact.value, value, counter, intrinsic.IsNumeric, "Boolean") &&
		v.statements(item.Body, thenOps, counter) && v.statements(item.Alternative, elseOps, counter)
}

func subtotalConversion(edge *letConversion, from, to string) bool {
	return edge != nil && *edge == (letConversion{from, to})
}

// Only syntax and syntax inventories use reflection to compare complete raw
// structure. Traversal follows the freshly parsed acyclic syntax, and spans
// keep their snapshot identity even when separate snapshots contain equal text.
func sameSubtotalSyntax(got, want any) bool {
	return matchSubtotalSyntax(reflect.ValueOf(got), reflect.ValueOf(want))
}

func matchSubtotalSyntax(got, want reflect.Value) bool {
	switch want.Type() {
	case reflect.TypeFor[source.Span](), reflect.TypeFor[source.Snapshot]():
		return got.Equal(want)
	}
	switch want.Kind() {
	case reflect.Pointer:
		if got.IsNil() || want.IsNil() {
			return got.IsNil() == want.IsNil()
		}
		return matchSubtotalSyntax(got.Elem(), want.Elem())
	case reflect.Struct:
		for i := 0; i < want.NumField(); i++ {
			if !matchSubtotalSyntax(got.Field(i), want.Field(i)) {
				return false
			}
		}
	case reflect.Slice:
		if got.Len() != want.Len() || got.IsNil() != want.IsNil() {
			return false
		}
		for i := 0; i < want.Len(); i++ {
			if !matchSubtotalSyntax(got.Index(i), want.Index(i)) {
				return false
			}
		}
	default:
		return got.Equal(want)
	}
	return true
}
