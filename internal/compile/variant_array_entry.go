package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func hasScalarVariantFormal(proc syntax.Item) bool {
	for _, formal := range proc.Parameters {
		if formal.ParamArray == (syntax.Atom{}) && strings.EqualFold(formal.Type.Text, "Variant") {
			return true
		}
	}
	return false
}

// indexedVariantResult keeps the intrinsic and the result assignment paired.
func indexedVariantResult(resultType string) (intrinsic.ID, letConversion) {
	switch {
	case strings.EqualFold(resultType, "Long"):
		return intrinsic.VarType, letConversion{"Integer", "Long"}
	case strings.EqualFold(resultType, "Double"):
		return intrinsic.CDbl, letConversion{"Double", "Double"}
	default:
		return intrinsic.Invalid, letConversion{}
	}
}

func variantArrayDeclaration(module syntax.Module) *syntax.Item {
	return externalArrayDeclaration(module, false)
}

func variantSubtotalDeclaration(module syntax.Module) *syntax.Item {
	return externalArrayDeclaration(module, true)
}

func mixedVariantFormals(proc syntax.Item) bool {
	return len(proc.Parameters) == 2 && strings.EqualFold(proc.Parameters[0].Type.Text, "Variant") &&
		strings.EqualFold(proc.Parameters[1].Type.Text, "Double")
}

func externalArrayDeclaration(module syntax.Module, subtotal bool) *syntax.Item {
	if len(module.Items) != 2 || !module.TokenInventoryComplete ||
		len(module.Recovery) != 0 || len(module.MissingLetExpressions) != 0 {
		return nil
	}
	option, proc := module.Items[0], &module.Items[1]
	src := module.Source
	os, oe := option.Span.Bounds()
	ps, pe := proc.Span.Bounds()
	procShape := *proc
	procShape.Parameters, procShape.Body = nil, nil
	resultIntrinsic, _ := indexedVariantResult(proc.Type.Text)
	mixed := subtotal && mixedVariantFormals(*proc)
	types := []string{"Variant", "Long"}
	if subtotal {
		types = types[:1]
		if mixed {
			types = append(types, "Double")
		}
		if resultIntrinsic != intrinsic.CDbl {
			return nil
		}
	}
	if option.Kind != syntax.Explicit || option.Span.Source() != src || proc.Span.Source() != src || oe > ps ||
		!reflect.DeepEqual(option, syntax.Item{Kind: syntax.Explicit, Span: option.Span, Grammar: "option_statement"}) ||
		!reflect.DeepEqual(procShape, syntax.Item{Kind: syntax.Function, Span: proc.Span, Grammar: "function_declaration", Name: proc.Name, Type: proc.Type}) ||
		!variantTrivia(strings.TrimPrefix(src.Text()[:os], "\ufeff")) || !variantLineGap(src.Text()[oe:ps]) ||
		!variantTrivia(src.Text()[pe:]) ||
		!strings.EqualFold(strings.Join(strings.Fields(src.Text()[os:oe]), " "), "Option Explicit") ||
		proc.Kind != syntax.Function || proc.Private || !scalarDeclaration(*proc) || len(proc.Parameters) != len(types) ||
		resultIntrinsic == intrinsic.Invalid {
		return nil
	}
	ns, ne := proc.Name.Span.Bounds()
	ts, te := proc.Type.Span.Bounds()
	if !longLocalToken(src, proc.Name, ps, pe) || !longLocalToken(src, proc.Type, ne, pe) ||
		!strings.EqualFold(strings.Join(strings.Fields(src.Text()[ps:ns]), " "), "Public Function") ||
		!mixed && strings.ContainsAny(src.Text()[ps:te], "\r\n") ||
		mixed && !strings.EqualFold(horizontalWords(src.Text()[ps:ns]), "Public Function") {
		return nil
	}
	previous, separator := ne, "("
	for i, param := range proc.Parameters {
		lo, hi := param.Span.Bounds()
		passingStart, afterPassing := param.Passing.Span.Bounds()
		nameStart, nameEnd := param.Name.Span.Bounds()
		typeStart, typeEnd := param.Type.Span.Bounds()
		if param.Kind != syntax.Local || !requiredScalarByVal(param) || param.Span.Source() != src ||
			!reflect.DeepEqual(param, syntax.Item{Kind: syntax.Local, Span: param.Span, Name: param.Name, Type: param.Type, Passing: param.Passing, PassingMode: syntax.ByVal}) ||
			lo < previous || hi > ts || !strings.EqualFold(param.Type.Text, types[i]) ||
			!longLocalToken(src, param.Passing, lo, nameStart) || !longLocalToken(src, param.Name, afterPassing, hi) ||
			!longLocalToken(src, param.Type, nameEnd, hi) ||
			!variantParameterSeparator(src.Text()[previous:lo], separator, mixed) ||
			strings.TrimSpace(src.Text()[lo:afterPassing]) != param.Passing.Text ||
			strings.TrimSpace(src.Text()[afterPassing:nameStart]) != "" ||
			!strings.EqualFold(strings.TrimSpace(src.Text()[nameEnd:typeStart]), "As") ||
			strings.TrimSpace(src.Text()[typeEnd:hi]) != "" {
			return nil
		}
		if mixed && (lo != passingStart || hi != typeEnd ||
			!strings.EqualFold(horizontalWords(src.Text()[nameEnd:typeStart]), "As") ||
			strings.Trim(src.Text()[afterPassing:nameStart], " \t") != "") {
			return nil
		}
		previous, separator = hi, ","
	}
	if mixed {
		gap, after, ok := strings.Cut(src.Text()[previous:ts], ")")
		if !ok || !syntax.ParameterGap(gap) || !strings.EqualFold(horizontalWords(after), "As") {
			return nil
		}
		return proc
	}
	close, ok := strings.CutPrefix(strings.TrimSpace(src.Text()[previous:ts]), ")")
	if !ok || !strings.EqualFold(strings.TrimSpace(close), "As") {
		return nil
	}
	return proc
}

func horizontalWords(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '\t' }), " ")
}

func variantParameterSeparator(text, separator string, continued bool) bool {
	if !continued {
		return strings.TrimSpace(text) == separator
	}
	rest, ok := strings.CutPrefix(strings.TrimLeft(text, " \t"), separator)
	return ok && syntax.ParameterGap(rest)
}

// rawVariantRead proves the only two call-shaped nodes by their own source
// ranges and syntax roles. The inner argument and array index must agree.
func rawVariantRead(proc syntax.Item) (index syntax.Atom, definition intrinsic.Definition, ok bool) {
	if len(proc.Parameters) != 2 || len(proc.Body) != 1 || !uniquePairFormalNames(proc) {
		return
	}
	src := proc.Span.Source()
	stmt := proc.Body[0]
	if stmt.Kind != syntax.ValueAssignment || !directScalarAssignment(stmt) ||
		!strings.EqualFold(stmt.Name.Text, proc.Name.Text) || stmt.Expression == nil {
		return
	}
	outer := stmt.Expression
	stmt.Expression = nil
	if !reflect.DeepEqual(stmt, syntax.Item{Kind: syntax.ValueAssignment, Span: stmt.Span, Name: stmt.Name, Value: stmt.Value, Grammar: stmt.Grammar}) {
		return
	}
	_, header := proc.Type.Span.Bounds()
	_, procEnd := proc.Span.Bounds()
	lo, hi := stmt.Span.Bounds()
	ns, ne := stmt.Name.Span.Bounds()
	vs, ve := stmt.Value.Span.Bounds()
	if stmt.Span.Source() != src || header > lo || hi > procEnd ||
		!longLocalToken(src, stmt.Name, lo, hi) || !longLocalToken(src, stmt.Value, ne, hi) || ve != hi ||
		!variantLineGap(src.Text()[header:lo]) || strings.ContainsAny(stmt.Value.Text, "\r\n") ||
		!strings.EqualFold(strings.TrimSpace(src.Text()[lo:ns]), variantLetPrefix(stmt.Grammar)) ||
		strings.TrimSpace(src.Text()[ne:vs]) != "=" {
		return
	}
	end := src.Text()[hi:procEnd]
	tail := strings.LastIndexByte(end, '\n')
	if tail < 0 || !variantLineGap(end[:tail+1]) ||
		!strings.EqualFold(strings.Join(strings.Fields(end[tail+1:]), " "), "End Function") {
		return
	}
	arg, valid := variantPositionalCall(src, outer, stmt.Value)
	if !valid || arg.Expression == nil {
		return
	}
	definition, valid = intrinsic.Lookup(outer.Name.Text)
	expected, conversion := indexedVariantResult(proc.Type.Text)
	if !valid || definition.ID != expected || definition.Arity != 1 || string(definition.Result) != conversion.from {
		return
	}
	for _, name := range []syntax.Atom{proc.Name, proc.Parameters[0].Name, proc.Parameters[1].Name} {
		if !syntax.IsPlainIdentifier(name.Text) || strings.EqualFold(name.Text, outer.Name.Text) {
			return
		}
	}
	access := *arg.Expression
	if len(access.ArrayIndices) != 1 || access.ArrayIndices[0] == nil || access.Call == nil {
		return
	}
	index = access.ArrayIndices[0].Site
	inner := access.Call
	leaf := syntax.Expression{Kind: syntax.NameExpression, Site: index}
	if !reflect.DeepEqual(*access.ArrayIndices[0], leaf) ||
		!strings.EqualFold(inner.Name.Text, proc.Parameters[0].Name.Text) ||
		!strings.EqualFold(index.Text, proc.Parameters[1].Name.Text) {
		return
	}
	access.Call, access.ArrayIndices = nil, nil
	if access.Site != arg.Value || !reflect.DeepEqual(access, syntax.Expression{Kind: syntax.FunctionCallExpression, Site: arg.Value}) {
		return
	}
	actual, valid := variantPositionalCall(src, inner, arg.Value)
	return index, definition, valid && actual == (syntax.Argument{Value: index})
}

func variantLetPrefix(grammar string) string {
	if grammar == "let_statement" {
		return "Let"
	}
	return ""
}

func variantLineGap(text string) bool {
	return strings.Contains(text, "\n") && variantTrivia(text)
}

func variantTrivia(text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		if !syntax.LineTrivia(line) {
			return false
		}
	}
	return true
}

func variantPositionalCall(src source.Snapshot, call *syntax.Item, whole syntax.Atom) (syntax.Argument, bool) {
	if call == nil || len(call.Arguments) != 1 || !variantPositionalArguments(src, call, whole) {
		return syntax.Argument{}, false
	}
	return call.Arguments[0], true
}

func variantPositionalArguments(src source.Snapshot, call *syntax.Item, whole syntax.Atom) bool {
	if !call.ArgumentsKnown || len(call.Arguments) == 0 {
		return false
	}
	shape := *call
	shape.Arguments = nil
	start, end := whole.Span.Bounds()
	nameStart, nameEnd := call.Name.Span.Bounds()
	if call.Span != whole.Span || !reflect.DeepEqual(shape, syntax.Item{Kind: syntax.SimpleValueCall, Span: whole.Span, Name: call.Name, ArgumentsKnown: true}) ||
		!longLocalToken(src, call.Name, start, end) || nameStart != start {
		return false
	}
	previous, separator := nameEnd, "("
	for _, arg := range call.Arguments {
		lo, hi := arg.Value.Span.Bounds()
		if arg.Label != (syntax.Atom{}) || arg.Omitted != (syntax.Atom{}) || arg.Group != nil ||
			!longLocalToken(src, arg.Value, previous, end) || strings.TrimSpace(src.Text()[previous:lo]) != separator {
			return false
		}
		previous, separator = hi, ","
	}
	return strings.TrimSpace(src.Text()[previous:end]) == ")"
}

func indexedVariantAssignment(proc syntax.Item) (ValueAssignment, bool) {
	index, intrinsicDef, ok := rawVariantRead(proc)
	if !ok {
		return ValueAssignment{}, false
	}
	stmt := proc.Body[0]
	access := stmt.Expression.Arguments[0].Value
	indexRead := &checkedExpression{kind: syntax.NameExpression, site: index, declaration: proc.Parameters[1].Name, typ: "Long"}
	element := &checkedExpression{kind: syntax.FunctionCallExpression, site: access, typ: "Variant",
		array: &checkedArrayElement{declaration: proc.Parameters[0].Name, index: indexRead, span: access.Span, external: true}}
	expression := &checkedExpression{kind: syntax.FunctionCallExpression, site: stmt.Value, typ: string(intrinsicDef.Result),
		intrinsic: intrinsicDef.ID, arguments: []*checkedExpression{element}}
	return ValueAssignment{Span: stmt.Span, Target: stmt.Name, Declaration: proc.Name, TargetType: proc.Type,
		Value: stmt.Value, SourceType: expression.typ, FunctionResult: true, expression: expression}, true
}

func checkVariantArrayBody(r *Result, proc syntax.Item) {
	r.runtimeVariantArrayEntry = true
	if fact, ok := indexedVariantAssignment(proc); ok {
		r.ValueAssignments = append(r.ValueAssignments, fact)
	} else {
		r.gapWithReason(diagnostic.Unsupported, "compile.unsupported", proc.Span, "Expected a direct Long result from VarType or a Double result from CDbl on the indexed Variant formal")
	}
}

func matchesVariantArrayFacts(proc syntax.Item, r *Result) bool {
	want, ok := indexedVariantAssignment(proc)
	if !ok || !r.runtimeVariantSlice || !r.runtimeVariantArrayEntry || len(r.ValueAssignments) != 1 ||
		len(r.Calls)+len(r.Assignments)+len(r.Jumps)+len(r.labels)+len(r.conditions)+len(r.loops)+len(r.dynamicRedims)+len(r.exits) != 0 {
		return false
	}
	return equalVariantAssignment(&r.ValueAssignments[0], &want)
}

// Snapshot handles are identities. Compare their atoms directly before a
// structural comparison could equate separate snapshots with identical text.
func equalVariantAssignment(got, want *ValueAssignment) bool {
	if got == nil || got.expression == nil || len(got.expression.arguments) != 1 {
		return false
	}
	actualRoot, expectedRoot := got.expression, want.expression
	a, e := actualRoot.arguments[0], expectedRoot.arguments[0]
	if a == nil || a.array == nil || a.array.index == nil ||
		actualRoot.site != expectedRoot.site || a.site != e.site || a.array.span != e.array.span ||
		a.array.declaration != e.array.declaration || a.array.index.site != e.array.index.site ||
		a.array.index.declaration != e.array.index.declaration {
		return false
	}
	copy, expected := *got, *want
	copy.expression, expected.expression = nil, nil
	return copy == expected && reflect.DeepEqual(actualRoot, expectedRoot)
}

func (m *boundModule) validateVariantArrayEntry(proc *boundProcedure, isCallee bool) (bool, error) {
	if m.hasVariantSubtotalSource() {
		return m.validateVariantSubtotalEntry(proc, isCallee)
	}
	var raw *syntax.Item
	if m.original != nil {
		raw = variantArrayDeclaration(m.original.module)
	}
	if raw == nil {
		if m.original != nil && m.original.checks.runtimeVariantArrayEntry {
			return false, unsupported("Variant array entry lacks its checked source", proc.span)
		}
		for _, id := range proc.parameters {
			if symbol := m.symbols[id]; symbol.paramArray == (syntax.Atom{}) && strings.EqualFold(symbol.typ.Text, "Variant") {
				return false, unsupported("Variant array entry lacks its checked source", proc.span)
			}
		}
		return false, nil
	}
	reject := unsupported("Variant array entry does not match its checked source", proc.span)
	if isCallee || m.original.module.Source != m.source || len(m.procedures) != 1 ||
		len(proc.parameters) != 2 || len(proc.operations) != 1 || len(m.symbols) != 4 ||
		!matchesVariantArrayFacts(*raw, &m.original.checks) {
		return false, reject
	}
	owner := boundID{raw.Name.Span, boundProcedureRole}
	result := boundID{raw.Name.Span, boundResultRole}
	array := boundID{raw.Parameters[0].Name.Span, boundParameterRole}
	index := boundID{raw.Parameters[1].Name.Span, boundParameterRole}
	if proc.span != raw.Span || proc.id != owner || proc.result != result ||
		proc.parameters[0] != array || proc.parameters[1] != index {
		return false, reject
	}
	symbolsMatch := true
	visitBoundDeclarations(m.original.module, func(expected boundSymbol) {
		got := m.symbols[expected.id]
		symbolsMatch = symbolsMatch && got.id == expected.id && got.owner == expected.owner &&
			got.name == expected.name && got.typ == expected.typ && got.passing == expected.passing &&
			reflect.DeepEqual(got, expected)
	})
	if !symbolsMatch {
		return false, reject
	}
	stmt := raw.Body[0]
	site := stmt.Expression.Arguments[0].Value
	indexSite := stmt.Expression.Arguments[0].Expression.ArrayIndices[0].Site
	op := proc.operations[0]
	if op.assignment == nil || op != (boundOperation{span: stmt.Span, assignment: op.assignment}) {
		return false, reject
	}
	resultIntrinsic, conversion := indexedVariantResult(raw.Type.Text)
	want := boundAssignment{
		target: boundLocation{id: result, site: stmt.Name, typ: conversion.to},
		value: boundValue{site: stmt.Value, typ: conversion.from, intrinsic: resultIntrinsic, arguments: []boundValue{{
			site: site, typ: "Variant", declaration: array,
			array: &boundArrayElement{span: site.Span, external: true, index: boundValue{site: indexSite, typ: "Long", declaration: index}},
		}}},
		association: &m.original.checks.ValueAssignments[0],
		conversion:  conversion,
	}
	got := op.assignment
	checked := want.association
	if !equalVariantAssignment(got.association, checked) || got.target != want.target ||
		got.value.site != stmt.Value || len(got.value.arguments) != 1 {
		return false, reject
	}
	element := got.value.arguments[0]
	if element.site != site || element.declaration != array || element.array == nil ||
		element.array.span != site.Span || element.array.index.site != indexSite || element.array.index.declaration != index {
		return false, reject
	}
	copy := *got
	copy.association, want.association = nil, nil
	if !reflect.DeepEqual(copy, want) {
		return false, reject
	}
	return true, nil
}
