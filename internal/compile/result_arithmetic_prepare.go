package compile

import (
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type resultArithmeticUse struct {
	source   *resultArithmeticSource
	checked  *resultArithmeticChecked
	receipt  *resultArithmeticReceipt
	consumed bool
}

type directStringConcatUse struct {
	site     *stringResultConcatSite
	receipt  *stringResultConcatReceipt
	consumed bool
}

type resultArithmeticPreparation struct {
	doubleReads    map[int]*boundAssignment
	module         *boundModule
	proc           *boundProcedure
	uses           map[source.Span]*resultArithmeticUse
	cases          map[source.Span]bool
	stringReads    map[source.Span]*boundAssignment
	originalString *syntax.Item
	stringConcats  map[source.Span]directStringConcatUse
	failure        source.Span
}

func (p *resultArithmeticPreparation) fail(span source.Span) {
	if span.Source() != p.module.source || !span.HasLocation() {
		span = p.proc.span
	}
	if !p.failure.HasLocation() || earlierArithmeticSpan(span, p.failure) {
		p.failure = span
	}
}

func (p *resultArithmeticPreparation) index() {
	m, proc := p.module, p.proc
	e := &m.resultArithmetic
	statements, facts, receipts := e.sources[proc.id], e.checked[proc.id], e.receipts[proc.id]
	if len(statements)+len(facts)+len(receipts)+len(p.stringConcats) == 0 {
		return
	}
	p.uses = make(map[source.Span]*resultArithmeticUse, len(statements))
	p.cases = make(map[source.Span]bool, len(proc.cases))
	for _, c := range proc.cases {
		p.cases[c.span] = true
	}
	for i := range statements {
		s := &statements[i]
		if p.uses[s.statement] != nil || !s.matchesOwner(m, proc) {
			p.fail(s.statement)
			continue
		}
		p.uses[s.statement] = &resultArithmeticUse{source: s}
	}
	for i := range facts {
		f := &facts[i]
		u := p.uses[f.fact.Span]
		if u == nil || u.checked != nil || !u.source.matchesFact(&f.fact) ||
			m.original == nil || f.index < 0 || f.index >= len(m.original.checks.ValueAssignments) ||
			!sameResultArithmeticEvidence(&f.fact, &m.original.checks.ValueAssignments[f.index]) {
			p.fail(f.fact.Span)
			continue
		}
		u.checked = f
	}
	for i := range receipts {
		r := &receipts[i]
		u := p.uses[r.statement]
		if u == nil || u.receipt != nil || u.checked == nil || r.checked != u.checked.index ||
			r.operation < 0 || !slices.Equal(u.source.path, r.path) {
			p.fail(r.statement)
			continue
		}
		u.receipt = r
	}
}

func (p *resultArithmeticPreparation) indexStringConcats() {
	var sites []stringResultConcatSite
	if p.module.original != nil {
		sites = p.module.original.stringConcatSites[p.proc.id]
	}
	receipts := p.proc.stringConcats
	if len(sites)+len(receipts) == 0 {
		return
	}
	p.stringConcats = make(map[source.Span]directStringConcatUse, len(sites))
	for i := range sites {
		s := &sites[i]
		if _, duplicate := p.stringConcats[s.statement]; duplicate {
			p.fail(s.statement)
		}
		p.stringConcats[s.statement] = directStringConcatUse{site: s}
	}
	for i := range receipts {
		r := &receipts[i]
		u := p.stringConcats[r.statement]
		if u.site == nil || u.receipt != nil || r.owner != p.proc.id || r.operation < 0 ||
			r.position != u.site.position || !slices.Equal(r.path, u.site.path) {
			p.fail(r.statement)
			continue
		}
		u.receipt = r
		p.stringConcats[r.statement] = u
	}
}

func (p *resultArithmeticPreparation) visit(index int, op boundOperation, path []resultArithmeticBranch, direct bool) {
	u := p.uses[op.span]
	a := op.assignment
	if u == nil {
		if a != nil && a.association != nil {
			u = p.uses[a.association.Span]
		}
		if u == nil && !looksLikeResultArithmetic(a) {
			p.visitExpressions(op, !p.existingResultRHS(index, op, path, direct))
			return
		}
	}
	if u == nil || u.checked == nil || u.receipt == nil || u.consumed ||
		op.span != u.source.statement || u.receipt.operation != index || !slices.Equal(u.receipt.path, path) ||
		a == nil || op != (boundOperation{span: op.span, assignment: a}) ||
		a.association == nil || a.association != p.module.resultArithmetic.live[u.checked.index] ||
		!sameResultArithmeticEvidence(&u.checked.fact, a.association) ||
		!u.source.matchesAssignment(p.module, a, &u.checked.fact) {
		p.fail(op.span)
		p.visitExpressions(op, true)
		return
	}
	u.consumed = true
	p.visitExpressions(op, false)
}

func (p *resultArithmeticPreparation) visitExpressions(op boundOperation, scanRHS bool) {
	visit := boundExpressionVisitor{visitValue: func(value boundValue) {
		if value.declaration.role == boundResultRole {
			// A displaced leaf can still carry the old operand's span.
			// Attribute an unwitnessed read to its actual operation.
			p.fail(op.span)
		}
	}}
	// P(true) already visits each child operation. Only the real expression
	// positions belonging to this operation are inventoried here.
	visit.operation(op, scanRHS, nil)
	if op.loop != nil {
		visit.location(op.loop.counter)
	}
}

func (p *resultArithmeticPreparation) existingResultRHS(index int, op boundOperation, path []resultArithmeticBranch, direct bool) bool {
	if u, ok := p.stringConcats[op.span]; ok {
		if p.directStringConcat(index, op, path, u) {
			return true
		}
		p.fail(op.span)
		return false
	}
	if op.assignment == nil {
		return false
	}
	if p.stringReads[op.span] == op.assignment {
		return true
	}
	if direct {
		if p.doubleReads[index] == op.assignment {
			delete(p.doubleReads, index)
			return true
		}
		for _, proof := range p.proc.longLocals {
			if proof.span == op.span && proof.index == index && proof.procedure == p.proc.span {
				// validateLongLocals checks the origin, complete RHS and
				// position before this inventory can report any error.
				return true
			}
		}
	}
	return false
}

// Direct slot preparation can be called without the earlier Function
// preparation. Match the checked source site and the recorded append position
// during the existing walk, then consume this proof for the current call only.
func (p *resultArithmeticPreparation) directStringConcat(index int, op boundOperation, path []resultArithmeticBranch, u directStringConcatUse) bool {
	original, a := p.originalString, op.assignment
	if original == nil || u.receipt == nil || u.consumed || u.receipt.operation != index ||
		u.receipt.assignment != a || !slices.Equal(u.site.path, path) ||
		op != (boundOperation{span: op.span, assignment: a}) {
		return false
	}
	items := original.Body
	for _, branch := range path {
		parent := resultStatementAt(items, branch.span)
		if parent == nil || parent.Kind != branch.kind {
			return false
		}
		items = parent.Body
		if branch.alternative {
			items = parent.Alternative
		}
	}
	rawIndex := u.site.position.sourceIndex
	stmt := resultStatementAt(items, u.site.statement)
	if rawIndex < 0 || rawIndex >= len(items) || stmt != &items[rawIndex] {
		return false
	}
	m := p.module
	proof, ok := m.original.checks.stringResultConcat(*original, *stmt)
	retained := checkedStringAssignment(&m.original.checks, stmt.Span)
	if !ok || !m.matchesStringConcatAssignment(p.proc, original, proof, retained, a) {
		return false
	}
	u.consumed = true
	p.stringConcats[op.span] = u
	return true
}

func resultStatementAt(items []syntax.Item, span source.Span) *syntax.Item {
	var found *syntax.Item
	for i := range items {
		if items[i].Span == span {
			if found != nil {
				return nil
			}
			found = &items[i]
		}
	}
	return found
}

// Reverse recognition is independent of the receipts and retained indexes.
// A plain result store or a whole call has a different checked/Bound shape.
func looksLikeResultArithmetic(a *boundAssignment) bool {
	if a == nil || a.target.array != nil {
		return false
	}
	f := a.association
	longResult := a.target.id.role == boundResultRole && a.target.typ == "Long"
	longFact := f != nil && f.FunctionResult && strings.EqualFold(f.TargetType.Text, "Long")
	if !longResult && !longFact {
		return false
	}
	if longFact && f.expression != nil {
		switch f.expression.kind {
		case syntax.BinaryExpression, syntax.GroupExpression, syntax.UnaryExpression, syntax.QualifiedNameExpression:
			return true
		}
	}
	v := a.value
	return v.binary != nil || v.group != nil || v.unary != nil || v.declaration.role == boundResultRole ||
		v.declaration.role == boundModuleVariableRole && !syntax.IsPlainIdentifier(v.site.Text)
}

func arithmeticChildForPreparation(p *resultArithmeticPreparation, path []resultArithmeticBranch, op boundOperation, kind syntax.Kind, alternative bool) []resultArithmeticBranch {
	if p == nil || len(p.uses)+len(p.stringConcats) == 0 {
		return nil
	}
	if kind == syntax.BlockIf && p.cases[op.span] {
		kind = syntax.SingleCase
	}
	if kind == syntax.DoWhile && op.doWhile.until {
		kind = syntax.DoUntil
	}
	return append(path, resultArithmeticBranch{kind, op.span, alternative})
}

func (p *resultArithmeticPreparation) finish() error {
	for _, assignment := range p.doubleReads {
		p.fail(assignment.target.site.Span)
	}
	for span, u := range p.uses {
		if !u.consumed {
			p.fail(span)
		}
	}
	for span, u := range p.stringConcats {
		if !u.consumed {
			p.fail(span)
		}
	}
	p.inventoryRemainders()
	if p.failure.HasLocation() {
		return unsupported("Long result arithmetic lacks matching source, checked and Bound evidence", p.failure)
	}
	return nil
}

// Check orphan owner keys and the reverse index of live associations. A known
// but unreachable owner need not be lowered just to account for its entries.
func (p *resultArithmeticPreparation) inventoryRemainders() {
	e := &p.module.resultArithmetic
	if len(e.sources)+len(e.checked)+len(e.receipts)+len(e.live) == 0 {
		return
	}
	owners := make(map[boundID]bool, len(p.module.procedures))
	for _, proc := range p.module.procedures {
		owners[proc.id] = true
	}
	type claim struct {
		owner boundID
		span  source.Span
	}
	sources := make(map[source.Span]boundID)
	checked, issued := make(map[int]claim), make(map[int]claim)
	for owner, statements := range e.sources {
		if !owners[owner] && len(statements) == 0 {
			p.fail(owner.declaration)
		}
		for _, record := range statements {
			if _, duplicate := sources[record.statement]; duplicate || !owners[owner] ||
				record.destination().owner != owner {
				p.fail(record.statement)
			}
			sources[record.statement] = owner
		}
	}
	for owner, facts := range e.checked {
		if !owners[owner] && len(facts) == 0 {
			p.fail(owner.declaration)
		}
		for _, fact := range facts {
			s := fact.fact.Span
			if prior, dup := checked[fact.index]; dup {
				p.fail(prior.span)
				p.fail(s)
			}
			if fromSource, ok := sources[s]; !ok || fromSource != owner || !owners[owner] ||
				fact.fact.Declaration.Span != owner.declaration {
				p.fail(s)
			}
			delete(sources, s)
			checked[fact.index] = claim{owner, s}
		}
	}
	for owner, receipts := range e.receipts {
		if !owners[owner] && len(receipts) == 0 {
			p.fail(owner.declaration)
		}
		for _, r := range receipts {
			here := claim{owner, r.statement}
			if prior, dup := issued[r.checked]; dup {
				p.fail(prior.span)
				p.fail(here.span)
			}
			if !owners[owner] || checked[r.checked] != here || e.live[r.checked] == nil {
				p.fail(here.span)
			}
			issued[r.checked] = here
		}
	}
	for span := range sources {
		p.fail(span)
	}
	for index, want := range checked {
		if _, ok := issued[index]; !ok {
			p.fail(want.span)
		}
	}
	for index, live := range e.live {
		want, ok := issued[index]
		if live == nil {
			p.fail(want.span)
		} else if !ok || live.Span != want.span || live.Declaration.Span != want.owner.declaration {
			p.fail(live.Span)
		}
	}
}

func (s resultArithmeticSource) matchesAssignment(m *boundModule, actual *boundAssignment, expected *ValueAssignment) bool {
	dst := s.destination()
	t := expected.SourceType
	if actual.integer != nil || actual.target != (boundLocation{id: dst.declaration.id, site: dst.use, typ: "Long"}) ||
		actual.conversion != (letConversion{t, "Long"}) {
		return false
	}
	symbols := resultArithmeticSymbols{actual: m.symbols, original: m.resultArithmetic.declarations}
	return s.matchesOperand(symbols, s.expression, expected.expression, actual.value, resultAssignmentRoot)
}

// Compare actual operand nodes with the retained checked shapes. This is a
// structural check on an emitted assignment. It neither binds nor lowers it.
func (s resultArithmeticSource) matchesOperand(symbols resultArithmeticSymbols, raw *syntax.Expression, e *checkedExpression, v boundValue, mode resultReadMode) bool {
	if e == nil || v.site != e.site || v.typ != e.typ {
		return false
	}
	if e.result != (boundID{}) {
		if mode != resultOperand || raw == nil || raw.Kind != syntax.NameExpression || raw.Site != e.site {
			return false
		}
		read := functionResultRead(raw.Site, s.header, s.typ, "Long")
		return symbols.matches(e.result) && read.matchesCheckedLeaf(e) && read.matchesBoundLeaf(v)
	}
	want := boundValue{}
	if e.array != nil {
		got := v.array
		if got == nil || got.lower != e.array.lower || got.upper != e.array.upper ||
			got.span != e.array.span || got.dynamic != e.array.dynamic || got.variant != e.array.variant ||
			!s.matchesOperand(symbols, nil, e.array.index, got.index, noResultRead) {
			return false
		}
		want.array, want.declaration = got, symbols.storage(e.array.declaration)
		return want.declaration != (boundID{}) && sameArithmeticOperandFields(want, v)
	}
	switch e.kind {
	case syntax.NumberExpression, syntax.StringExpression, syntax.BooleanExpression, syntax.NullExpression:
	case syntax.NameExpression, syntax.QualifiedNameExpression:
		want.declaration = symbols.storage(e.declaration)
		if want.declaration == (boundID{}) {
			return false
		}
	case syntax.GroupExpression:
		var inner *syntax.Expression
		if raw != nil {
			inner = raw.Left
		}
		if v.group == nil || !s.matchesOperand(symbols, inner, e.left, *v.group, mode) {
			return false
		}
		want.group = v.group
	case syntax.UnaryExpression:
		if v.unary == nil || v.unarySpan != e.operator.Span || !s.matchesOperand(symbols, nil, e.operand, *v.unary, noResultRead) {
			return false
		}
		want.unary, want.unarySpan = v.unary, e.operator.Span
	case syntax.BinaryExpression, syntax.ComparisonExpression:
		b := v.binary
		var lhs, rhs *syntax.Expression
		if raw != nil {
			lhs, rhs = raw.Left, raw.Right
		}
		lmode, rmode := mode.childModes(e.operator.Text)
		t := e.typ
		if e.kind == syntax.ComparisonExpression {
			t, lmode, rmode = e.operandType, noResultRead, noResultRead
		}
		if b == nil || b.operator != e.operator || b.stringComparison != e.stringComparison ||
			!s.matchesOperand(symbols, lhs, e.left, b.left, lmode) ||
			!s.matchesOperand(symbols, rhs, e.right, b.right, rmode) ||
			b.leftConversion != (letConversion{b.left.typ, t}) || b.rightConversion != (letConversion{b.right.typ, t}) {
			return false
		}
		want.binary = b
	case syntax.FunctionCallExpression:
		if e.call != nil {
			if !s.matchesCall(symbols, e.call, v.call) {
				return false
			}
			want.call = v.call
		} else {
			if e.intrinsic == intrinsic.Invalid {
				return false
			}
			want.intrinsic = e.intrinsic
			if e.arrayBound != nil {
				want.declaration = symbols.storage(e.arrayBound.declaration)
				want.arrayBound, want.arrayBoundUpper, want.arrayBoundVariant = true, e.arrayBound.upper, e.arrayBound.variant
				return want.declaration != (boundID{}) && sameArithmeticOperandFields(want, v)
			}
			if len(v.arguments) != len(e.arguments) {
				return false
			}
			for i, arg := range e.arguments {
				if !s.matchesOperand(symbols, nil, arg, v.arguments[i], noResultRead) {
					return false
				}
			}
			if len(e.arguments) != 0 {
				want.arguments = v.arguments
			}
		}
	default:
		return false
	}
	return sameArithmeticOperandFields(want, v)
}

// The caller has already compared the site/type and checked every child used
// by want. No extra operand fields may appear in the emitted node.
func sameArithmeticOperandFields(want, got boundValue) bool {
	return want.declaration == got.declaration && want.call == got.call && want.binary == got.binary &&
		want.group == got.group && want.unary == got.unary && want.unarySpan == got.unarySpan && want.array == got.array &&
		want.intrinsic == got.intrinsic && len(want.arguments) == len(got.arguments) &&
		(want.arguments == nil) == (got.arguments == nil) && want.arrayBound == got.arrayBound &&
		want.arrayBoundUpper == got.arrayBoundUpper && want.arrayBoundVariant == got.arrayBoundVariant
}

func (s resultArithmeticSource) matchesCall(symbols resultArithmeticSymbols, fact *Call, got *boundCall) bool {
	if got == nil || got.target != (boundID{fact.Declaration.Span, boundProcedureRole}) ||
		got.result != (boundID{fact.Declaration.Span, boundResultRole}) ||
		!symbols.matches(got.target) || !symbols.matches(got.result) ||
		got.paramArray != nil || !sameResultArithmeticEvidence(fact, got.fact) ||
		!sameResultArithmeticEvidence(fact.omitted, got.omitted) || len(got.arguments) != len(fact.Arguments) ||
		len(fact.Arguments) == 0 && got.arguments != nil {
		return false
	}
	for _, formal := range fact.parameters {
		if !symbols.matches(boundID{formal.Name.Span, boundParameterRole}) {
			return false
		}
	}
	for i, expected := range fact.Arguments {
		a := got.arguments[i]
		if a.formalIndex >= uint32(len(fact.parameters)) || !sameResultArithmeticEvidence(expected, a.fact) {
			return false
		}
		formal := fact.parameters[a.formalIndex]
		id := boundID{formal.Name.Span, boundParameterRole}
		parameter, ok := symbols.actual[id]
		if !ok || formal.Name != expected.Parameter || parameter.owner != got.target || parameter.name != formal.Name ||
			parameter.typ != formal.Type || parameter.passingMode != formal.PassingMode ||
			a.parameter != (boundLocation{id: id, site: expected.Parameter, typ: executionTypeName(formal.Type.Text)}) ||
			a.passingMode != formal.PassingMode {
			return false
		}
		value := a.value
		if expected.Declaration.Span.HasLocation() {
			want := symbols.storage(expected.Declaration)
			if want == (boundID{}) || value.declaration != want {
				return false
			}
		}
		if expected.expression != nil {
			if !s.matchesOperand(symbols, nil, expected.expression, value, noResultRead) {
				return false
			}
		} else {
			want := boundValue{declaration: value.declaration}
			if !expected.Declaration.Span.HasLocation() {
				want.declaration = boundID{}
			}
			if value.site != expected.Expression || value.typ != expected.SourceType || !sameArithmeticOperandFields(want, value) {
				return false
			}
		}
	}
	return true
}
