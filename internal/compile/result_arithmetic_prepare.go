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

type resultArithmeticPreparation struct {
	module  *boundModule
	proc    *boundProcedure
	uses    map[source.Span]*resultArithmeticUse
	cases   map[source.Span]bool
	failure source.Span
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
	if len(statements)+len(facts)+len(receipts) == 0 {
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

func (p *resultArithmeticPreparation) visit(index int, op boundOperation, path []resultArithmeticBranch) {
	u := p.uses[op.span]
	a := op.assignment
	if u == nil {
		if a != nil && a.association != nil {
			u = p.uses[a.association.Span]
		}
		if u == nil && !p.looksLikeResultArithmetic(a) {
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
		return
	}
	u.consumed = true
}

// Reverse recognition is independent of the receipts and retained indexes.
// A plain result store or a whole call has a different checked/Bound shape.
func (p *resultArithmeticPreparation) looksLikeResultArithmetic(a *boundAssignment) bool {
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
	if p == nil || len(p.uses) == 0 {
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
	for span, u := range p.uses {
		if !u.consumed {
			p.fail(span)
		}
	}
	if p.failure.HasLocation() {
		return unsupported("Long result arithmetic lacks matching source, checked and Bound evidence", p.failure)
	}
	return nil
}

func (s resultArithmeticSource) matchesAssignment(m *boundModule, actual *boundAssignment, expected *ValueAssignment) bool {
	dst := s.destination()
	t := expected.SourceType
	if actual.integer != nil || actual.target != (boundLocation{id: dst.declaration.id, site: dst.use, typ: "Long"}) ||
		actual.conversion != (letConversion{t, "Long"}) {
		return false
	}
	return s.matchesOperand(m.symbols, s.expression, expected.expression, actual.value, resultAssignmentRoot)
}

// Compare actual operand nodes with the retained checked shapes. This is a
// structural check on an emitted assignment. It neither binds nor lowers it.
func (s resultArithmeticSource) matchesOperand(symbols map[boundID]boundSymbol, raw *syntax.Expression, e *checkedExpression, v boundValue, mode resultReadMode) bool {
	if e == nil || v.site != e.site || v.typ != e.typ {
		return false
	}
	if e.result != (boundID{}) {
		if mode != resultOperand || raw == nil || raw.Kind != syntax.NameExpression || raw.Site != e.site {
			return false
		}
		read := functionResultRead(raw.Site, s.header, s.typ, "Long")
		return read.matchesCheckedLeaf(e) && read.matchesBoundLeaf(v)
	}
	want := boundValue{}
	if e.array != nil {
		got := v.array
		if got == nil || got.lower != e.array.lower || got.upper != e.array.upper ||
			got.span != e.array.span || got.dynamic != e.array.dynamic || got.variant != e.array.variant ||
			!s.matchesOperand(symbols, nil, e.array.index, got.index, noResultRead) {
			return false
		}
		want.array, want.declaration = got, boundStorage(symbols, e.array.declaration)
		return want.declaration != (boundID{}) && sameArithmeticOperandFields(want, v)
	}
	switch e.kind {
	case syntax.NumberExpression, syntax.StringExpression, syntax.BooleanExpression, syntax.NullExpression:
	case syntax.NameExpression, syntax.QualifiedNameExpression:
		want.declaration = boundStorage(symbols, e.declaration)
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
				want.declaration = boundStorage(symbols, e.arrayBound.declaration)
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
			want.arguments = v.arguments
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
		want.intrinsic == got.intrinsic && len(want.arguments) == len(got.arguments) && want.arrayBound == got.arrayBound &&
		want.arrayBoundUpper == got.arrayBoundUpper && want.arrayBoundVariant == got.arrayBoundVariant
}

func (s resultArithmeticSource) matchesCall(symbols map[boundID]boundSymbol, fact *Call, got *boundCall) bool {
	if got == nil || got.target != (boundID{fact.Declaration.Span, boundProcedureRole}) ||
		got.result != (boundID{fact.Declaration.Span, boundResultRole}) ||
		got.paramArray != nil || !sameResultArithmeticEvidence(fact, got.fact) ||
		!sameResultArithmeticEvidence(fact.omitted, got.omitted) || len(got.arguments) != len(fact.Arguments) {
		return false
	}
	for i, expected := range fact.Arguments {
		a := got.arguments[i]
		if a.formalIndex >= uint32(len(fact.parameters)) || !sameResultArithmeticEvidence(expected, a.fact) {
			return false
		}
		formal := fact.parameters[a.formalIndex]
		id := boundID{formal.Name.Span, boundParameterRole}
		parameter, ok := symbols[id]
		if !ok || formal.Name != expected.Parameter || parameter.owner != got.target || parameter.name != formal.Name ||
			parameter.typ != formal.Type || parameter.passingMode != formal.PassingMode ||
			a.parameter != (boundLocation{id: id, site: expected.Parameter, typ: executionTypeName(formal.Type.Text)}) ||
			a.passingMode != formal.PassingMode {
			return false
		}
		value := a.value
		if expected.Declaration.Span.HasLocation() {
			want := boundStorage(symbols, expected.Declaration)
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
