package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// stringResultWrapEvidence proves a direct local store of (&(literal, result)) & literal.
// Its five nodes are values in evaluation order, with no checked or Bound pointers.
type stringResultWrapEvidence struct {
	stringLocalDestination
	owner   boundID
	grammar string
	nodes   [5]stringChainNode
}

func (r *Result) stringResultWrapSource(proc, item syntax.Item) (stringResultWrapEvidence, bool) {
	var p stringResultWrapEvidence
	root := item.Arithmetic
	src := proc.Span.Source()
	if root == nil || root.Left == nil || root.Left.Kind != syntax.BinaryExpression ||
		(item.Grammar != "assignment_statement" && item.Grammar != "let_statement") ||
		!chainBinary(src, root) || !chainBinary(src, root.Left) {
		return p, false
	}
	dest, ok := r.stringLocalDestinationSource(proc, item)
	if !ok {
		return p, false
	}
	formal, ok := copyUniqueDeclaration(proc, proc.Parameters[0].Name.Text)
	if !ok || !reflect.DeepEqual(formal, proc.Parameters[0]) {
		return p, false
	}
	p.stringLocalDestination = dest
	p.owner = boundID{proc.Name.Span, boundProcedureRole}
	p.grammar = item.Grammar
	p.nodes = [5]stringChainNode{
		{kind: syntax.StringExpression, site: root.Left.Left.Site},
		{kind: syntax.NameExpression, site: root.Left.Right.Site, decl: p.result},
		{kind: syntax.BinaryExpression, site: root.Left.Site, operator: root.Left.Operator},
		{kind: syntax.StringExpression, site: root.Right.Site},
		{kind: syntax.BinaryExpression, site: root.Site, operator: root.Operator},
	}
	start, stop := item.Value.Span.Bounds()
	for _, e := range [3]*syntax.Expression{root.Left.Left, root.Left.Right, root.Right} {
		if !plainChainNode(e) || e.Left != nil || e.Right != nil || e.Operator != (syntax.Atom{}) ||
			!longLocalToken(src, e.Site, start, stop) {
			return p, false
		}
	}
	if !isStringResultName(root.Left.Right, proc.Name) {
		return p, false
	}
	for _, e := range [2]*syntax.Expression{root.Left.Left, root.Right} {
		if e.Kind != syntax.StringExpression {
			return p, false
		}
		if _, ok := decodeStringLiteral(e.Site.Text); !ok {
			return p, false
		}
	}
	return p, true
}

func (p stringResultWrapEvidence) assignment() ValueAssignment {
	var facts [5]*checkedExpression
	for i, node := range p.nodes {
		facts[i] = &checkedExpression{
			kind: node.kind, site: node.site, operator: node.operator,
			typ: "String", declaration: node.decl.name, result: node.decl.id,
		}
	}
	facts[2].left, facts[2].right = facts[0], facts[1]
	facts[4].left, facts[4].right = facts[2], facts[3]
	return ValueAssignment{
		Span: p.statement, Target: p.target, Value: p.nodes[4].site, Declaration: p.local.name,
		SourceType: "String", TargetType: p.local.typ, expression: facts[4],
	}
}

// A matching fact cannot witness a statement that has any second fact at its span.
func checkedStringAssignment(r *Result, span source.Span) *ValueAssignment {
	var found *ValueAssignment
	for i := range r.ValueAssignments {
		a := &r.ValueAssignments[i]
		if a.Span == span {
			if found != nil {
				return nil
			}
			found = a
		}
	}
	return found
}

func retainStringResultWraps(dst *boundSourceEvidence) {
	for _, proc := range dst.module.Items {
		for _, item := range proc.Body {
			p, ok := dst.checks.stringResultWrapSource(proc, item)
			if !ok || !uniqueStringResultMember(dst.module, proc) {
				continue
			}
			fact := checkedStringAssignment(&dst.checks, p.statement)
			if fact == nil || !reflect.DeepEqual(*fact, p.assignment()) {
				continue
			}
			if dst.stringResultWraps == nil {
				dst.stringResultWraps = make(map[source.Span]stringResultWrapEvidence)
			}
			dst.stringResultWraps[p.statement] = p
		}
	}
}

func (m *boundModule) bindStringResultWrap(proc, item syntax.Item, a *ValueAssignment) *boundAssignment {
	if m.original == nil || m.original.module.Source != m.source || proc.Span.Source() != m.source {
		return nil
	}
	p, ok := m.original.checks.stringResultWrapSource(proc, item)
	retained, exists := m.original.stringResultWraps[item.Span]
	if !ok || !exists || p != retained || !uniqueStringResultMember(m.original.module, proc) ||
		a == nil || !reflect.DeepEqual(*a, p.assignment()) {
		return nil
	}
	retainedFact := checkedStringAssignment(&m.original.checks, p.statement)
	if retainedFact == nil || !reflect.DeepEqual(*retainedFact, *a) {
		return nil
	}
	original := boundSymbols(m.original.module)
	header := p.result
	header.id = p.owner
	if !header.matches(m, p.owner, p.private) || !reflect.DeepEqual(m.symbols[p.owner], original[p.owner]) {
		return nil
	}
	decls := [3]longLocalDeclaration{p.result, p.formal, p.local}
	for _, d := range decls {
		if !d.matches(m, p.owner, false) || !reflect.DeepEqual(m.symbols[d.id], original[d.id]) ||
			d.id.role != boundResultRole && boundStorage(m.symbols, d.name) != d.id {
			return nil
		}
	}
	for id, symbol := range m.symbols {
		if symbol.owner != p.owner || (id.role != boundLocalRole && id.role != boundParameterRole && id.role != boundResultRole) {
			continue
		}
		for _, d := range decls {
			if id != d.id && strings.EqualFold(symbol.name.Text, d.name.Text) {
				return nil
			}
		}
	}
	value, ok := makeBoundOperand(a.expression, m.symbols, resultContext{proc.Name, item.Arithmetic, stringChainRoot})
	if !ok {
		return nil
	}
	return &boundAssignment{
		target: boundLocation{id: p.local.id, site: p.target, typ: "String"},
		value:  value, association: a, conversion: letConversion{"String", "String"},
	}
}
