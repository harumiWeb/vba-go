package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func retainedModuleDeclaration(item syntax.Item, src source.Snapshot) bool {
	return item.Kind == syntax.Unknown && item.Name.Text != "" && item.Type.Text != "" &&
		item.Span.Source() == src && item.Name.Span.Source() == src && item.Type.Span.Source() == src
}

// Select strict validation before trusting either operand kind or result ID.
func mayReadStringResult(raw *syntax.Expression, fact *checkedExpression, header syntax.Atom) bool {
	if raw != nil {
		for _, leaf := range []*syntax.Expression{raw.Left, raw.Right} {
			if leaf != nil && strings.EqualFold(leaf.Site.Text, header.Text) {
				return true
			}
		}
	}
	if fact != nil {
		for _, leaf := range []*checkedExpression{fact.left, fact.right} {
			if leaf != nil && (strings.EqualFold(leaf.site.Text, header.Text) || leaf.declaration == header || leaf.result != (boundID{})) {
				return true
			}
		}
	}
	return false
}

func isStringResultName(e *syntax.Expression, header syntax.Atom) bool {
	return e != nil && e.Kind == syntax.NameExpression && strings.EqualFold(e.Site.Text, header.Text)
}

// Prove the whole assignment before permitting either immediate leaf to read
// the current invocation's implicit String result variable.
func (r *Result) stringResultConcat(proc, item syntax.Item) (syntax.Item, bool) {
	root := item.Arithmetic
	if proc.Kind != syntax.Function || !strings.EqualFold(proc.Type.Text, "String") || proc.DynamicArrayDeclaration ||
		len(proc.ArrayDimensions) != 0 || proc.ArrayBounds != (syntax.Atom{}) || proc.ParamArray != (syntax.Atom{}) ||
		len(proc.Parameters) != 1 || !resultLocationKnown(proc) ||
		item.Kind != syntax.ArithmeticAssignment || !strings.EqualFold(item.Name.Text, proc.Name.Text) ||
		item.Qualifier != (syntax.Atom{}) || item.Member != (syntax.Atom{}) || len(item.Indices) != 0 ||
		item.ArrayAccessSpan.HasLocation() || item.Expression != nil || item.Comparison != nil ||
		root == nil || root.Kind != syntax.BinaryExpression || root.Operator.Text != "&" || root.Site != item.Value ||
		root.Call != nil || len(root.ArrayIndices) != 0 || root.Qualifier != (syntax.Atom{}) || root.Member != (syntax.Atom{}) {
		return syntax.Item{}, false
	}
	formal := proc.Parameters[0]
	if formal.PassingMode != syntax.ByVal || !strings.EqualFold(formal.Passing.Text, "ByVal") ||
		formal.Optional.Text != "" || formal.ParamArray.Text != "" || !scalarDeclaration(formal) ||
		!strings.EqualFold(formal.Type.Text, "String") {
		return syntax.Item{}, false
	}
	key := strings.ToLower(proc.Name.Text)
	defs := r.moduleNames.procedures[key]
	if len(defs) != 1 || defs[0].Name != proc.Name || defs[0].Type != proc.Type || defs[0].Span != proc.Span ||
		defs[0].Kind != syntax.Function || defs[0].Private != proc.Private || len(r.moduleNames.variables[key]) != 0 {
		return syntax.Item{}, false
	}
	for _, name := range r.unknownModuleNames {
		if name.Span.Source() == proc.Span.Source() && strings.EqualFold(name.Text, proc.Name.Text) {
			return syntax.Item{}, false
		}
	}
	for _, e := range []*syntax.Expression{root.Left, root.Right} {
		if e == nil || e.Left != nil || e.Right != nil || e.Call != nil || len(e.ArrayIndices) != 0 ||
			e.Qualifier != (syntax.Atom{}) || e.Member != (syntax.Atom{}) || e.Operator != (syntax.Atom{}) ||
			(e.Kind != syntax.NameExpression && e.Kind != syntax.StringExpression) {
			return syntax.Item{}, false
		}
	}
	if isStringResultName(root.Left, proc.Name) == isStringResultName(root.Right, proc.Name) {
		return syntax.Item{}, false
	}
	// Check source identity and ordering without reparsing source text.
	src := proc.Span.Source()
	if !proc.Span.HasLocation() || item.Span.Source() != src {
		return syntax.Item{}, false
	}
	start, end := proc.Span.Bounds()
	stmt, stop := item.Span.Bounds()
	from, to := root.Site.Span.Bounds()
	left, _ := root.Left.Site.Span.Bounds()
	_, right := root.Right.Site.Span.Bounds()
	if start > stmt || stop > end || from != left || to != right || to > stop || root.Site.Span.Source() != src {
		return syntax.Item{}, false
	}
	for _, atom := range []syntax.Atom{proc.Name, formal.Passing, formal.Name, formal.Type, proc.Type, item.Name, root.Left.Site, root.Operator, root.Right.Site} {
		lo, hi := atom.Span.Bounds()
		if atom.Span.Source() != src || lo < start || hi <= lo || hi > end || src.Text()[lo:hi] != atom.Text {
			return syntax.Item{}, false
		}
		start = hi
	}
	_, headerEnd := proc.Type.Span.Bounds()
	target, _ := item.Name.Span.Bounds()
	if headerEnd > stmt || target < stmt || src.Text()[from:to] != root.Site.Text {
		return syntax.Item{}, false
	}
	other := root.Right
	if isStringResultName(other, proc.Name) {
		other = root.Left
	}
	if other.Kind == syntax.StringExpression {
		_, ok := decodeStringLiteral(other.Site.Text)
		return syntax.Item{}, ok
	}
	unique, ok := uniqueProcedureScalar(proc, item, other.Site.Text)
	if !ok {
		return syntax.Item{}, false
	}
	d, ok := bodyStringBinding(proc, item, other.Site.Text)
	return d, ok && d.Name == unique.Name && d.Type == unique.Type && scalarDeclaration(d) && d.Type.Span.Source() == src
}

func (m *boundModule) validStringConcat(r *Result, module syntax.Module, proc, item syntax.Item, e *checkedExpression) bool {
	d, ok := r.stringResultConcat(proc, item)
	owner := boundID{proc.Name.Span, boundProcedureRole}
	if !ok || m.symbols[owner].private != proc.Private || e.left == nil || e.right == nil {
		return false
	}
	count := 0
	for _, member := range module.Items {
		switch member.Kind {
		case syntax.Unknown:
			if retainedModuleDeclaration(member, module.Source) && strings.EqualFold(member.Name.Text, proc.Name.Text) {
				return false
			}
		case syntax.Function, syntax.Sub, syntax.ModuleVariable:
			if strings.EqualFold(member.Name.Text, proc.Name.Text) {
				count++
			}
		}
	}
	if count != 1 {
		return false
	}
	other := e.right
	if isStringResultName(item.Arithmetic.Right, proc.Name) {
		other = e.left
	}
	if other.declaration != d.Name || other.result != (boundID{}) {
		return false
	}
	if d.Name == (syntax.Atom{}) {
		return other.kind == syntax.StringExpression
	}
	role := boundLocalRole
	if d.Name == proc.Parameters[0].Name {
		role = boundParameterRole
	}
	id := boundID{d.Name.Span, role}
	s, found := m.symbols[id]
	return found && boundStorage(m.symbols, d.Name) == id && s.id == id && s.owner == owner &&
		s.name == d.Name && s.typ == d.Type && s.kind == d.Kind && s.passingMode == d.PassingMode &&
		s.passing == d.Passing && !s.dynamicArray && len(s.arrayDimensions) == 0 && s.arrayBounds.Text == "" && s.paramArray.Text == ""
}
