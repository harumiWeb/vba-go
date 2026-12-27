package compile

import (
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// These witnesses are independent of the mutable assignment and symbol table.
// Keep only the declarations used here and the source-derived arithmetic facts.
type longLocalEvidence struct {
	index, sourceIndex int
	bare               bool
	span, procedure    source.Span
	header, target     syntax.Atom
	private            bool
	parameters         []boundID
	destination        boundID
	declarations       map[source.Span]longLocalDeclaration
	rhs                *checkedExpression
}

type longLocalDeclaration struct {
	id                 boundID
	name, typ, passing syntax.Atom
}

// Select strict checking even if a result leaf lost its kind or ID.
func rawLongResult(e *syntax.Expression, name string) bool {
	return e != nil && (strings.EqualFold(e.Site.Text, name) ||
		rawLongResult(e.Left, name) || rawLongResult(e.Right, name))
}

func checkedLongResult(e *checkedExpression, header syntax.Atom) bool {
	return e != nil && (e.result != (boundID{}) || e.declaration == header || strings.EqualFold(e.site.Text, header.Text) ||
		checkedLongResult(e.left, header) || checkedLongResult(e.right, header) || checkedLongResult(e.operand, header))
}

func longLocalToken(src source.Snapshot, a syntax.Atom, start, end int) bool {
	lo, hi := a.Span.Bounds()
	return a.Span.Source() == src && start <= lo && lo < hi && hi <= end && src.Text()[lo:hi] == a.Text
}

func (p *longLocalEvidence) scalar(proc, item syntax.Item, name string) (boundID, bool) {
	d, ok := uniqueProcedureScalar(proc, item, name)
	if !ok {
		return boundID{}, false
	}
	declaration, ok := longLocalScalarDeclaration(proc, item, d)
	if !ok {
		return boundID{}, false
	}
	p.declarations[d.Name.Span] = declaration
	return declaration.id, true
}

func longLocalScalarDeclaration(proc, item, d syntax.Item) (longLocalDeclaration, bool) {
	src := proc.Span.Source()
	if !strings.EqualFold(d.Type.Text, "Long") || d.Span.Source() != src {
		return longLocalDeclaration{}, false
	}
	start, end := d.Span.Bounds()
	_, afterName := d.Name.Span.Bounds()
	if !longLocalToken(src, d.Name, start, end) || !longLocalToken(src, d.Type, afterName, end) {
		return longLocalDeclaration{}, false
	}
	role := boundLocalRole
	_, headerEnd := proc.Type.Span.Bounds()
	if slices.ContainsFunc(proc.Parameters, func(formal syntax.Item) bool { return formal.Name.Span == d.Name.Span }) {
		role = boundParameterRole
		nameStart, _ := d.Name.Span.Bounds()
		_, headerNameEnd := proc.Name.Span.Bounds()
		if !requiredScalarByVal(d) || !longLocalToken(src, d.Passing, start, nameStart) || start < headerNameEnd || end > headerEnd {
			return longLocalDeclaration{}, false
		}
	} else if start < headerEnd || d.PassingMode != syntax.UnknownPassingMode || d.Passing != (syntax.Atom{}) ||
		d.Optional != (syntax.Atom{}) || d.Value != (syntax.Atom{}) {
		return longLocalDeclaration{}, false
	} else {
		// Source order and membership must agree even on reassembly.
		found := false
		for _, stmt := range proc.Body {
			if stmt.Span == item.Span {
				break
			}
			if stmt.Kind == syntax.Local && stmt.Name == d.Name && stmt.Type == d.Type && stmt.Span == d.Span {
				found = true
				break
			}
		}
		if !found {
			return longLocalDeclaration{}, false
		}
	}
	return longLocalDeclaration{boundID{d.Name.Span, role}, d.Name, d.Type, d.Passing}, true
}

// Check both subtrees, including the side with no result read. A group
// preserves the context but cannot itself authorize a bare copy.
func (p *longLocalEvidence) operand(proc, item syntax.Item, e *syntax.Expression, mode resultReadMode) bool {
	if e == nil || e.Call != nil || len(e.ArrayIndices) != 0 || e.Qualifier != (syntax.Atom{}) || e.Member != (syntax.Atom{}) {
		return false
	}
	src := proc.Span.Source()
	start, end := e.Site.Span.Bounds()
	if !longLocalToken(src, e.Site, start, end) {
		return false
	}
	if e.Kind == syntax.BinaryExpression {
		child := mode.binary(e.Operator.Text)
		if child == noResultRead || e.Left == nil || e.Right == nil {
			return false
		}
		l, afterLeft := e.Left.Site.Span.Bounds()
		beforeRight, r := e.Right.Site.Span.Bounds()
		return start == l && end == r && longLocalToken(src, e.Operator, afterLeft, beforeRight) &&
			p.operand(proc, item, e.Left, child) && p.operand(proc, item, e.Right, child)
	}
	if e.Operator != (syntax.Atom{}) || e.Right != nil {
		return false
	}
	if e.Kind == syntax.GroupExpression && e.Left != nil {
		l, r := e.Left.Site.Span.Bounds()
		return start < l && r < end && p.operand(proc, item, e.Left, mode)
	}
	if e.Left != nil {
		return false
	}
	switch e.Kind {
	case syntax.NumberExpression:
		_, ok := smallInteger(e.Site.Text)
		return ok
	case syntax.NameExpression:
		if strings.EqualFold(e.Site.Text, proc.Name.Text) {
			return mode == resultOperand
		}
		_, ok := p.scalar(proc, item, e.Site.Text)
		return ok
	}
	return false
}

func plainLongLocalTarget(item syntax.Item) bool {
	return syntax.IsPlainIdentifier(item.Name.Text) && item.Qualifier == (syntax.Atom{}) && item.Member == (syntax.Atom{}) &&
		len(item.Indices) == 0 && !item.ArrayAccessSpan.HasLocation() && item.Expression == nil && item.Comparison == nil &&
		len(item.Body) == 0 && len(item.Alternative) == 0 && item.LiteralKind == 0
}

// Check the actual direct body element in both passes. Structured bodies
// also reach checkArithmeticAssignment, but are not elements of proc.Body.
func (r *Result) longLocalSource(proc, item syntax.Item, a *ValueAssignment) (longLocalEvidence, bool) {
	var p longLocalEvidence
	if proc.Kind != syntax.Function || !strings.EqualFold(proc.Type.Text, "Long") || !scalarDeclaration(proc) ||
		!resultLocationKnown(proc) || item.Kind != syntax.ArithmeticAssignment || !plainLongLocalTarget(item) ||
		item.Arithmetic == nil || item.Value != item.Arithmetic.Site || a.Span != item.Span || a.Target != item.Name ||
		a.Value != item.Value || a.FunctionResult || a.arrayTarget != nil || a.SourceDeclaration != (syntax.Atom{}) ||
		a.Call != nil || a.longLiteral != nil || !rawLongResult(item.Arithmetic, proc.Name.Text) {
		return p, false
	}
	p = newLongLocalEvidence(proc, item)
	if !r.uniqueResultOwner(proc) || !p.directSite(proc, item) {
		return p, false
	}
	src := proc.Span.Source()
	begin, end := proc.Span.Bounds()
	start, stop := item.Span.Bounds()
	_, afterName := proc.Name.Span.Bounds()
	_, afterTarget := item.Name.Span.Bounds()
	if !proc.Span.HasLocation() || item.Span.Source() != src || stop > end ||
		!longLocalToken(src, proc.Name, begin, start) || !longLocalToken(src, proc.Type, afterName, start) ||
		!longLocalToken(src, item.Name, start, stop) || !longLocalToken(src, item.Value, afterTarget, stop) {
		return p, false
	}
	dst, ok := p.scalar(proc, item, item.Name.Text)
	if !ok || dst.role != boundLocalRole || a.Declaration != p.declarations[dst.declaration].name ||
		a.TargetType != p.declarations[dst.declaration].typ {
		return p, false
	}
	p.destination = dst
	valid := p.operand(proc, item, item.Arithmetic, resultAssignmentRoot)
	return p, valid
}

func (r *Result) uniqueResultOwner(proc syntax.Item) bool {
	key := strings.ToLower(proc.Name.Text)
	defs := r.moduleNames.procedures[key]
	if len(defs) != 1 || defs[0].Kind != syntax.Function || defs[0].Name != proc.Name || defs[0].Type != proc.Type ||
		defs[0].Span != proc.Span || defs[0].Private != proc.Private || len(r.moduleNames.variables[key]) != 0 {
		return false
	}
	src := proc.Span.Source()
	for _, name := range r.unknownModuleNames {
		if name.Span.Source() == src && strings.EqualFold(name.Text, proc.Name.Text) {
			return false
		}
	}
	return true
}

func (m *boundModule) bindLongLocal(origins map[source.Span]longLocalEvidence, owner *boundProcedure, proc *syntax.Item, item syntax.Item, a *ValueAssignment, index int) (*boundAssignment, longLocalEvidence) {
	p, ok := origins[item.Span]
	if !ok || p.procedure != proc.Span || p.header != proc.Name || p.target != item.Name || p.rhs.site != item.Value {
		return nil, p
	}
	if !p.bare && !p.matchesArithmeticSite(owner, *proc, item) {
		return nil, p
	}
	p.index = index
	return m.longLocalAssignment(p, owner, proc, item, a), p.retained()
}

func (p *longLocalEvidence) matchesArithmeticSite(owner *boundProcedure, proc, item syntax.Item) bool {
	result := p.declarations[p.header.Span]
	if item.Kind != syntax.ArithmeticAssignment || !longLocalReadSite(proc, item) || !plainLongLocalTarget(item) ||
		proc.Type != result.typ || proc.Private != p.private || owner.span != p.procedure ||
		owner.id != (boundID{p.header.Span, boundProcedureRole}) || owner.result != result.id {
		return false
	}
	position, ok := directStatementSite(proc, item)
	return ok && position == (directStatementPosition{p.sourceIndex, p.index})
}

// A binding is scoped to one proven direct Long-local arithmetic statement.
// Its expected operand advances in lockstep with the live syntax and fact.
type longLocalBinding struct {
	proof *longLocalEvidence
	owner *boundProcedure
	proc  *syntax.Item
}

func matchesLongLocalOperand(raw *syntax.Expression, want, actual *checkedExpression) bool {
	if want == nil || raw.Kind != want.kind || raw.Site != want.site || raw.Operator != want.operator ||
		actual.typ != want.typ || actual.declaration != want.declaration || actual.result != want.result ||
		(raw.Left == nil) != (want.left == nil) || (raw.Right == nil) != (want.right == nil) ||
		(actual.left == nil) != (want.left == nil) || (actual.right == nil) != (want.right == nil) ||
		raw.Call != nil || len(raw.ArrayIndices) != 0 || raw.Qualifier != (syntax.Atom{}) || raw.Member != (syntax.Atom{}) {
		return false
	}
	switch want.kind {
	case syntax.NumberExpression, syntax.NameExpression, syntax.GroupExpression, syntax.BinaryExpression:
		return true
	}
	return false
}

func (binding longLocalBinding) bindRead(want, actual *checkedExpression, symbols map[boundID]boundSymbol, mode resultReadMode) (boundValue, bool) {
	p := binding.proof
	d, ok := p.declarations[want.declaration.Span]
	if !ok || d.name != want.declaration {
		return boundValue{}, false
	}
	if d.id.role == boundResultRole {
		if mode != resultOperand || d.id != binding.owner.result {
			return boundValue{}, false
		}
		return functionResultRead(want.site, d.name, d.typ, want.typ).bind(symbols, actual)
	}
	if actual.result != (boundID{}) {
		return boundValue{}, false
	}
	index := -1
	if d.id.role == boundParameterRole {
		index = slices.Index(p.parameters, d.id)
		if index < 0 || slices.Contains(p.parameters[index+1:], d.id) {
			return boundValue{}, false
		}
	}
	read := declaredRead{use: want.site, declaration: d, owner: binding.owner.id, typ: want.typ}
	return read.bindStorage(symbols, binding.owner, binding.proc, index, actual.site, actual.declaration, actual.typ)
}

func (p *longLocalEvidence) valid(m *boundModule, b *boundAssignment) bool {
	if p.rhs == nil || b == nil || b.association == nil || b.integer != nil || p.span.Source() != m.source ||
		b.target != (boundLocation{id: p.destination, site: p.target, typ: "Long"}) || b.conversion != (letConversion{"Long", "Long"}) {
		return false
	}
	a := b.association
	if !p.matchesAssignment(a) {
		return false
	}
	owner := boundID{p.header.Span, boundProcedureRole}
	for _, d := range p.declarations {
		if !d.matches(m, owner, false) {
			return false
		}
		if d.id.role == boundResultRole {
			d.id = owner
			if !d.matches(m, owner, p.private) {
				return false
			}
		} else if boundStorage(m.symbols, d.name) != d.id {
			return false
		}
	}
	if p.bare {
		read := p.resultRead()
		_, ok := read.bind(m.symbols, a.expression)
		return ok && read.matchesBoundLeaf(b.value)
	}
	return p.matchesOperand(p.rhs, a.expression, b.value)
}

func (d longLocalDeclaration) matches(m *boundModule, owner boundID, private bool) bool {
	return d.matchesSymbol(m.symbols, owner, private)
}

func (d longLocalDeclaration) matchesSymbol(symbols map[boundID]boundSymbol, owner boundID, private bool) bool {
	kind, mode := syntax.Local, syntax.UnknownPassingMode
	switch d.id.role {
	case boundProcedureRole, boundResultRole:
		kind = syntax.Function
	case boundParameterRole:
		mode = syntax.ByVal
	}
	s, ok := symbols[d.id]
	return ok && s.id == d.id && s.owner == owner && s.kind == kind && s.private == private &&
		s.name == d.name && s.typ == d.typ && s.passing == d.passing && s.passingMode == mode &&
		s.optional == (syntax.Atom{}) && s.defaultValue == (syntax.Atom{}) && s.paramArray == (syntax.Atom{}) &&
		s.arrayBounds == (syntax.Atom{}) && !s.dynamicArray && len(s.arrayDimensions) == 0
}

func (p *longLocalEvidence) matchesOperand(want, e *checkedExpression, v boundValue) bool {
	if want == nil || e == nil || e.site != want.site || e.kind != want.kind || e.typ != want.typ || e.operator != want.operator ||
		e.declaration != want.declaration || e.result != want.result || e.stringComparison != "" || e.operandType != "" ||
		e.operand != nil || e.call != nil || e.intrinsic != intrinsic.Invalid || len(e.arguments) != 0 || e.array != nil || e.arrayBound != nil ||
		v.site != want.site || v.typ != want.typ || v.call != nil || v.unary != nil || v.unarySpan != (source.Span{}) ||
		v.array != nil || v.intrinsic != intrinsic.Invalid || len(v.arguments) != 0 || v.arrayBound || v.arrayBoundUpper || v.arrayBoundVariant {
		return false
	}
	if want.kind == syntax.BinaryExpression {
		b := v.binary
		return b != nil && v.group == nil && v.declaration == (boundID{}) && b.operator == want.operator && b.stringComparison == "" &&
			b.leftConversion == (letConversion{want.left.typ, want.typ}) && b.rightConversion == (letConversion{want.right.typ, want.typ}) &&
			p.matchesOperand(want.left, e.left, b.left) && p.matchesOperand(want.right, e.right, b.right)
	}
	if v.binary != nil || e.right != nil {
		return false
	}
	if want.kind == syntax.GroupExpression {
		return v.group != nil && v.declaration == (boundID{}) && p.matchesOperand(want.left, e.left, *v.group)
	}
	if v.group != nil || e.left != nil {
		return false
	}
	if want.kind == syntax.NumberExpression {
		return v.declaration == (boundID{})
	}
	d, ok := p.declarations[want.declaration.Span]
	return ok && d.name == want.declaration && v.declaration == d.id
}

func boundLongResult(v *boundValue) bool {
	if v == nil {
		return false
	}
	if v.declaration.role == boundResultRole || boundLongResult(v.group) || boundLongResult(v.unary) ||
		v.binary != nil && (boundLongResult(&v.binary.left) || boundLongResult(&v.binary.right)) {
		return true
	}
	for i := range v.arguments {
		if boundLongResult(&v.arguments[i]) {
			return true
		}
	}
	return v.array != nil && boundLongResult(&v.array.index)
}
