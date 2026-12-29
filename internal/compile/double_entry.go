package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func hasDoubleFormals(proc syntax.Item) bool {
	for _, formal := range proc.Parameters {
		if strings.EqualFold(formal.Type.Text, "Double") {
			return true
		}
	}
	return false
}

func doubleEntrySource(module syntax.Module) *syntax.Item {
	if len(module.Items) != 2 || module.Items[0].Kind != syntax.Explicit || !module.TokenInventoryComplete ||
		len(module.Recovery) != 0 || len(module.MissingLetExpressions) != 0 {
		return nil
	}
	proc := &module.Items[1]
	if proc.Kind != syntax.Function || proc.Private || len(proc.Parameters) != 2 ||
		!scalarDeclaration(*proc) || !strings.EqualFold(proc.Type.Text, "Double") {
		return nil
	}
	src := module.Source
	start, end := proc.Span.Bounds()
	nameStart, previous := proc.Name.Span.Bounds()
	typeStart, _ := proc.Type.Span.Bounds()
	if proc.Span.Source() != src || !longLocalToken(src, proc.Name, start, end) ||
		!longLocalToken(src, proc.Type, previous, end) ||
		!strings.EqualFold(strings.Join(strings.Fields(src.Text()[start:nameStart]), " "), "Public Function") {
		return nil
	}
	for _, formal := range proc.Parameters {
		lo, hi := formal.Span.Bounds()
		formalName, afterName := formal.Name.Span.Bounds()
		if formal.Kind != syntax.Local || !requiredScalarByVal(formal) || !strings.EqualFold(formal.Type.Text, "Double") ||
			formal.Span.Source() != src || lo < previous || hi > typeStart ||
			!longLocalToken(src, formal.Passing, lo, formalName) ||
			!longLocalToken(src, formal.Name, lo, hi) || !longLocalToken(src, formal.Type, afterName, hi) {
			return nil
		}
		previous = hi
	}
	return proc
}

func doubleFormal(proc syntax.Item, use syntax.Atom) (syntax.Item, bool) {
	// The Double entry has no local declarations. Still require unique
	// procedure binding here so a shadowed or duplicate name yields no read.
	if len(proc.Parameters) != 2 || !hasDoubleFormals(proc) {
		return syntax.Item{}, false
	}
	formal, ok := uniqueProcedureScalar(proc, syntax.Item{Span: use.Span}, use.Text)
	return formal, ok && strings.EqualFold(formal.Type.Text, "Double") && requiredScalarByVal(formal)
}

func doubleResultRHS(proc, stmt syntax.Item) *syntax.Expression {
	if !directScalarAssignment(stmt) || stmt.Expression != nil || !strings.EqualFold(stmt.Name.Text, proc.Name.Text) {
		return nil
	}
	switch stmt.Kind {
	case syntax.ArithmeticAssignment:
		return stmt.Arithmetic
	case syntax.Assignment:
		if stmt.LiteralKind == 0 && stmt.Arithmetic == nil && syntax.IsPlainIdentifier(stmt.Value.Text) {
			return &syntax.Expression{Kind: syntax.NameExpression, Site: stmt.Value}
		}
	}
	return nil
}

func matchesDoubleAssignment(proc, stmt syntax.Item, fact *ValueAssignment, actual *boundAssignment) bool {
	raw := doubleResultRHS(proc, stmt)
	if raw == nil || raw.Site != stmt.Value || fact == nil || fact.expression == nil {
		return false
	}
	want := ValueAssignment{Span: stmt.Span, Target: stmt.Name, Declaration: proc.Name, TargetType: proc.Type,
		Value: stmt.Value, SourceType: "Double", FunctionResult: true, expression: fact.expression}
	if *fact != want {
		return false
	}
	src := proc.Span.Source()
	lo, hi := stmt.Span.Bounds()
	_, afterName := stmt.Name.Span.Bounds()
	if stmt.Span.Source() != src || !longLocalToken(src, stmt.Name, lo, hi) ||
		!longLocalToken(src, stmt.Value, afterName, hi) {
		return false
	}
	var value *boundValue
	if actual != nil {
		target := boundLocation{id: boundID{proc.Name.Span, boundResultRole}, site: stmt.Name, typ: "Double"}
		if actual.integer != nil || actual.association == nil || *actual.association != want ||
			actual.target != target || actual.conversion != (letConversion{"Double", "Double"}) {
			return false
		}
		value = &actual.value
	}
	start, end := stmt.Value.Span.Bounds()
	return matchesDoubleExpression(proc, raw, fact.expression, value, start, end)
}

// Walk only edges justified by source, within disjoint operand ranges or
// strictly inside a pair of parentheses. Cycles and extra children fail here
// before operand conversion or the recursive lowering and call graph walks.
func matchesDoubleExpression(proc syntax.Item, raw *syntax.Expression, checked *checkedExpression, value *boundValue, start, end int) bool {
	type node struct {
		raw        *syntax.Expression
		checked    *checkedExpression
		actual     *boundValue
		start, end int
	}
	pending := []node{{raw, checked, value, start, end}}
	src := proc.Span.Source()
	for len(pending) != 0 {
		n := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		r, c, v := n.raw, n.checked, n.actual
		if r == nil || c == nil || !longLocalToken(src, r.Site, n.start, n.end) || r.Call != nil ||
			r.Qualifier != (syntax.Atom{}) || r.Member != (syntax.Atom{}) || r.ArrayIndices != nil ||
			c.kind != r.Kind || c.site != r.Site || c.operator != r.Operator || c.typ != "Double" ||
			c.result != (boundID{}) || c.stringComparison != "" || c.operandType != "" || c.operand != nil ||
			c.call != nil || c.intrinsic != intrinsic.Invalid || c.arguments != nil || c.array != nil || c.arrayBound != nil {
			return false
		}
		if v != nil && (v.site != r.Site || v.typ != "Double" || v.call != nil || v.unary != nil ||
			v.unarySpan.HasLocation() || v.array != nil || v.intrinsic != intrinsic.Invalid ||
			v.arguments != nil || v.arrayBound || v.arrayBoundUpper || v.arrayBoundVariant) {
			return false
		}
		lo, hi := r.Site.Span.Bounds()
		var declaration syntax.Atom
		var id boundID
		switch r.Kind {
		case syntax.NameExpression:
			formal, ok := doubleFormal(proc, r.Site)
			if !ok || r.Operator != (syntax.Atom{}) || r.Left != nil || r.Right != nil || c.left != nil || c.right != nil {
				return false
			}
			declaration = formal.Name
			id = boundID{formal.Name.Span, boundParameterRole}
		case syntax.GroupExpression:
			if hi-lo < 3 || src.Text()[lo] != '(' || src.Text()[hi-1] != ')' || r.Operator != (syntax.Atom{}) ||
				r.Right != nil || c.right != nil {
				return false
			}
			var child *boundValue
			if v != nil {
				if v.group == nil {
					return false
				}
				child = v.group
			}
			pending = append(pending, node{r.Left, c.left, child, lo + 1, hi - 1})
		case syntax.BinaryExpression:
			if (r.Operator.Text != "+" && r.Operator.Text != "*") || !longLocalToken(src, r.Operator, lo, hi) {
				return false
			}
			var left, right *boundValue
			if v != nil {
				b := v.binary
				identity := letConversion{"Double", "Double"}
				if b == nil || b.operator != r.Operator || b.stringComparison != "" ||
					b.leftConversion != identity || b.rightConversion != identity {
					return false
				}
				left, right = &b.left, &b.right
			}
			opStart, opEnd := r.Operator.Span.Bounds()
			pending = append(pending, node{r.Right, c.right, right, opEnd, hi}, node{r.Left, c.left, left, lo, opStart})
		default:
			return false
		}
		if c.declaration != declaration || v != nil && (v.declaration != id ||
			(v.group != nil) != (r.Kind == syntax.GroupExpression) || (v.binary != nil) != (r.Kind == syntax.BinaryExpression)) {
			return false
		}
	}
	return true
}

func (m *boundModule) validateDoubleEntry(proc *boundProcedure, isCallee bool) (bool, error) {
	var raw *syntax.Item
	if m.original != nil {
		raw = doubleEntrySource(m.original.module)
	}
	hasDouble := false
	for _, id := range proc.parameters {
		hasDouble = hasDouble || strings.EqualFold(m.symbols[id].typ.Text, "Double")
	}
	if raw == nil && !hasDouble {
		return false, nil
	}
	reject := unsupported("Double entry does not match its checked source", proc.span)
	if raw == nil || isCallee || !m.original.checks.runtimeVariantSlice || m.original.module.Source != m.source ||
		len(m.procedures) != 1 || proc.span != raw.Span || proc.id != (boundID{raw.Name.Span, boundProcedureRole}) ||
		proc.result != (boundID{raw.Name.Span, boundResultRole}) || len(proc.parameters) != len(raw.Parameters) {
		return false, reject
	}
	for i, formal := range raw.Parameters {
		if proc.parameters[i] != (boundID{formal.Name.Span, boundParameterRole}) {
			return false, reject
		}
	}
	// Source declaration order fixes the formal slots independently of the
	// actual symbols and operations. There is no other storage in this slice.
	symbolsMatch := len(m.symbols) == 2+len(raw.Parameters)
	visitBoundDeclarations(m.original.module, func(expected boundSymbol) {
		symbolsMatch = symbolsMatch && reflect.DeepEqual(m.symbols[expected.id], expected)
	})
	facts := m.original.checks.ValueAssignments
	if !symbolsMatch || len(facts) != len(raw.Body) || len(proc.operations) != len(raw.Body) {
		return false, reject
	}
	for i, stmt := range raw.Body {
		op := proc.operations[i]
		if op.assignment == nil || op != (boundOperation{span: stmt.Span, assignment: op.assignment}) ||
			!matchesDoubleAssignment(*raw, stmt, &facts[i], op.assignment) {
			return false, unsupported("Double result assignment does not match its checked source", stmt.Span)
		}
	}
	return true, nil
}
