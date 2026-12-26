package compile

import (
	"reflect"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// A result reference carries the original use and declaration, including the
// result role that distinguishes the storage from the procedure name.
type typedResultRead struct {
	use         syntax.Atom
	declaration longLocalDeclaration
	typ         string
}

func functionResultRead(use, name, typ syntax.Atom, canonicalType string) typedResultRead {
	return typedResultRead{
		use:         use,
		declaration: longLocalDeclaration{id: boundID{name.Span, boundResultRole}, name: name, typ: typ},
		typ:         canonicalType,
	}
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
