package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// A fixed witness in source evaluation order. The scalar declaration
// identity checks used by Long locals are independent of the value type.
type stringChainEvidence struct {
	index           int
	span, procedure source.Span
	target          syntax.Atom
	private         bool
	result, formal  longLocalDeclaration
	nodes           [5]stringChainNode
}

type stringChainNode struct {
	kind           syntax.ExpressionKind
	site, operator syntax.Atom
	decl           longLocalDeclaration
}

func possibleStringChain(raw *syntax.Expression, fact *checkedExpression, header syntax.Atom) bool {
	nested := raw != nil && raw.Left != nil && (raw.Left.Kind == syntax.BinaryExpression || raw.Left.Left != nil || raw.Left.Right != nil) ||
		checkedStringChainShape(fact)
	return nested && mayReadStringResult(raw, fact, header)
}

func checkedStringChainShape(fact *checkedExpression) bool {
	return fact != nil && fact.left != nil && (fact.left.kind == syntax.BinaryExpression || fact.left.left != nil || fact.left.right != nil)
}

// A Sub has no implicit result name. Check only explicit result IDs,
// within the same two levels as mayReadStringResult.
func stringChainHasResultID(e *checkedExpression, depth int) bool {
	return e != nil && (e.result != (boundID{}) || depth > 0 &&
		(stringChainHasResultID(e.left, depth-1) || stringChainHasResultID(e.right, depth-1)))
}

func plainChainNode(e *syntax.Expression) bool {
	return e != nil && e.Call == nil && len(e.ArrayIndices) == 0 && e.Member == (syntax.Atom{}) && e.Qualifier == (syntax.Atom{})
}

func chainBinary(src source.Snapshot, e *syntax.Expression) bool {
	if !plainChainNode(e) || e.Kind != syntax.BinaryExpression || e.Operator.Text != "&" || e.Left == nil || e.Right == nil {
		return false
	}
	start, end := e.Site.Span.Bounds()
	l, afterLeft := e.Left.Site.Span.Bounds()
	beforeRight, r := e.Right.Site.Span.Bounds()
	return l == start && r == end && longLocalToken(src, e.Site, start, end) &&
		longLocalToken(src, e.Operator, afterLeft, beforeRight)
}

func chainPeer(proc, item syntax.Item, name string) (longLocalDeclaration, bool) {
	d, ok := uniqueProcedureScalar(proc, item, name)
	src := proc.Span.Source()
	if !ok || !strings.EqualFold(d.Type.Text, "String") || d.Span.Source() != src {
		return longLocalDeclaration{}, false
	}
	binding, ok := bodyStringBinding(proc, item, name)
	if !ok || binding.Name != d.Name || binding.Type != d.Type {
		return longLocalDeclaration{}, false
	}
	start, end := d.Span.Bounds()
	_, afterName := d.Name.Span.Bounds()
	if !longLocalToken(src, d.Name, start, end) || !longLocalToken(src, d.Type, afterName, end) {
		return longLocalDeclaration{}, false
	}
	role := boundLocalRole
	if d.Name == proc.Parameters[0].Name {
		role = boundParameterRole
	} else {
		_, headerEnd := proc.Type.Span.Bounds()
		if start < headerEnd || d.PassingMode != syntax.UnknownPassingMode || d.Passing != (syntax.Atom{}) ||
			d.Optional != (syntax.Atom{}) || d.Value != (syntax.Atom{}) {
			return longLocalDeclaration{}, false
		}
		found := false
		for _, stmt := range proc.Body {
			if stmt.Span == item.Span {
				break
			}
			if stmt.Kind == syntax.Local && stmt.Span == d.Span && stmt.Name == d.Name && stmt.Type == d.Type {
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

// MS-VBAL 5.6.9.1: only the exact left-associated tree (a & b) & c.
// Require a direct assignment before propagating any result-read context.
func (r *Result) stringChainSource(proc, item syntax.Item) (stringChainEvidence, bool) {
	var p stringChainEvidence
	root := item.Arithmetic
	src := proc.Span.Source()
	if root == nil || root.Left == nil || root.Left.Kind != syntax.BinaryExpression || !proc.Span.HasLocation() ||
		!r.stringResultAssignment(proc, item) || !plainLongLocalTarget(item) || item.Span.Source() != src ||
		item.Condition != nil || item.Case != nil || item.For != nil || len(item.Arguments) != 0 ||
		!chainBinary(src, root) || !chainBinary(src, root.Left) {
		return p, false
	}
	direct := false
	for _, stmt := range proc.Body {
		if stmt.Span == item.Span {
			if direct || stmt.Kind != item.Kind || stmt.Name != item.Name || stmt.Value != item.Value ||
				stmt.Arithmetic != root || !plainLongLocalTarget(stmt) {
				return p, false
			}
			direct = true
		}
	}
	f := proc.Parameters[0]
	begin, end := proc.Span.Bounds()
	start, stop := item.Span.Bounds()
	from, to := f.Span.Bounds()
	_, afterTarget := item.Name.Span.Bounds()
	if !direct || stop > end || f.Kind != syntax.Local || !requiredScalarByVal(f) || f.Span.Source() != src ||
		!longLocalToken(src, proc.Name, begin, from) || !longLocalToken(src, proc.Type, to, start) ||
		!longLocalToken(src, item.Name, start, stop) || !longLocalToken(src, item.Value, afterTarget, stop) {
		return p, false
	}
	for _, token := range []syntax.Atom{f.Passing, f.Name, f.Type} {
		if !longLocalToken(src, token, from, to) {
			return p, false
		}
		_, from = token.Span.Bounds()
	}
	p.span, p.procedure, p.target, p.private = item.Span, proc.Span, item.Name, proc.Private
	p.result = longLocalDeclaration{boundID{proc.Name.Span, boundResultRole}, proc.Name, proc.Type, syntax.Atom{}}
	p.formal = longLocalDeclaration{boundID{f.Name.Span, boundParameterRole}, f.Name, f.Type, f.Passing}
	reads := 0
	for i, e := range []*syntax.Expression{root.Left.Left, root.Left.Right, root.Left, root.Right, root} {
		n := &p.nodes[i]
		n.kind, n.site, n.operator = e.Kind, e.Site, e.Operator
		if i == 2 || i == 4 {
			continue
		}
		if !plainChainNode(e) || e.Left != nil || e.Right != nil || e.Operator != (syntax.Atom{}) ||
			!longLocalToken(src, e.Site, afterTarget, stop) {
			return p, false
		}
		switch {
		case isStringResultName(e, proc.Name):
			reads++
			n.decl = p.result
		case e.Kind == syntax.StringExpression:
			if _, ok := decodeStringLiteral(e.Site.Text); !ok {
				return p, false
			}
		case e.Kind == syntax.NameExpression:
			d, ok := chainPeer(proc, item, e.Site.Text)
			if !ok {
				return p, false
			}
			n.decl = d
		default:
			return p, false
		}
	}
	return p, reads == 1
}

func (m *boundModule) bindStringChain(r *Result, module syntax.Module, proc, item syntax.Item, a *ValueAssignment, index int) (*boundAssignment, stringChainEvidence) {
	p, ok := r.stringChainSource(proc, item)
	if !ok || !uniqueStringResultMember(module, proc) {
		return nil, p
	}
	ctx, ok := m.resultContext(&proc, &item, a)
	if !ok || ctx.mode != stringResultRoot {
		return nil, p
	}
	ctx.mode = stringChainRoot
	value, ok := makeBoundOperand(a.expression, m.symbols, ctx)
	if !ok {
		return nil, p
	}
	p.index = index
	b := &boundAssignment{
		target: boundLocation{id: boundID{a.Declaration.Span, boundResultRole}, site: a.Target, typ: basicLocalType(a.TargetType.Text)},
		value:  value, association: a, conversion: letConversion{a.SourceType, basicLocalType(a.TargetType.Text)},
	}
	if !p.valid(m, b) {
		return nil, p
	}
	return b, p
}

func (p *stringChainEvidence) valid(m *boundModule, b *boundAssignment) bool {
	identity := letConversion{"String", "String"}
	if b == nil || b.integer != nil || b.association == nil || p.span.Source() != m.source ||
		b.target != (boundLocation{id: p.result.id, site: p.target, typ: "String"}) || b.conversion != identity {
		return false
	}
	a := b.association
	if a.Span != p.span || a.Target != p.target || a.Declaration != p.result.name || a.TargetType != p.result.typ ||
		a.Value != p.nodes[4].site || a.SourceType != "String" || !a.FunctionResult || a.arrayTarget != nil ||
		a.SourceDeclaration != (syntax.Atom{}) || a.Call != nil || a.longLiteral != nil {
		return false
	}
	header := p.result
	header.id.role = boundProcedureRole
	if !header.matches(m, header.id, p.private) || !p.result.matches(m, header.id, false) ||
		!p.formal.matches(m, header.id, false) || boundStorage(m.symbols, p.formal.name) != p.formal.id {
		return false
	}
	e, outer := a.expression, b.value.binary
	if e == nil || e.left == nil || outer == nil || outer.left.binary == nil {
		return false
	}
	inner := outer.left.binary
	facts := [5]*checkedExpression{e.left.left, e.left.right, e.left, e.right, e}
	values := [5]boundValue{inner.left, inner.right, outer.left, outer.right, b.value}
	for i, n := range p.nodes {
		f, v := facts[i], values[i]
		result := boundID{}
		if n.decl.id.role == boundResultRole {
			result = p.result.id
		} else if n.decl.id != (boundID{}) && (!n.decl.matches(m, header.id, false) || boundStorage(m.symbols, n.decl.name) != n.decl.id) {
			return false
		}
		if f == nil || f.kind != n.kind || f.site != n.site || f.operator != n.operator || f.typ != "String" ||
			f.result != result || f.declaration != n.decl.name || f.operandType != "" || f.stringComparison != "" ||
			f.operand != nil || f.call != nil || f.intrinsic != intrinsic.Invalid || len(f.arguments) != 0 || f.array != nil || f.arrayBound != nil ||
			v.site != n.site || v.typ != "String" || v.declaration != n.decl.id || v.group != nil || v.unary != nil ||
			v.unarySpan != (source.Span{}) || v.call != nil || v.intrinsic != intrinsic.Invalid || len(v.arguments) != 0 ||
			v.array != nil || v.arrayBound || v.arrayBoundUpper || v.arrayBoundVariant {
			return false
		}
		if n.kind == syntax.BinaryExpression {
			if v.binary == nil || v.binary.operator != n.operator || v.binary.stringComparison != "" ||
				v.binary.leftConversion != identity || v.binary.rightConversion != identity {
				return false
			}
		} else if f.left != nil || f.right != nil || v.binary != nil {
			return false
		}
	}
	return true
}

// A new declaration can leave every original ID intact. Check only names
// read by this chain, including the implicit result, before allocating slots.
func (p *stringChainEvidence) uniqueNames(m *boundModule, owner boundID) bool {
	for id, s := range m.symbols {
		if s.owner != owner || (id.role != boundLocalRole && id.role != boundParameterRole && id.role != boundResultRole) {
			continue
		}
		for i := range p.nodes {
			d := &p.nodes[i].decl
			if d.id != (boundID{}) && id != d.id && strings.EqualFold(s.name.Text, d.name.Text) {
				return false
			}
		}
	}
	return true
}

func stringChainOrigin(op *boundOperation, origins map[source.Span]source.Span) (source.Span, bool) {
	a := op.assignment
	if a == nil {
		return source.Span{}, false
	}
	sites := [5]source.Span{op.span, a.value.site.Span}
	f := a.association
	if f != nil {
		sites[2], sites[3] = f.Span, f.Value.Span
		if f.expression != nil {
			sites[4] = f.expression.site.Span
		}
	}
	for _, site := range sites {
		if original, ok := origins[site]; ok && site.HasLocation() {
			return original, true
		}
	}
	return source.Span{}, false
}

// A copied operation may lose its result load independently of the checked
// tree. Neither a surviving site nor a checked result read grants permission.
func unwitnessedStringChain(op *boundOperation, origins map[source.Span]source.Span, header *boundSymbol) (source.Span, bool) {
	if site, ok := stringChainOrigin(op, origins); ok {
		return site, true
	}
	a := op.assignment
	if a == nil {
		return source.Span{}, false
	}
	f := a.association
	b := a.value.binary
	nested := a.value.typ == "String" && b != nil && b.left.binary != nil
	if f != nil && f.SourceType == "String" && (nested || checkedStringChainShape(f.expression)) {
		if header.kind == syntax.Sub && stringChainHasResultID(f.expression, 2) {
			return op.span, true
		}
		if header.kind == syntax.Function && mayReadStringResult(nil, f.expression, header.name) {
			return op.span, true
		}
	}
	if nested {
		for _, leaf := range []*boundValue{&b.left.binary.left, &b.left.binary.right, &b.right} {
			if leaf.declaration.role == boundResultRole || header.kind == syntax.Function && strings.EqualFold(leaf.site.Text, header.name.Text) {
				return op.span, true
			}
		}
	}
	return source.Span{}, false
}

// Called after validateLongLocals has checked structural revisits. Proof
// indices refer to direct operations only, never to a branch or loop body.
func (m *boundModule) validateStringChains(proc *boundProcedure, wraps map[int]*boundAssignment) error {
	// Keep origin lookup independent of the consuming direct-index cursor,
	// including when a copy has been moved to another procedure.
	origins := make(map[source.Span]source.Span)
	for i := range m.procedures {
		chains := m.procedures[i].stringChains
		for j := range chains {
			p := &chains[j]
			origins[p.span], origins[p.nodes[4].site.Span] = p.span, p.span
		}
	}
	if m.original != nil {
		for span, proof := range m.original.stringResultWraps {
			origins[span], origins[proof.nodes[4].site.Span] = span, span
		}
	}
	header := m.symbols[proc.id]
	var walk func([]boundOperation, []stringChainEvidence, bool) error
	walk = func(ops []boundOperation, proofs []stringChainEvidence, direct bool) error {
		for i := range ops {
			op := &ops[i]
			if direct && wraps[i] != nil {
				expected := wraps[i]
				if (len(proofs) != 0 && proofs[0].index == i) ||
					*op != (boundOperation{span: expected.association.Span, assignment: op.assignment}) ||
					!reflect.DeepEqual(op.assignment, expected) {
					return unsupported("String wrapper lacks a matching direct operation", op.span)
				}
				delete(wraps, i)
				continue
			}
			if len(proofs) != 0 && proofs[0].index == i {
				p := &proofs[0]
				proofs = proofs[1:]
				if proc.span != p.procedure || proc.id != (boundID{p.result.name.Span, boundProcedureRole}) ||
					proc.result != p.result.id || len(proc.parameters) != 1 || proc.parameters[0] != p.formal.id ||
					*op != (boundOperation{span: p.span, assignment: op.assignment}) ||
					!p.valid(m, op.assignment) || !p.uniqueNames(m, proc.id) {
					return unsupported("String chain lacks checked Function result evidence", p.span)
				}
				continue
			}
			if site, ok := unwitnessedStringChain(op, origins, &header); ok {
				return unsupported("String chain has no direct source witness", site)
			}
			if b := op.branch; b != nil {
				if err := walk(b.then, nil, false); err != nil {
					return err
				}
				if err := walk(b.otherwise, nil, false); err != nil {
					return err
				}
			}
			if op.loop != nil {
				if err := walk(op.loop.body, nil, false); err != nil {
					return err
				}
			}
			if op.doWhile != nil {
				if err := walk(op.doWhile.body, nil, false); err != nil {
					return err
				}
			}
		}
		if len(proofs) != 0 {
			return unsupported("missing String chain assignment", proofs[0].span)
		}
		return nil
	}
	if err := walk(proc.operations, proc.stringChains, true); err != nil {
		return err
	}
	if len(wraps) != 0 {
		return unsupported("missing String wrapper operation", proc.span)
	}
	return nil
}
