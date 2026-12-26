package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Value-only source evidence for one result read into a different String local.
// Neither the checked expression nor the mutable Bound association owns it.
type stringLocalEvidence struct {
	procedure, statement  source.Span
	target                syntax.Atom
	private               bool
	sourceIndex, index    int
	result, formal, local longLocalDeclaration
	nodes                 [3]stringChainNode // left, right, root, in source order
}

func (r *Result) stringLocalSource(proc, item syntax.Item) (stringLocalEvidence, bool) {
	var p stringLocalEvidence
	root := item.Arithmetic
	if proc.Kind != syntax.Function || !scalarDeclaration(proc) || !resultLocationKnown(proc) ||
		!strings.EqualFold(proc.Type.Text, "String") || len(proc.Parameters) != 1 ||
		!requiredScalarByVal(proc.Parameters[0]) || !strings.EqualFold(proc.Parameters[0].Type.Text, "String") ||
		item.Kind != syntax.ArithmeticAssignment || !plainLongLocalTarget(item) ||
		strings.EqualFold(item.Name.Text, proc.Name.Text) || root == nil || root.Site != item.Value ||
		item.Condition != nil || item.Case != nil || item.For != nil || len(item.Arguments) != 0 {
		return p, false
	}
	key := strings.ToLower(proc.Name.Text)
	defs := r.moduleNames.procedures[key]
	if len(defs) != 1 || defs[0].Name != proc.Name || defs[0].Type != proc.Type || defs[0].Span != proc.Span ||
		defs[0].Kind != proc.Kind || defs[0].Private != proc.Private || len(r.moduleNames.variables[key]) != 0 {
		return p, false
	}
	for _, name := range r.unknownModuleNames {
		if strings.EqualFold(name.Text, proc.Name.Text) {
			return p, false
		}
	}
	src := proc.Span.Source()
	f := proc.Parameters[0]
	begin, end := proc.Span.Bounds()
	start, stop := item.Span.Bounds()
	from, to := f.Span.Bounds()
	_, afterTarget := item.Name.Span.Bounds()
	if !proc.Span.HasLocation() || item.Span.Source() != src || stop > end || f.Span.Source() != src ||
		!longLocalToken(src, proc.Name, begin, from) || !longLocalToken(src, proc.Type, to, start) ||
		!longLocalToken(src, item.Name, start, stop) || !longLocalToken(src, item.Value, afterTarget, stop) ||
		!chainBinary(src, root) {
		return p, false
	}
	for _, atom := range []syntax.Atom{f.Passing, f.Name, f.Type} {
		if !longLocalToken(src, atom, from, to) {
			return p, false
		}
		_, from = atom.Span.Bounds()
	}
	formal, ok := copyUniqueDeclaration(proc, f.Name.Text)
	if !ok || formal.Name != f.Name || formal.Type != f.Type || formal.Passing != f.Passing {
		return p, false
	}
	direct, ordinal := false, 0
	for i, stmt := range proc.Body {
		if stmt.Span == item.Span {
			if direct || !reflect.DeepEqual(stmt, item) {
				return p, false
			}
			direct, p.sourceIndex, p.index = true, i, ordinal
		}
		if stmt.Kind != syntax.Local {
			ordinal++
		}
	}
	local, ok := chainPeer(proc, item, item.Name.Text)
	if !direct || !ok || local.id.role != boundLocalRole {
		return p, false
	}
	p.procedure, p.statement, p.target, p.private = proc.Span, item.Span, item.Name, proc.Private
	p.result = longLocalDeclaration{boundID{proc.Name.Span, boundResultRole}, proc.Name, proc.Type, syntax.Atom{}}
	p.formal = longLocalDeclaration{boundID{f.Name.Span, boundParameterRole}, f.Name, f.Type, f.Passing}
	p.local = local
	reads := 0
	for i, e := range []*syntax.Expression{root.Left, root.Right, root} {
		n := &p.nodes[i]
		n.kind, n.site, n.operator = e.Kind, e.Site, e.Operator
		if i == 2 {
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

// Build a fresh checked tree from the fixed three source nodes. This is also
// the independent expected shape at the actual preparation boundary.
func (p stringLocalEvidence) assignment() ValueAssignment {
	var facts [3]*checkedExpression
	for i, n := range p.nodes {
		f := &checkedExpression{kind: n.kind, site: n.site, operator: n.operator, typ: "String", declaration: n.decl.name}
		if n.decl.id.role == boundResultRole {
			f.result = n.decl.id
		}
		facts[i] = f
	}
	facts[2].left, facts[2].right = facts[0], facts[1]
	return ValueAssignment{Span: p.statement, Target: p.target, Declaration: p.local.name, TargetType: p.local.typ,
		Value: p.nodes[2].site, SourceType: "String", expression: facts[2]}
}

func retainStringLocals(dst *boundSourceEvidence) {
	for _, proc := range dst.module.Items {
		for _, item := range proc.Body {
			p, ok := dst.checks.stringLocalSource(proc, item)
			if !ok || !uniqueStringResultMember(dst.module, proc) {
				continue
			}
			count := 0
			for _, a := range dst.checks.ValueAssignments {
				if a.Span == item.Span && reflect.DeepEqual(a, p.assignment()) {
					count++
				}
			}
			if count == 1 {
				if dst.stringLocals == nil {
					dst.stringLocals = make(map[source.Span]stringLocalEvidence)
				}
				dst.stringLocals[p.statement] = p
			}
		}
	}
}

func (m *boundModule) bindStringLocal(proc, item syntax.Item, a *ValueAssignment) *boundAssignment {
	if m.original == nil || m.original.module.Source != m.source || proc.Span.Source() != m.source {
		return nil
	}
	p, ok := m.original.checks.stringLocalSource(proc, item)
	retained, exists := m.original.stringLocals[item.Span]
	if !ok || !exists || p != retained || !uniqueStringResultMember(m.original.module, proc) ||
		a == nil || !reflect.DeepEqual(*a, p.assignment()) {
		return nil
	}
	owner := boundID{proc.Name.Span, boundProcedureRole}
	originalSymbols := boundSymbols(m.original.module)
	for _, d := range []longLocalDeclaration{p.result, p.formal, p.local, p.nodes[0].decl, p.nodes[1].decl} {
		if d.id == (boundID{}) {
			continue
		}
		if !d.matches(m, owner, false) || !reflect.DeepEqual(m.symbols[d.id], originalSymbols[d.id]) {
			return nil
		}
		if d.id.role != boundResultRole && boundStorage(m.symbols, d.name) != d.id {
			return nil
		}
	}
	header := p.result
	header.id = owner
	if !header.matches(m, owner, p.private) || !reflect.DeepEqual(m.symbols[owner], originalSymbols[owner]) {
		return nil
	}
	value, ok := makeBoundOperand(a.expression, m.symbols, resultContext{proc.Name, item.Arithmetic, stringResultRoot})
	if !ok {
		return nil
	}
	return &boundAssignment{target: boundLocation{id: p.local.id, site: p.target, typ: "String"},
		value: value, association: a, conversion: letConversion{"String", "String"}}
}

// Check direct source membership and ordinal again before slot allocation.
// The source-derived witness, checked copy and mutable Bound tree stay distinct.
func (m *boundModule) validateStringLocalPreparation(proc *boundProcedure) error {
	fail := func(site source.Span) error {
		return unsupported("String local result read lacks direct source, checked and Bound evidence", site)
	}
	if err := m.validateStringResultCopyPreparation(proc); err != nil {
		return err
	}
	proofs := make(map[source.Span]stringLocalEvidence)
	if m.original != nil {
		for _, raw := range m.original.module.Items {
			if (boundID{raw.Name.Span, boundProcedureRole}) != proc.id {
				continue
			}
			for _, item := range raw.Body {
				p, ok := m.original.checks.stringLocalSource(raw, item)
				if !ok {
					continue
				}
				if p.procedure != proc.span || p.result.id != proc.result || len(proc.parameters) != 1 ||
					proc.parameters[0] != p.formal.id || p.index >= len(proc.operations) {
					return fail(p.statement)
				}
				var checked *ValueAssignment
				for i := range m.original.checks.ValueAssignments {
					a := &m.original.checks.ValueAssignments[i]
					if a.Span == p.statement {
						if checked != nil {
							return fail(p.statement)
						}
						checked = a
					}
				}
				expected := m.bindStringLocal(raw, item, checked)
				op := proc.operations[p.index]
				if expected == nil || op != (boundOperation{span: p.statement, assignment: op.assignment}) ||
					!reflect.DeepEqual(op.assignment, expected) {
					return fail(p.statement)
				}
				proofs[p.statement] = p
			}
		}
	}
	var walk func([]boundOperation, bool) error
	walk = func(ops []boundOperation, direct bool) error {
		for index, op := range ops {
			if a := op.assignment; a != nil && a.target.id.role == boundLocalRole && a.target.typ == "String" &&
				(boundLongResult(&a.value) || a.association != nil && mayReadStringResult(nil, a.association.expression, m.symbols[proc.id].name)) {
				if m.original != nil {
					if p, ok := m.original.stringResultCopies[op.span]; ok && isBoundStringResultCopy(a, m.symbols[proc.id].name) &&
						p.operationIndex == index && p.statement == op.span {
						continue
					}
				}
				p, ok := proofs[op.span]
				if !ok || !direct || p.index != index {
					return fail(op.span)
				}
			}
			if b := op.branch; b != nil {
				if err := walk(b.then, false); err != nil {
					return err
				}
				if err := walk(b.otherwise, false); err != nil {
					return err
				}
			}
			if op.loop != nil {
				if err := walk(op.loop.body, false); err != nil {
					return err
				}
			}
			if op.doWhile != nil {
				if err := walk(op.doWhile.body, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(proc.operations, true)
}
