package compile

import (
	"reflect"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// doubleIfSource is the complete branch profile. The parser supplies the
// statement and expression boundaries. Checking the gaps also rules out
// tokens (including conditional directives) omitted by normalization.
func doubleIfSource(module syntax.Module, proc *syntax.Item) *syntax.Item {
	if proc == nil || !uniquePairFormalNames(*proc) || (len(proc.Body) != 1 && len(proc.Body) != 3) {
		return nil
	}
	item := &proc.Body[len(proc.Body)-1]
	c := item.Condition
	if item.Kind != syntax.BlockIf || item.ElseIf || len(item.Body) != 1 || len(item.Alternative) != 1 ||
		c == nil || c.Kind != syntax.ComparisonExpression || c.Operator.Text != ">" ||
		!doubleIfName(c.Left) || !doubleIfName(c.Right) ||
		strings.EqualFold(c.Left.Site.Text, c.Right.Site.Text) {
		return nil
	}
	left, right := c.Left.Site, c.Right.Site
	_, leftFormal := doubleFormal(*proc, left)
	_, rightFormal := doubleFormal(*proc, right)
	if len(proc.Body) == 1 {
		thenKind := doubleIfArmKind(*proc, item.Body[0])
		if !leftFormal || !rightFormal || thenKind == 0 || thenKind != doubleIfArmKind(*proc, item.Alternative[0]) {
			return nil
		}
	} else {
		local := proc.Body[0].Name.Text
		if leftFormal == rightFormal ||
			!strings.EqualFold(local, left.Text) && !strings.EqualFold(local, right.Text) ||
			!doubleIfLocalArms(*proc, item, left, right) {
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
		!variantTrivia(text[:from]) || !variantLineGap(text[to:start]) || !variantTrivia(text[limit:]) {
		return nil
	}
	if len(proc.Body) == 1 {
		if !variantLineGap(text[headerEnd:lo]) {
			return nil
		}
	} else if !doubleIfLocalPrefix(*proc, headerEnd, lo) {
		return nil
	}
	tail := strings.LastIndexByte(text[:limit], '\n') + 1
	if hi > tail || !variantLineGap(text[hi:tail]) || !subtotalWords(text[tail:limit], "End Function") {
		return nil
	}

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

func doubleIfLocalPrefix(proc syntax.Item, headerEnd, branchStart int) bool {
	local, store := proc.Body[0], proc.Body[1]
	src := proc.Span.Source()
	text := src.Text()
	ds, de := local.Span.Bounds()
	ss, se := store.Span.Bounds()
	if local.Span.Source() != src || store.Span.Source() != src ||
		ds < headerEnd || de <= ds || ss < de || se <= ss || branchStart < se ||
		!variantLineGap(text[headerEnd:ds]) || !variantLineGap(text[de:ss]) || !variantLineGap(text[se:branchStart]) {
		return false
	}
	b := newDoubleBody(proc)
	if !b.addLocal(local) || !strings.EqualFold(store.Name.Text, local.Name.Text) {
		return false
	}
	rhs := doubleAssignmentRHS(store)
	if rhs == nil || rhs.Site != store.Value || rhs.Kind != syntax.BinaryExpression ||
		doubleEntryPrecedence(rhs.Operator.Text) == 0 ||
		!doubleIfName(rhs.Left) || !doubleIfName(rhs.Right) || !validDoubleRawOperand(rhs) {
		return false
	}
	_, left := doubleFormal(proc, rhs.Left.Site)
	_, right := doubleFormal(proc, rhs.Right.Site)
	return left && right
}

func doubleIfName(expr *syntax.Expression) bool {
	return expr != nil && syntax.IsPlainIdentifier(expr.Site.Text) &&
		reflect.DeepEqual(*expr, syntax.Expression{Kind: syntax.NameExpression, Site: expr.Site})
}

// Classify each arm independently. The two arms must use the same form.
func doubleIfArmKind(proc syntax.Item, stmt syntax.Item) syntax.ExpressionKind {
	rhs := doubleResultRHS(proc, stmt)
	if rhs == nil || rhs.Site != stmt.Value {
		return 0
	}
	if doubleIfName(rhs) {
		if _, ok := doubleFormal(proc, rhs.Site); ok {
			return syntax.NameExpression
		}
		return 0
	}
	start, end := proc.Span.Bounds()
	if rhs.Kind != syntax.BinaryExpression || rhs.Operator.Text != "-" ||
		!doubleIfName(rhs.Left) || !doubleIfName(rhs.Right) ||
		!longLocalToken(proc.Span.Source(), rhs.Site, start, end) ||
		!validDoubleRawOperand(rhs) {
		return 0
	}
	left, leftOK := doubleFormal(proc, rhs.Left.Site)
	right, rightOK := doubleFormal(proc, rhs.Right.Site)
	if !leftOK || !rightOK || left.Name == right.Name {
		return 0
	}
	return syntax.BinaryExpression
}

// Local If arms choose different compared names or each subtract the compared
// pair. Each subtraction retains its own operand order.
func doubleIfLocalArms(proc syntax.Item, item *syntax.Item, left, right syntax.Atom) bool {
	whenTrue := doubleResultRHS(proc, item.Body[0])
	whenFalse := doubleResultRHS(proc, item.Alternative[0])
	thenKind := doubleIfLocalArmKind(proc.Span, whenTrue, item.Body[0].Value, left, right)
	elseKind := doubleIfLocalArmKind(proc.Span, whenFalse, item.Alternative[0].Value, left, right)
	return thenKind != 0 && thenKind == elseKind &&
		(thenKind != syntax.NameExpression || !strings.EqualFold(whenTrue.Site.Text, whenFalse.Site.Text))
}

// Each arm is classified against the already identified comparison operands.
// Subtractions keep their written order, independently of each other.
func doubleIfLocalArmKind(proc source.Span, rhs *syntax.Expression, value, left, right syntax.Atom) syntax.ExpressionKind {
	start, end := proc.Bounds()
	if rhs == nil || rhs.Site != value || !longLocalToken(proc.Source(), rhs.Site, start, end) {
		return 0
	}
	if doubleIfName(rhs) {
		if strings.EqualFold(rhs.Site.Text, left.Text) || strings.EqualFold(rhs.Site.Text, right.Text) {
			return syntax.NameExpression
		}
		return 0
	}
	if rhs.Kind != syntax.BinaryExpression || rhs.Operator.Text != "-" ||
		!doubleIfName(rhs.Left) || !doubleIfName(rhs.Right) ||
		!validDoubleRawOperand(rhs) {
		return 0
	}
	a, b := rhs.Left.Site.Text, rhs.Right.Site.Text
	if strings.EqualFold(a, left.Text) && strings.EqualFold(b, right.Text) ||
		strings.EqualFold(a, right.Text) && strings.EqualFold(b, left.Text) {
		return syntax.BinaryExpression
	}
	return 0
}

func checkDoubleIf(r *Result, proc syntax.Item, item *syntax.Item) {
	if len(proc.Body) == 3 {
		store := proc.Body[1]
		store.Arithmetic = doubleAssignmentRHS(store)
		before := len(r.ValueAssignments)
		checkArithmeticAssignment(r, proc, store, directStatementPosition{1, 0}, nil, doubleEntryOperand, false)
		if len(r.ValueAssignments) != before+1 ||
			!doubleIfScope(&proc).assignment(proc.Body[1], &r.ValueAssignments[before], nil) {
			return
		}
	}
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
		checkArithmeticAssignment(r, proc, stmt, directStatementPosition{}, nil, doubleEntryOperand, false)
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
	body := newDoubleBody(*proc)
	if len(proc.Body) == 3 {
		// The independent source projection has already checked this declaration.
		body.addLocal(proc.Body[0])
	}
	return body
}

// Deep equality verifies the complete finite syntax shape against a fresh
// projection. The coordinate checks then compare handles by Go value equality.
func sameDoubleIfModule(actual, original syntax.Module) bool {
	if actual.Source != original.Source ||
		!slices.Equal(actual.StringDateTokens, original.StringDateTokens) ||
		!slices.Equal(actual.MissingLetExpressions, original.MissingLetExpressions) ||
		!slices.Equal(actual.NamedStringCandidates, original.NamedStringCandidates) ||
		!reflect.DeepEqual(actual, original) {
		return false
	}
	p, want := &actual.Items[1], &original.Items[1]
	last := len(want.Body) - 1
	branch, wantBranch := &p.Body[last], &want.Body[last]
	if !sameDoubleIfItemSites(actual.Items[0], original.Items[0]) ||
		!sameDoubleIfItemSites(*p, *want) || !sameDoubleIfItemSites(*branch, *wantBranch) ||
		!sameDoubleIfExpressionSites(branch.Condition, wantBranch.Condition) {
		return false
	}
	for i, formal := range want.Parameters {
		if !sameDoubleIfItemSites(p.Parameters[i], formal) {
			return false
		}
	}
	for i := range last {
		stmt, expected := p.Body[i], want.Body[i]
		if !sameDoubleIfItemSites(stmt, expected) || !sameDoubleIfExpressionSites(stmt.Arithmetic, expected.Arithmetic) {
			return false
		}
	}
	for i, stmt := range [2]syntax.Item{branch.Body[0], branch.Alternative[0]} {
		expected := [2]syntax.Item{wantBranch.Body[0], wantBranch.Alternative[0]}[i]
		if !sameDoubleIfItemSites(stmt, expected) || !sameDoubleIfExpressionSites(stmt.Arithmetic, expected.Arithmetic) {
			return false
		}
	}
	return true
}

func sameDoubleIfItemSites(a, b syntax.Item) bool {
	return a.Span == b.Span && a.Name == b.Name && a.Type == b.Type && a.Value == b.Value &&
		a.Qualifier == b.Qualifier && a.Member == b.Member && a.Passing == b.Passing &&
		a.Optional == b.Optional && a.ParamArray == b.ParamArray && a.ArrayBounds == b.ArrayBounds &&
		a.Else == b.Else && a.End == b.End && a.ArrayAccessSpan == b.ArrayAccessSpan
}

// Follow the independently projected tree, whose children are limited to
// the two bare names of a comparison or a subtraction.
func sameDoubleIfExpressionSites(a, b *syntax.Expression) bool {
	if b == nil {
		return a == nil
	}
	return a != nil && a.Kind == b.Kind && a.Site == b.Site && a.Operator == b.Operator &&
		a.Qualifier == b.Qualifier && a.Member == b.Member &&
		sameDoubleIfExpressionSites(a.Left, b.Left) && sameDoubleIfExpressionSites(a.Right, b.Right)
}

func (b doubleBody) doubleIfRead(use syntax.Atom) declaredRead {
	return declaredRead{use: use, declaration: b.scope.declaration(use), typ: "Double"}
}

// Checked trees are compared to a bounded shape with fresh, childless leaves.
// This rejects a cyclic or surplus child without traversing it.
func (b doubleBody) matchesDoubleIfChecks(m *boundModule, original syntax.Module, item *syntax.Item, r *Result) bool {
	if !r.runtimeVariantSlice || r.doubleEntrySnapshot != m.source || r.doubleIfSite != item.Span || !m.coverage.complete() ||
		len(r.conditions) != 1 || len(r.ValueAssignments) != b.locals+2 || len(r.Assignments) != 0 ||
		len(r.Calls) != 0 || len(r.Jumps) != 0 || len(r.labels) != 0 || len(r.exits) != 0 ||
		len(r.loops) != 0 || len(r.dynamicRedims) != 0 || len(r.Gaps) != 0 || len(r.Violations) != 0 ||
		len(r.selectorOrigins) != 0 || len(r.uncheckedCaseBodies) != 0 || len(r.mixedNamed) != 0 ||
		r.runtimeVariantSubtotal || r.runtimeVariantArrayEntry {
		return false
	}
	names := r.moduleNames
	proc := original.Items[1]
	entries := names.procedures[strings.ToLower(proc.Name.Text)]
	if !names.complete || !names.explicit || len(names.procedures) != 1 ||
		len(entries) != 1 || len(names.variables) != 0 ||
		!slices.Equal(names.literalCandidates, original.NamedStringCandidates) ||
		!slices.Equal(names.stringTokens, original.StringDateTokens) {
		return false
	}
	catalog := original
	catalog.Items = []syntax.Item{original.Items[0], entries[0]}
	if !sameDoubleIfModule(catalog, original) {
		return false
	}
	if b.locals == 1 {
		stmt, fact := proc.Body[1], &r.ValueAssignments[0]
		if !b.destination(stmt.Name).matchesLet(m, fact, "Double") || !b.assignment(stmt, fact, nil) {
			return false
		}
	}
	if !b.matchesDoubleIfCondition(item, r.conditions[0]) {
		return false
	}
	for i, stmt := range [2]syntax.Item{item.Body[0], item.Alternative[0]} {
		fact := &r.ValueAssignments[b.locals+i]
		dst := b.destination(stmt.Name)
		if !dst.matchesLet(m, fact, "Double") || !b.assignmentScope().matchesAssignment(stmt, dst, fact, nil) {
			return false
		}
	}
	return true
}

func (b doubleBody) matchesDoubleIfCondition(item *syntax.Item, condition checkedCondition) bool {
	c := item.Condition
	value := condition.value
	if condition.span != item.Span || condition.singleCase != nil || condition.conversion == nil ||
		*condition.conversion != (letConversion{"Boolean", "Boolean"}) ||
		value.site != c.Site || value.operator != c.Operator ||
		!b.doubleIfRead(c.Left.Site).matchesCheckedName(value.left, boundID{}) ||
		!b.doubleIfRead(c.Right.Site).matchesCheckedName(value.right, boundID{}) {
		return false
	}
	value.left, value.right = nil, nil
	want := checkedExpression{kind: c.Kind, site: c.Site, operator: c.Operator, typ: "Boolean", operandType: "Double"}
	return reflect.DeepEqual(value, want)
}

type doubleIfObligation uint8

const (
	doubleIfUndetermined doubleIfObligation = iota
	doubleIfNotRequired
	doubleIfRequired
)

type doubleIfSourceBasis uint8

const (
	doubleIfSourceMissing doubleIfSourceBasis = iota
	doubleIfSourceExcluded
	doubleIfProjectionFailed
	doubleIfSourceProjected
)

type doubleIfSourceCheck struct {
	snapshot   source.Snapshot
	basis      doubleIfSourceBasis
	obligation doubleIfObligation
	projection syntax.Module
	procedure  *syntax.Item
	branch     *syntax.Item
}

// Only immutable source participates in this decision. Absence of a Double
// type token rules out the profile without running the runtime projection.
func inspectDoubleIfSource(src source.Snapshot) doubleIfSourceCheck {
	if !src.IsValid() {
		return doubleIfSourceCheck{}
	}
	if !strings.Contains(strings.ToLower(src.Text()), "double") {
		return doubleIfSourceCheck{snapshot: src, basis: doubleIfSourceExcluded, obligation: doubleIfNotRequired}
	}
	module, proc, item := originalDoubleIf(src)
	return inspectDoubleIfProjection(src, module, proc, item)
}

func inspectDoubleIfProjection(src source.Snapshot, module syntax.Module, proc, item *syntax.Item) doubleIfSourceCheck {
	if !src.IsValid() {
		return doubleIfSourceCheck{}
	}
	if module.Source != src {
		return doubleIfSourceCheck{snapshot: src, basis: doubleIfProjectionFailed}
	}
	check := doubleIfSourceCheck{snapshot: src, basis: doubleIfSourceProjected, obligation: doubleIfNotRequired,
		projection: module, procedure: proc, branch: item}
	if item != nil {
		check.obligation = doubleIfRequired
	}
	return check
}

type doubleIfSourcePair struct {
	module, checked doubleIfSourceCheck
}

func inspectDoubleIfSources(module, checked source.Snapshot) doubleIfSourcePair {
	live := inspectDoubleIfSource(module)
	if module == checked {
		return doubleIfSourcePair{live, live}
	}
	return doubleIfSourcePair{live, inspectDoubleIfSource(checked)}
}

func (p doubleIfSourcePair) obligation() doubleIfObligation {
	if !p.module.snapshot.IsValid() || p.module.snapshot != p.checked.snapshot ||
		p.module.obligation != p.checked.obligation {
		return doubleIfUndetermined
	}
	return p.module.obligation
}

type doubleIfAssemblyRoute uint8

const (
	doubleIfRejectSource doubleIfAssemblyRoute = iota
	doubleIfRejectPin
	doubleIfRejectAdmission
	doubleIfAssemble
	doubleIfRejectConflict
	doubleIfDelegate
)

func (p doubleIfSourcePair) route(runtime bool, pin source.Snapshot, site source.Span) doubleIfAssemblyRoute {
	obligation := p.obligation()
	if obligation != doubleIfRequired && obligation != doubleIfNotRequired {
		return doubleIfRejectSource
	}
	pinned := pin.IsValid()
	if pinned && pin != p.module.snapshot {
		return doubleIfRejectPin
	}
	if obligation == doubleIfRequired {
		if !runtime || !pinned || site != p.module.branch.Span {
			return doubleIfRejectAdmission
		}
		return doubleIfAssemble
	}
	if site.HasLocation() || pinned && (!runtime || p.module.procedure == nil) {
		return doubleIfRejectConflict
	}
	return doubleIfDelegate
}

type doubleIfAssemblyDecision struct {
	sources doubleIfSourcePair
	pinOnly doubleIfSourceCheck
	route   doubleIfAssemblyRoute
}

func decideDoubleIfAssembly(module, checked source.Snapshot, runtime bool, pin source.Snapshot, site source.Span) doubleIfAssemblyDecision {
	pair := inspectDoubleIfSources(module, checked)
	decision := doubleIfAssemblyDecision{sources: pair, route: pair.route(runtime, pin, site)}
	if !module.IsValid() && !checked.IsValid() && pin.IsValid() {
		// The pin's text can be inspected, but it cannot restore either input.
		decision.pinOnly = inspectDoubleIfSource(pin)
	}
	return decision
}

func (p doubleIfSourcePair) rejectionSpan(site source.Span) source.Span {
	live := p.module
	if live.branch != nil && live.branch.Span.Source() == live.snapshot {
		return live.branch.Span
	}
	items := live.projection.Items
	if live.snapshot != p.checked.snapshot && len(items) == 2 &&
		items[0].Kind == syntax.Explicit && items[1].Kind == syntax.Function && items[1].Span.Source() == live.snapshot {
		return items[1].Span
	}
	if site.Source() == live.snapshot {
		return site
	}
	return source.Span{}
}

// Only proven absence of the source obligation permits general assembly.
func guardDoubleIfAssembly(module syntax.Module, r *Result, symbols map[boundID]boundSymbol) *boundModule {
	decision := decideDoubleIfAssembly(module.Source, r.sourceModule.Source, r.runtimeVariantSlice, r.doubleEntrySnapshot, r.doubleIfSite)
	switch decision.route {
	case doubleIfDelegate:
		live := decision.sources.module
		return assembleDoubleResultReads(module, r, symbols, live.projection, live.procedure)
	case doubleIfAssemble:
		live := decision.sources.module
		return assembleDoubleIf(module, r, symbols, live.projection, live.procedure, live.branch)
	default:
		return incompleteBoundAt(module.Source, r, decision.sources.rejectionSpan(r.doubleIfSite))
	}
}

func assembleDoubleIf(module syntax.Module, r *Result, symbols map[boundID]boundSymbol, original syntax.Module, proc, item *syntax.Item) *boundModule {
	reject := incompleteBoundAt(module.Source, r, item.Span)
	if !sameDoubleIfModule(module, original) || !sameDoubleIfModule(r.sourceModule, original) {
		return reject
	}
	b := doubleIfScope(proc)
	m := &boundModule{source: module.Source, symbols: symbols, doubleIfSnapshot: original.Source, doubleIfSite: item.Span,
		execution: boundExecutionSupport{state: boundExecutionNotImplemented}}
	if !b.matchesSymbols(original, symbols) || !b.matchesDoubleIfChecks(m, original, item, r) {
		return reject
	}

	facts := make([]ValueAssignment, b.locals+2)
	bind := func(stmt syntax.Item, index int) *boundAssignment {
		fact := &r.ValueAssignments[index]
		value, ok := makeBoundOperand(fact.expression, symbols, resultContext{doubleEntry: &b})
		if !ok {
			return nil
		}
		facts[index] = *fact
		facts[index].expression = freezeResultArithmeticExpression(fact.expression)
		return b.destination(stmt.Name).bindLet(m, fact, value)
	}
	operations := make([]boundOperation, 0, b.locals+1)
	if b.locals == 1 {
		stmt := proc.Body[1]
		assignment := bind(stmt, 0)
		if assignment == nil {
			return reject
		}
		operations = append(operations, boundOperation{span: stmt.Span, assignment: assignment})
	}

	c := r.conditions[0]
	value, ok := makeBoundOperand(&c.value, symbols, resultContext{doubleEntry: &b})
	if !ok {
		return reject
	}
	branch := &boundIf{condition: value, contextType: "Boolean", conversion: new(*c.conversion), elseSite: item.Else, endSite: item.End}
	for i, stmt := range [2]syntax.Item{item.Body[0], item.Alternative[0]} {
		assignment := bind(stmt, b.locals+i)
		if assignment == nil {
			return reject
		}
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
	m.original.checks.sourceModule = r.sourceModule
	m.original.checks.doubleIfSite = item.Span
	m.original.checks.doubleEntrySnapshot = original.Source
	m.original.checks.moduleNames = collectDeclarations(projectModule{attributesKnownEmpty: true}, original)
	m.original.checks.conditions = []checkedCondition{c}
	m.original.checks.ValueAssignments = facts
	m.original.doubleIfAssignments = r.ValueAssignments
	m.original.doubleIfCondition = &r.conditions[0]
	m.procedures = []boundProcedure{{
		id: b.owner, span: proc.Span, result: b.destination(proc.Name).declaration.id,
		execution:  boundExecutionSupport{state: boundExecutionNotImplemented, span: proc.Span},
		parameters: []boundID{{proc.Parameters[0].Name.Span, boundParameterRole}, {proc.Parameters[1].Name.Span, boundParameterRole}},
		operations: append(operations, boundOperation{span: item.Span, branch: branch}),
	}}
	return m
}

// Standalone location collection has no earlier preparation proof. Determine
// the obligation from the source even when its admission markers are missing.
func (m *boundModule) validateDoubleIfLocationSource(owner *boundProcedure) error {
	switch inspectDoubleIfSource(m.source).obligation {
	case doubleIfRequired:
		valid, err := m.validateDoubleIf(owner, false)
		if valid || err != nil {
			return err
		}
	case doubleIfNotRequired:
		original := m.original
		hasRetainedIf := original != nil && (original.checks.doubleEntrySnapshot.IsValid() ||
			original.checks.doubleIfSite.HasLocation() || original.doubleIfAssignments != nil ||
			original.doubleIfCondition != nil)
		if !m.doubleIfSnapshot.IsValid() && !m.doubleIfSite.HasLocation() && !hasRetainedIf {
			return nil
		}
	}
	return unsupported("Double If locations require matching original source evidence", owner.span)
}

func (m *boundModule) validateDoubleIf(owner *boundProcedure, isCallee bool) (bool, error) {
	reject := unsupported("Double If does not match its checked source", m.doubleIfSite)
	if isCallee || m.original == nil || len(m.procedures) != 1 || owner != &m.procedures[0] ||
		m.doubleIfSnapshot != m.source || m.doubleIfSite.Source() != m.source || len(m.byrefArguments) != 0 {
		return false, reject
	}
	original, proc, item := originalDoubleIf(m.source)
	if item == nil || item.Span != m.doubleIfSite || !sameDoubleIfModule(m.original.module, original) ||
		!sameDoubleIfModule(m.original.checks.sourceModule, original) {
		return false, reject
	}
	b := doubleIfScope(proc)
	r := &m.original.checks
	if len(m.original.doubleIfAssignments) != b.locals+2 || m.original.doubleIfCondition == nil ||
		!b.matchesSymbols(original, m.symbols) || !doubleIfScope(proc).matchesDoubleIfChecks(m, original, item, r) {
		return false, reject
	}
	expected := boundProcedure{
		id: b.owner, span: proc.Span, result: b.destination(proc.Name).declaration.id,
		execution:  boundExecutionSupport{state: boundExecutionNotImplemented, span: proc.Span},
		parameters: []boundID{{proc.Parameters[0].Name.Span, boundParameterRole}, {proc.Parameters[1].Name.Span, boundParameterRole}},
		operations: owner.operations,
	}
	if owner.id != expected.id || owner.span != expected.span || owner.result != expected.result ||
		owner.execution.span != expected.execution.span || !slices.Equal(owner.parameters, expected.parameters) ||
		!reflect.DeepEqual(*owner, expected) || len(owner.operations) != b.locals+1 {
		return false, reject
	}
	match := func(stmt syntax.Item, op boundOperation, index int) bool {
		assignment := op.assignment
		live := &m.original.doubleIfAssignments[index]
		return assignment != nil && op == (boundOperation{span: stmt.Span, assignment: assignment}) &&
			assignment.association == live && b.destination(stmt.Name).matchesLet(m, live, "Double")
	}
	if b.locals == 1 {
		stmt, store := proc.Body[1], owner.operations[0]
		if !match(stmt, store, 0) || !b.assignment(stmt, store.assignment.association, store.assignment) {
			return false, reject
		}
	}
	if !b.matchesDoubleIfCondition(item, *m.original.doubleIfCondition) {
		return false, reject
	}
	op := owner.operations[b.locals]
	branch := op.branch
	if branch == nil || op != (boundOperation{span: item.Span, branch: branch}) ||
		len(branch.then) != 1 || len(branch.otherwise) != 1 {
		return false, reject
	}

	c := item.Condition
	condition := branch.condition
	binary := condition.binary
	double := letConversion{"Double", "Double"}
	if condition.site != c.Site || binary == nil || binary.operator != c.Operator ||
		binary.stringComparison != "" || binary.leftConversion != double || binary.rightConversion != double ||
		!b.doubleIfRead(c.Left.Site).matchesBoundLeaf(binary.left) ||
		!b.doubleIfRead(c.Right.Site).matchesBoundLeaf(binary.right) ||
		branch.elseSite != item.Else || branch.endSite != item.End ||
		branch.contextType != "Boolean" || branch.conversion == nil ||
		*branch.conversion != (letConversion{"Boolean", "Boolean"}) {
		return false, reject
	}
	condition.binary = nil
	if !reflect.DeepEqual(condition, boundValue{site: c.Site, typ: "Boolean"}) {
		return false, reject
	}
	for i, stmt := range [2]syntax.Item{item.Body[0], item.Alternative[0]} {
		op := [2]boundOperation{branch.then[0], branch.otherwise[0]}[i]
		if !match(stmt, op, b.locals+i) ||
			!b.assignmentScope().matchesAssignment(stmt, b.destination(stmt.Name), op.assignment.association, op.assignment) {
			return false, reject
		}
	}
	return true, nil
}
