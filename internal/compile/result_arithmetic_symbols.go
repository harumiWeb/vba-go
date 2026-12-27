package compile

import (
	"slices"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Only declarations named by selected checked facts are retained. Their
// values come from normalized declarations, independently of the live map.
func (e *resultArithmeticEvidence) retainDeclarations(module syntax.Module, project []syntax.Module) {
	if len(e.checked) == 0 {
		return
	}
	requests := make(map[source.Snapshot]map[source.Span]bool)
	retain := func(span source.Span) {
		if !span.HasLocation() {
			return
		}
		bySpan := requests[span.Source()]
		if bySpan == nil {
			bySpan = make(map[source.Span]bool)
			requests[span.Source()] = bySpan
		}
		bySpan[span] = true
	}
	for owner, facts := range e.checked {
		retain(owner.declaration)
		for _, f := range facts {
			visitArithmeticDeclarations(f.fact.expression, retain)
		}
	}
	e.declarations = make(map[boundID]boundSymbol)
	collect := func(module syntax.Module) {
		wanted := requests[module.Source]
		if len(wanted) == 0 {
			return
		}
		visitBoundDeclarations(module, func(symbol boundSymbol) {
			if wanted[symbol.id.declaration] {
				symbol.arrayDimensions = slices.Clone(symbol.arrayDimensions)
				e.declarations[symbol.id] = symbol
			}
		})
	}
	collect(module)
	for _, member := range project {
		if member.Source != module.Source {
			collect(member)
		}
	}
}

func visitArithmeticDeclarations(expr *checkedExpression, visit func(source.Span)) {
	if expr == nil {
		return
	}
	visit(expr.declaration.Span)
	visitArithmeticDeclarations(expr.left, visit)
	visitArithmeticDeclarations(expr.right, visit)
	visitArithmeticDeclarations(expr.operand, visit)
	if expr.array != nil {
		visit(expr.array.declaration.Span)
		visitArithmeticDeclarations(expr.array.index, visit)
	}
	if expr.arrayBound != nil {
		visit(expr.arrayBound.declaration.Span)
	}
	for _, arg := range expr.arguments {
		visitArithmeticDeclarations(arg, visit)
	}
	if call := expr.call; call != nil {
		visit(call.Declaration.Span)
		for _, formal := range call.parameters {
			visit(formal.Name.Span)
		}
		for _, arg := range call.Arguments {
			visit(arg.Declaration.Span)
			visitArithmeticDeclarations(arg.expression, visit)
		}
	}
}

type resultArithmeticSymbols struct {
	actual, original map[boundID]boundSymbol
}

func (s resultArithmeticSymbols) matches(id boundID) bool {
	original, found := s.original[id]
	actual, present := s.actual[id]
	return found && present && sameBoundSymbol(actual, original)
}

func (s resultArithmeticSymbols) storage(declaration syntax.Atom) boundID {
	id := boundStorage(s.original, declaration)
	if id == (boundID{}) || s.original[id].name != declaration || boundStorage(s.actual, declaration) != id || !s.matches(id) {
		return boundID{}
	}
	return id
}
