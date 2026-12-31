package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// A declared read keeps the original type token and storage role separate
// from the checked use and its canonical type.
type declaredRead struct {
	use         syntax.Atom
	declaration longLocalDeclaration
	owner       boundID
	typ         string
}

func (read declaredRead) bind(symbols map[boundID]boundSymbol, actual declaredRead) (boundValue, bool) {
	d := read.declaration
	src := d.name.Span.Source()
	start, end := actual.use.Span.Bounds()
	if actual != read || d.typ.Span.Source() != src || !longLocalToken(src, actual.use, start, end) ||
		!strings.EqualFold(actual.use.Text, d.name.Text) || !strings.EqualFold(d.typ.Text, actual.typ) ||
		!d.matchesSymbol(symbols, read.owner, false) {
		return boundValue{}, false
	}
	return boundValue{site: actual.use, typ: actual.typ, declaration: actual.declaration.id}, true
}

// Match the storage selected by the actual declaration atom. The source proof
// supplies the expected identity and establishes local declaration order.
func matchDeclaredStorage(symbols map[boundID]boundSymbol, owner *boundProcedure, proc *syntax.Item, selected syntax.Atom, expected longLocalDeclaration, formalIndex int) (boundSymbol, bool) {
	id := boundStorage(symbols, selected)
	if id != expected.id || selected != expected.name || !expected.matchesSymbol(symbols, owner.id, false) {
		return boundSymbol{}, false
	}
	symbol := symbols[id]
	switch id.role {
	case boundParameterRole:
		if formalIndex < 0 || formalIndex >= len(owner.parameters) || formalIndex >= len(proc.Parameters) ||
			owner.parameters[formalIndex] != id {
			return boundSymbol{}, false
		}
		formal := proc.Parameters[formalIndex]
		if formal.Kind != symbol.kind || formal.Name != selected || formal.Type != symbol.typ ||
			formal.Passing != symbol.passing || !requiredScalarByVal(formal) {
			return boundSymbol{}, false
		}
	case boundLocalRole:
		if symbol.passing != (syntax.Atom{}) {
			return boundSymbol{}, false
		}
	default:
		return boundSymbol{}, false
	}
	return symbol, true
}

func (read declaredRead) bindStorage(symbols map[boundID]boundSymbol, owner *boundProcedure, proc *syntax.Item, formalIndex int, use, selected syntax.Atom, typ string) (boundValue, bool) {
	symbol, ok := matchDeclaredStorage(symbols, owner, proc, selected, read.declaration, formalIndex)
	if !ok {
		return boundValue{}, false
	}
	return read.bind(symbols, declaredRead{
		use:         use,
		declaration: longLocalDeclaration{id: symbol.id, name: selected, typ: symbol.typ, passing: symbol.passing},
		owner:       symbol.owner,
		typ:         typ,
	})
}

// Result reads additionally require a complete checked NameExpression and
// the specific result ID, which cannot be looked up through ordinary storage.
type typedResultRead struct{ declaredRead }

func functionResultRead(use, name, typ syntax.Atom, canonicalType string) typedResultRead {
	return typedResultRead{declaredRead{
		use:         use,
		declaration: longLocalDeclaration{id: boundID{name.Span, boundResultRole}, name: name, typ: typ},
		owner:       boundID{name.Span, boundProcedureRole},
		typ:         canonicalType,
	}}
}

func (read typedResultRead) checkedLeaf() *checkedExpression {
	return &checkedExpression{kind: syntax.NameExpression, site: read.use,
		declaration: read.declaration.name, result: read.declaration.id, typ: read.typ}
}

type directStatementPosition struct {
	sourceIndex, ordinal int
}

func directStatementSite(proc, item syntax.Item) (directStatementPosition, bool) {
	var position directStatementPosition
	found, ordinal := false, 0
	for index, stmt := range proc.Body {
		if stmt.Span == item.Span {
			if found || !reflect.DeepEqual(stmt, item) {
				return directStatementPosition{}, false
			}
			position, found = directStatementPosition{index, ordinal}, true
		}
		if stmt.Kind != syntax.Local {
			ordinal++
		}
	}
	return position, found
}

func bareResultCopyProjection(span source.Span, target syntax.Atom, local longLocalDeclaration, read typedResultRead) ValueAssignment {
	return ValueAssignment{Span: span, Target: target, Declaration: local.name, TargetType: local.typ,
		Value: read.use, SourceDeclaration: read.declaration.name, SourceType: read.typ,
		expression: read.checkedLeaf(), longResultCopy: read.typ == "Long"}
}

// Atom and ID equality keep the original snapshot handle in the comparison.
func (read typedResultRead) matchesCheckedLeaf(actual *checkedExpression) bool {
	return read.declaredRead.matchesCheckedName(actual, read.declaration.id)
}

func (read declaredRead) matchesCheckedName(actual *checkedExpression, result boundID) bool {
	return actual != nil && actual.kind == syntax.NameExpression && actual.typ == read.typ &&
		actual.site == read.use && actual.declaration == read.declaration.name && actual.result == result &&
		actual.operator == (syntax.Atom{}) && actual.stringComparison == "" && actual.operandType == "" &&
		actual.left == nil && actual.right == nil && actual.operand == nil && actual.call == nil &&
		actual.intrinsic == intrinsic.Invalid && actual.arguments == nil && actual.array == nil && actual.arrayBound == nil
}

func (read declaredRead) matchesBoundLeaf(actual boundValue) bool {
	return actual.site == read.use && actual.declaration == read.declaration.id && actual.typ == read.typ &&
		actual.call == nil && actual.binary == nil && actual.group == nil && actual.unary == nil &&
		actual.unarySpan == (source.Span{}) && actual.array == nil && actual.intrinsic == intrinsic.Invalid &&
		actual.arguments == nil && !actual.arrayBound && !actual.arrayBoundUpper && !actual.arrayBoundVariant
}

func (read typedResultRead) matchesCopyAssignment(actual *ValueAssignment, projected ValueAssignment) bool {
	if actual == nil || !read.matchesCheckedLeaf(actual.expression) {
		return false
	}
	checked := *actual
	checked.expression, projected.expression = nil, nil
	return checked == projected
}

// Bind the checked use only after it agrees with the independently resolved
// result. A result ID is never looked up through ordinary local storage.
func (read typedResultRead) bind(symbols map[boundID]boundSymbol, actual *checkedExpression) (boundValue, bool) {
	if !read.matchesCheckedLeaf(actual) {
		return boundValue{}, false
	}
	symbol := symbols[actual.result]
	return read.declaredRead.bind(symbols, declaredRead{
		use:         actual.site,
		declaration: longLocalDeclaration{id: actual.result, name: actual.declaration, typ: symbol.typ, passing: symbol.passing},
		owner:       symbol.owner,
		typ:         actual.typ,
	})
}

type typedResultDestination struct {
	owner       boundID
	declaration longLocalDeclaration
	use         syntax.Atom
}

func (dst typedResultDestination) matchesLet(m *boundModule, actual *ValueAssignment, typ string) bool {
	return dst.matchesDeclaredLet(m.source, m.symbols, actual, typ)
}

func (dst typedResultDestination) matchesDeclaredLet(src source.Snapshot, symbols map[boundID]boundSymbol, actual *ValueAssignment, typ string) bool {
	return dst.matchesDeclaredDestination(src, symbols, actual) &&
		actual.SourceType == typ && strings.EqualFold(dst.declaration.typ.Text, typ)
}

func (dst typedResultDestination) matchesDeclaredDestination(src source.Snapshot, symbols map[boundID]boundSymbol, actual *ValueAssignment) bool {
	d := dst.declaration
	start, end := actual.Span.Bounds()
	return actual.Span.Source() == src && d.name.Span.Source() == src && d.typ.Span.Source() == src &&
		longLocalToken(src, dst.use, start, end) && strings.EqualFold(dst.use.Text, d.name.Text) &&
		d.matchesSymbol(symbols, dst.owner, false) && actual.Declaration == d.name && actual.Target == dst.use &&
		actual.TargetType == d.typ && actual.arrayTarget == nil &&
		actual.FunctionResult == (d.id.role == boundResultRole) &&
		(d.id.role == boundResultRole || d.id.role == boundLocalRole && boundStorage(symbols, d.name) == d.id)
}

func (dst typedResultDestination) bindLet(m *boundModule, actual *ValueAssignment, value boundValue) *boundAssignment {
	if !dst.matchesLet(m, actual, value.typ) {
		return nil
	}
	return &boundAssignment{
		target:      boundLocation{id: dst.declaration.id, site: dst.use, typ: value.typ},
		value:       value,
		association: actual,
		conversion:  letConversion{value.typ, value.typ},
	}
}
