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
	index           int
	span, procedure source.Span
	header, target  syntax.Atom
	private         bool
	parameters      []boundID
	destination     boundID
	declarations    map[source.Span]longLocalDeclaration
	rhs             *checkedExpression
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
	src := proc.Span.Source()
	if !ok || !strings.EqualFold(d.Type.Text, "Long") || d.Span.Source() != src {
		return boundID{}, false
	}
	start, end := d.Span.Bounds()
	_, afterName := d.Name.Span.Bounds()
	if !longLocalToken(src, d.Name, start, end) || !longLocalToken(src, d.Type, afterName, end) {
		return boundID{}, false
	}
	role := boundLocalRole
	_, headerEnd := proc.Type.Span.Bounds()
	if slices.Contains(p.parameters, boundID{d.Name.Span, boundParameterRole}) {
		role = boundParameterRole
		nameStart, _ := d.Name.Span.Bounds()
		_, headerNameEnd := proc.Name.Span.Bounds()
		if !requiredScalarByVal(d) || !longLocalToken(src, d.Passing, start, nameStart) || start < headerNameEnd || end > headerEnd {
			return boundID{}, false
		}
	} else if start < headerEnd || d.PassingMode != syntax.UnknownPassingMode || d.Passing != (syntax.Atom{}) ||
		d.Optional != (syntax.Atom{}) || d.Value != (syntax.Atom{}) {
		return boundID{}, false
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
			return boundID{}, false
		}
	}
	id := boundID{d.Name.Span, role}
	p.declarations[d.Name.Span] = longLocalDeclaration{id, d.Name, d.Type, d.Passing}
	return id, true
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
	key := strings.ToLower(proc.Name.Text)
	defs := r.moduleNames.procedures[key]
	if len(defs) != 1 || defs[0].Kind != syntax.Function || defs[0].Name != proc.Name || defs[0].Type != proc.Type ||
		defs[0].Span != proc.Span || defs[0].Private != proc.Private || len(r.moduleNames.variables[key]) != 0 {
		return p, false
	}
	src := proc.Span.Source()
	for _, name := range r.unknownModuleNames {
		if name.Span.Source() == src && strings.EqualFold(name.Text, proc.Name.Text) {
			return p, false
		}
	}
	direct := false
	for _, stmt := range proc.Body {
		if stmt.Span == item.Span {
			if direct || stmt.Kind != item.Kind || stmt.Name != item.Name || stmt.Value != item.Value ||
				stmt.Arithmetic != item.Arithmetic || !plainLongLocalTarget(stmt) {
				return p, false
			}
			direct = true
		}
	}
	begin, end := proc.Span.Bounds()
	start, stop := item.Span.Bounds()
	_, afterName := proc.Name.Span.Bounds()
	_, afterTarget := item.Name.Span.Bounds()
	if !direct || !proc.Span.HasLocation() || item.Span.Source() != src || stop > end ||
		!longLocalToken(src, proc.Name, begin, start) || !longLocalToken(src, proc.Type, afterName, start) ||
		!longLocalToken(src, item.Name, start, stop) || !longLocalToken(src, item.Value, afterTarget, stop) {
		return p, false
	}
	p.span, p.procedure, p.header, p.target, p.private = item.Span, proc.Span, proc.Name, item.Name, proc.Private
	p.declarations = map[source.Span]longLocalDeclaration{
		proc.Name.Span: {boundID{proc.Name.Span, boundResultRole}, proc.Name, proc.Type, syntax.Atom{}},
	}
	for _, formal := range proc.Parameters {
		p.parameters = append(p.parameters, boundID{formal.Name.Span, boundParameterRole})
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

// Revisit the normalized module even when the declaration index predates
// a conflicting member. Only the original Function may own this read.
func (m *boundModule) bindLongLocal(r *Result, module syntax.Module, proc, item syntax.Item, a *ValueAssignment, index int) (*boundAssignment, longLocalEvidence) {
	p, ok := r.longLocalSource(proc, item, a)
	if !ok || proc.Span.Source() != module.Source {
		return nil, p
	}
	count := 0
	for _, member := range module.Items {
		if !strings.EqualFold(member.Name.Text, proc.Name.Text) {
			continue
		}
		switch member.Kind {
		case syntax.Function, syntax.Sub, syntax.ModuleVariable:
			if member.Kind != syntax.Function || member.Span != proc.Span || member.Name != proc.Name || member.Type != proc.Type {
				return nil, p
			}
			count++
		case syntax.Unknown:
			if retainedModuleDeclaration(member, module.Source) {
				return nil, p
			}
		}
	}
	if count != 1 {
		return nil, p
	}
	// Reuse the checker on the restricted, call-free original tree to obtain
	// independent types and declarations. No module lookup or new type table.
	p.index = index
	p.rhs = checkArithmeticIn(&Result{}, proc, item, item.Arithmetic, resultAssignmentRoot)
	if p.rhs == nil || p.rhs.typ != "Long" || a.expression == nil {
		return nil, p
	}
	ctx := resultContext{proc.Name, item.Arithmetic, resultAssignmentRoot}
	value, ok := makeBoundOperand(a.expression, m.symbols, ctx)
	if !ok {
		return nil, p
	}
	b := &boundAssignment{
		target: boundLocation{id: boundStorage(m.symbols, a.Declaration), site: a.Target, typ: "Long"},
		value:  value, association: a, conversion: letConversion{a.SourceType, "Long"},
	}
	if !p.valid(m, b) {
		return nil, p
	}
	return b, p
}

func (p *longLocalEvidence) valid(m *boundModule, b *boundAssignment) bool {
	if p.rhs == nil || b == nil || b.association == nil || b.integer != nil || p.span.Source() != m.source ||
		b.target != (boundLocation{id: p.destination, site: p.target, typ: "Long"}) || b.conversion != (letConversion{"Long", "Long"}) {
		return false
	}
	a := b.association
	dst := p.declarations[p.destination.declaration]
	if a.Span != p.span || a.Target != p.target || a.Declaration != dst.name || a.TargetType != dst.typ ||
		a.Value != p.rhs.site || a.SourceType != "Long" || a.FunctionResult || a.arrayTarget != nil ||
		a.SourceDeclaration != (syntax.Atom{}) || a.Call != nil || a.longLiteral != nil {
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
	return p.matchesOperand(p.rhs, a.expression, b.value)
}

func (d longLocalDeclaration) matches(m *boundModule, owner boundID, private bool) bool {
	kind, mode := syntax.Local, syntax.UnknownPassingMode
	switch d.id.role {
	case boundProcedureRole, boundResultRole:
		kind = syntax.Function
	case boundParameterRole:
		mode = syntax.ByVal
	}
	s, ok := m.symbols[d.id]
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
	return v.declaration.role == boundResultRole || boundLongResult(v.group) ||
		v.binary != nil && (boundLongResult(&v.binary.left) || boundLongResult(&v.binary.right))
}

func (m *boundModule) validateLongLocals(proc *boundProcedure) error {
	return m.validateLongLocalOps(proc, proc.operations, proc.longLocals, make(map[*boundOperation]bool))
}

// Witness indices belong only to the direct procedure body. Check both
// branches and loop bodies with no witnesses, even for an untaken path.
func (m *boundModule) validateLongLocalOps(proc *boundProcedure, ops []boundOperation, proofs []longLocalEvidence, seen map[*boundOperation]bool) error {
	for i := range ops {
		op := &ops[i]
		if op.branch != nil || op.loop != nil || op.doWhile != nil {
			// Assembly creates a tree. Do not revisit a damaged structural node.
			if seen[op] {
				return unsupported("repeated structured operation in local result validation", op.span)
			}
			seen[op] = true
		}
		if b := op.branch; b != nil {
			if err := m.validateLongLocalOps(proc, b.then, nil, seen); err != nil {
				return err
			}
			if err := m.validateLongLocalOps(proc, b.otherwise, nil, seen); err != nil {
				return err
			}
		}
		if op.loop != nil {
			if err := m.validateLongLocalOps(proc, op.loop.body, nil, seen); err != nil {
				return err
			}
		}
		if op.doWhile != nil {
			if err := m.validateLongLocalOps(proc, op.doWhile.body, nil, seen); err != nil {
				return err
			}
		}
		if len(proofs) == 0 || proofs[0].index != i {
			if a := op.assignment; a != nil && a.target.id.role == boundLocalRole && a.value.typ == "Long" && boundLongResult(&a.value) {
				return unsupported("local result read has no source witness", op.span)
			}
			continue
		}
		p := &proofs[0]
		proofs = proofs[1:]
		if proc.span != p.procedure || proc.id != (boundID{p.header.Span, boundProcedureRole}) ||
			proc.result != (boundID{p.header.Span, boundResultRole}) || !slices.Equal(proc.parameters, p.parameters) ||
			op.span != p.span || !p.valid(m, op.assignment) {
			return unsupported("local arithmetic lacks checked Function result evidence", p.span)
		}
	}
	if len(proofs) != 0 {
		return unsupported("missing local arithmetic assignment", proofs[0].span)
	}
	return nil
}
