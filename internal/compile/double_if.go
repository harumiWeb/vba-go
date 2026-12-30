package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// doubleIfSource is the complete branch profile. The parser supplies the
// statement and expression boundaries. Checking the gaps also rules out
// tokens (including conditional directives) omitted by normalization.
func doubleIfSource(module syntax.Module, proc *syntax.Item) *syntax.Item {
	if proc == nil || !uniquePairFormalNames(*proc) || len(proc.Body) != 1 {
		return nil
	}
	item := &proc.Body[0]
	c := item.Condition
	if item.Kind != syntax.BlockIf || item.ElseIf || len(item.Body) != 1 || len(item.Alternative) != 1 ||
		c == nil || c.Kind != syntax.ComparisonExpression || c.Operator.Text != ">" ||
		!doubleIfName(c.Left) || !doubleIfName(c.Right) ||
		strings.EqualFold(c.Left.Site.Text, c.Right.Site.Text) {
		return nil
	}
	for _, operand := range []*syntax.Expression{c.Left, c.Right} {
		if _, ok := doubleFormal(*proc, operand.Site); !ok {
			return nil
		}
	}
	for _, stmt := range [2]syntax.Item{item.Body[0], item.Alternative[0]} {
		rhs := doubleResultRHS(*proc, stmt)
		if !doubleIfName(rhs) || rhs.Site != stmt.Value {
			return nil
		}
		if _, ok := doubleFormal(*proc, rhs.Site); !ok {
			return nil
		}
	}

	src := module.Source
	text := src.Text()
	option := module.Items[0].Span
	from, to := option.Bounds()
	start, limit := proc.Span.Bounds()
	_, headerEnd := proc.Type.Span.Bounds()
	lo, hi := item.Span.Bounds()
	if option.Source() != src || item.Span.Source() != src ||
		to > start || headerEnd > lo || lo >= hi || hi > limit ||
		!subtotalWords(text[from:to], "Option Explicit") ||
		!variantTrivia(text[:from]) || !variantLineGap(text[to:start]) || !variantTrivia(text[limit:]) ||
		!variantLineGap(text[headerEnd:lo]) {
		return nil
	}
	tail := strings.LastIndexByte(text[:limit], '\n') + 1
	if hi > tail || !variantLineGap(text[hi:tail]) || !subtotalWords(text[tail:limit], "End Function") {
		return nil
	}

	left, right := c.Left.Site, c.Right.Site
	cs, ce := c.Site.Span.Bounds()
	ls, le := left.Span.Bounds()
	rs, re := right.Span.Bounds()
	os, oe := c.Operator.Span.Bounds()
	es, ee := item.Else.Span.Bounds()
	ns, ne := item.End.Span.Bounds()
	if !longLocalToken(src, c.Site, lo, hi) || ls != cs || re != ce ||
		!longLocalToken(src, left, cs, ce) || !longLocalToken(src, c.Operator, le, rs) ||
		!longLocalToken(src, right, oe, ce) || !subtotalWords(text[lo:cs], "If") ||
		strings.TrimSpace(text[le:os]) != "" || strings.TrimSpace(text[oe:rs]) != "" ||
		!longLocalToken(src, item.Else, ce, hi) || !longLocalToken(src, item.End, ee, hi) || ne != hi ||
		!strings.EqualFold(item.Else.Text, "Else") || !subtotalWords(item.End.Text, "End If") {
		return nil
	}
	ts, te := item.Body[0].Span.Bounds()
	fs, fe := item.Alternative[0].Span.Bounds()
	if item.Body[0].Span.Source() != src || item.Alternative[0].Span.Source() != src ||
		ts <= ce || te <= ts || es <= te || fs <= ee || fe <= fs || ns <= fe {
		return nil
	}
	header, rest, multiline := strings.Cut(text[ce:ts], "\n")
	if !multiline || !syntax.KeywordLineTail(header, "Then") || !variantTrivia(rest) ||
		!variantLineGap(text[te:es]) || !variantLineGap(text[ee:fs]) || !variantLineGap(text[fe:ns]) {
		return nil
	}
	return item
}

func doubleIfName(expr *syntax.Expression) bool {
	return expr != nil && syntax.IsPlainIdentifier(expr.Site.Text) &&
		reflect.DeepEqual(*expr, syntax.Expression{Kind: syntax.NameExpression, Site: expr.Site})
}

func checkDoubleIf(r *Result, proc syntax.Item, item *syntax.Item) {
	c := item.Condition
	left := checkArithmeticIn(r, proc, *item, c.Left, doubleEntryOperand)
	right := checkArithmeticIn(r, proc, *item, c.Right, doubleEntryOperand)
	if left == nil || right == nil {
		return
	}
	r.doubleIfSite = item.Span
	r.conditions = append(r.conditions, checkedCondition{
		span: item.Span, conversion: &letConversion{"Boolean", "Boolean"},
		value: checkedExpression{kind: c.Kind, site: c.Site, operator: c.Operator,
			left: left, right: right, operandType: "Double", typ: "Boolean"},
	})
	for _, stmt := range [2]syntax.Item{item.Body[0], item.Alternative[0]} {
		stmt.Arithmetic = doubleResultRHS(proc, stmt)
		checkArithmeticAssignment(r, proc, stmt, directStatementPosition{}, nil, true)
	}
}

// Reparse the pinned snapshot before traversing any mutable checked or Bound
// tree. The fresh projection is finite and shares no syntax children with the
// incoming module. All source tokens and occurrences retain snapshot identity.
func originalDoubleIf(src source.Snapshot) (syntax.Module, *syntax.Item, *syntax.Item) {
	if !src.IsValid() {
		return syntax.Module{}, nil, nil
	}
	module, err := parseSourceInContext(src, nil, true)
	if err != nil {
		return syntax.Module{}, nil, nil
	}
	proc := doubleEntrySource(module)
	return module, proc, doubleIfSource(module, proc)
}

func doubleIfScope(proc *syntax.Item) doubleBody {
	body := doubleBody{
		owner: boundID{proc.Name.Span, boundProcedureRole},
		scope: doubleSourceScope{procedure: *proc, names: make(map[string]longLocalDeclaration, 3)},
	}
	for _, p := range proc.Parameters {
		body.scope.names[strings.ToLower(p.Name.Text)] = subtotalDeclaration(p, boundParameterRole)
	}
	body.scope.names[strings.ToLower(proc.Name.Text)] = subtotalDeclaration(*proc, boundResultRole)
	return body
}

// Checked trees are compared to a bounded shape with fresh, childless leaves.
// This rejects a cyclic or surplus child without traversing it.
func (b doubleBody) matchesDoubleIfChecks(m *boundModule, item *syntax.Item, r *Result) bool {
	if !r.runtimeVariantSlice || r.doubleIfSite != item.Span || !m.coverage.complete() ||
		len(r.conditions) != 1 || len(r.ValueAssignments) != 2 || len(r.Assignments) != 0 ||
		len(r.Calls) != 0 || len(r.Jumps) != 0 || len(r.labels) != 0 || len(r.exits) != 0 ||
		len(r.loops) != 0 || len(r.dynamicRedims) != 0 || len(r.Gaps) != 0 || len(r.Violations) != 0 ||
		len(r.selectorOrigins) != 0 || len(r.uncheckedCaseBodies) != 0 || len(r.mixedNamed) != 0 ||
		r.runtimeVariantSubtotal || r.runtimeVariantArrayEntry {
		return false
	}
	c := item.Condition
	leaf := func(use syntax.Atom) *checkedExpression {
		return &checkedExpression{kind: syntax.NameExpression, site: use,
			declaration: b.scope.declaration(use).name, typ: "Double"}
	}
	want := checkedCondition{span: item.Span, conversion: &letConversion{"Boolean", "Boolean"},
		value: checkedExpression{kind: c.Kind, site: c.Site, operator: c.Operator,
			typ: "Boolean", operandType: "Double", left: leaf(c.Left.Site), right: leaf(c.Right.Site)}}
	if !reflect.DeepEqual(r.conditions[0], want) {
		return false
	}
	for i, stmt := range [2]syntax.Item{item.Body[0], item.Alternative[0]} {
		fact := &r.ValueAssignments[i]
		dst := b.destination(stmt.Name)
		if !dst.matchesLet(m, fact, "Double") || !b.scope.matchesAssignment(stmt, dst, fact, nil) {
			return false
		}
	}
	return true
}

func assembleDoubleIf(module syntax.Module, r *Result, symbols map[boundID]boundSymbol) *boundModule {
	original, proc, item := originalDoubleIf(module.Source)
	reject := incompleteBoundAt(module.Source, r, r.doubleIfSite)
	if item == nil || !reflect.DeepEqual(module, original) || !reflect.DeepEqual(r.sourceModule, original) {
		return reject
	}
	b := doubleIfScope(proc)
	m := &boundModule{source: module.Source, symbols: symbols, doubleIfSite: item.Span,
		execution: boundExecutionSupport{state: boundExecutionNotImplemented}}
	if !b.matchesSymbols(original, symbols) || !b.matchesDoubleIfChecks(m, item, r) {
		return reject
	}

	c := r.conditions[0]
	value, ok := makeBoundOperand(&c.value, symbols, resultContext{doubleEntry: &b})
	if !ok {
		return reject
	}
	branch := &boundIf{condition: value, contextType: "Boolean", conversion: new(*c.conversion), elseSite: item.Else, endSite: item.End}
	facts := make([]ValueAssignment, 2)
	for i, stmt := range [2]syntax.Item{item.Body[0], item.Alternative[0]} {
		fact := &r.ValueAssignments[i]
		value, ok := makeBoundOperand(fact.expression, symbols, resultContext{doubleEntry: &b})
		if !ok {
			return reject
		}
		assignment := b.destination(stmt.Name).bindLet(m, fact, value)
		if assignment == nil {
			return reject
		}
		facts[i] = *fact
		facts[i].expression = new(*fact.expression)
		op := boundOperation{span: stmt.Span, assignment: assignment}
		if i == 0 {
			branch.then = []boundOperation{op}
		} else {
			branch.otherwise = []boundOperation{op}
		}
	}
	c.conversion = new(*c.conversion)
	c.value.left, c.value.right = new(*c.value.left), new(*c.value.right)
	m.original = retainBoundSourceEvidence(original, r)
	m.original.checks.doubleIfSite = item.Span
	m.original.checks.conditions = []checkedCondition{c}
	m.original.checks.ValueAssignments = facts
	m.procedures = []boundProcedure{{
		id: b.owner, span: proc.Span, result: b.destination(proc.Name).declaration.id,
		execution:  boundExecutionSupport{state: boundExecutionNotImplemented, span: proc.Span},
		parameters: []boundID{{proc.Parameters[0].Name.Span, boundParameterRole}, {proc.Parameters[1].Name.Span, boundParameterRole}},
		operations: []boundOperation{{span: item.Span, branch: branch}},
	}}
	return m
}

func (m *boundModule) validateDoubleIf(owner *boundProcedure, isCallee bool) (bool, error) {
	reject := unsupported("Double If does not match its checked source", m.doubleIfSite)
	if isCallee || m.original == nil || len(m.procedures) != 1 || owner != &m.procedures[0] ||
		m.doubleIfSite.Source() != m.source || len(m.byrefArguments) != 0 {
		return false, reject
	}
	original, proc, item := originalDoubleIf(m.source)
	if item == nil || item.Span != m.doubleIfSite || !reflect.DeepEqual(m.original.module, original) ||
		!reflect.DeepEqual(m.original.checks.sourceModule, original) {
		return false, reject
	}
	b := doubleIfScope(proc)
	r := &m.original.checks
	if !b.matchesSymbols(original, m.symbols) || !b.matchesDoubleIfChecks(m, item, r) {
		return false, reject
	}
	expected := boundProcedure{
		id: b.owner, span: proc.Span, result: b.destination(proc.Name).declaration.id,
		execution:  boundExecutionSupport{state: boundExecutionNotImplemented, span: proc.Span},
		parameters: []boundID{{proc.Parameters[0].Name.Span, boundParameterRole}, {proc.Parameters[1].Name.Span, boundParameterRole}},
		operations: owner.operations,
	}
	if !reflect.DeepEqual(*owner, expected) || len(owner.operations) != 1 {
		return false, reject
	}
	op := owner.operations[0]
	branch := op.branch
	if branch == nil || op != (boundOperation{span: item.Span, branch: branch}) ||
		len(branch.then) != 1 || len(branch.otherwise) != 1 {
		return false, reject
	}

	leaf := func(use syntax.Atom) boundValue {
		return boundValue{site: use, typ: "Double", declaration: b.scope.declaration(use).id}
	}
	c := item.Condition
	comparison := boundValue{site: c.Site, typ: "Boolean", binary: &boundBinary{
		operator: c.Operator, left: leaf(c.Left.Site), right: leaf(c.Right.Site),
		leftConversion: letConversion{"Double", "Double"}, rightConversion: letConversion{"Double", "Double"},
	}}
	want := boundIf{condition: comparison, contextType: "Boolean", conversion: &letConversion{"Boolean", "Boolean"},
		elseSite: item.Else, endSite: item.End, then: branch.then, otherwise: branch.otherwise}
	if !reflect.DeepEqual(*branch, want) {
		return false, reject
	}
	for i, stmt := range [2]syntax.Item{item.Body[0], item.Alternative[0]} {
		actual := [2]boundOperation{branch.then[0], branch.otherwise[0]}[i]
		expected := boundOperation{span: stmt.Span,
			assignment: b.destination(stmt.Name).bindLet(m, &r.ValueAssignments[i], leaf(stmt.Value))}
		if !reflect.DeepEqual(actual, expected) {
			return false, reject
		}
	}
	return true, nil
}
