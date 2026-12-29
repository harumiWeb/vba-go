package compile

import (
	"reflect"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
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

// Both module and project checks use the same view before collecting names.
// Outside the single runtime entry, the old unsupported declaration still
// makes the module's declaration set incomplete.
func moduleSyntaxForCheck(module syntax.Module, runtime bool) syntax.Module {
	if runtime && (doubleEntrySource(module) != nil || variantArrayDeclaration(module) != nil) {
		return module
	}
	copied := false
	for i, item := range module.Items {
		if !hasDoubleFormals(item) && !hasScalarVariantFormal(item) {
			continue
		}
		if !copied {
			module.Items = slices.Clone(module.Items)
			copied = true
		}
		module.Items[i] = syntax.Item{Span: item.Span, Grammar: item.Grammar, Type: item.Type}
	}
	return module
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

func uniquePairFormalNames(proc syntax.Item) bool {
	first, second := proc.Parameters[0].Name.Text, proc.Parameters[1].Name.Text
	return !strings.EqualFold(first, second) && !strings.EqualFold(first, proc.Name.Text) &&
		!strings.EqualFold(second, proc.Name.Text)
}

func firstInvalidDoubleStatement(proc syntax.Item) *syntax.Item {
	for i, stmt := range proc.Body {
		if doubleResultRHS(proc, stmt) == nil {
			return &proc.Body[i]
		}
	}
	return nil
}

func checkDoubleEntryBody(r *Result, proc syntax.Item) {
	// checkProcedure has already reported duplicate or conflicting formals.
	if !uniquePairFormalNames(proc) {
		return
	}
	if invalid := firstInvalidDoubleStatement(proc); invalid != nil {
		r.gapWithReason(diagnostic.Unsupported, "compile.unsupported", invalid.Span, "Expected a Double Function result assignment")
		return
	}
	for i, stmt := range proc.Body {
		stmt.Arithmetic = doubleResultRHS(proc, stmt)
		checkArithmeticAssignment(r, proc, stmt, directStatementPosition{i, i}, nil, true)
	}
}

// The caller has established the closed body and unique formals. Raw source
// and the expression checker both resolve each read against only those two
// declarations, without scanning the body.
func doubleFormal(proc syntax.Item, use syntax.Atom) (syntax.Item, bool) {
	start, _ := use.Span.Bounds()
	for _, formal := range proc.Parameters {
		_, end := formal.Span.Bounds()
		if strings.EqualFold(formal.Name.Text, use.Text) && formal.Name.Span.Source() == use.Span.Source() && end <= start {
			return formal, true
		}
	}
	return syntax.Item{}, false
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
	return sourceDoubleExpressionType(proc, raw, fact.expression, value, start, end) == "Double"
}

// The runtime entry uses the Integer/Double portion of MS-VBAL 5.6.9.3
// for + and *. Each operation has its own type, even inside a Double result.
func doubleEntryBinaryType(operator, left, right string) string {
	if (operator != "+" && operator != "*") ||
		(left != "Integer" && left != "Double") || (right != "Integer" && right != "Double") {
		return ""
	}
	if left == "Double" || right == "Double" {
		return "Double"
	}
	return "Integer"
}

// Derive each type and conversion from raw syntax in postorder. Every
// recursive edge must fit a strictly smaller source range, so checked or
// Bound cycles fail before conversion to Bound or lowering can follow them.
func sourceDoubleExpressionType(proc syntax.Item, r *syntax.Expression, c *checkedExpression, v *boundValue, start, end int) string {
	src := proc.Span.Source()
	if r == nil || c == nil || !longLocalToken(src, r.Site, start, end) || r.Call != nil ||
		r.Qualifier != (syntax.Atom{}) || r.Member != (syntax.Atom{}) || r.ArrayIndices != nil ||
		c.kind != r.Kind || c.site != r.Site || c.operator != r.Operator ||
		c.result != (boundID{}) || c.stringComparison != "" || c.operandType != "" || c.operand != nil ||
		c.call != nil || c.intrinsic != intrinsic.Invalid || c.arguments != nil || c.array != nil || c.arrayBound != nil {
		return ""
	}
	if v != nil && (v.site != r.Site || v.call != nil || v.unary != nil ||
		v.unarySpan.HasLocation() || v.array != nil || v.intrinsic != intrinsic.Invalid ||
		v.arguments != nil || v.arrayBound || v.arrayBoundUpper || v.arrayBoundVariant ||
		(v.group != nil) != (r.Kind == syntax.GroupExpression) || (v.binary != nil) != (r.Kind == syntax.BinaryExpression)) {
		return ""
	}

	lo, hi := r.Site.Span.Bounds()
	var typ string
	var declaration syntax.Atom
	var id boundID
	switch r.Kind {
	case syntax.NameExpression, syntax.NumberExpression:
		if r.Operator != (syntax.Atom{}) || r.Left != nil || r.Right != nil || c.left != nil || c.right != nil {
			return ""
		}
		if r.Kind == syntax.NameExpression {
			formal, ok := doubleFormal(proc, r.Site)
			if !ok {
				return ""
			}
			declaration = formal.Name
			id = boundID{formal.Name.Span, boundParameterRole}
			typ = "Double"
		} else {
			if _, ok := smallInteger(r.Site.Text); !ok {
				return ""
			}
			// Bounds end at the surrounding operator, parenthesis or RHS.
			// Any immediate neighbor inside those bounds must separate tokens.
			text := src.Text()
			if (lo > start && !strings.ContainsRune(" \t\r\n", rune(text[lo-1]))) ||
				(hi < end && !strings.ContainsRune(" \t\r\n", rune(text[hi]))) {
				return ""
			}
			typ = "Integer"
		}
	case syntax.GroupExpression:
		if hi-lo < 3 || src.Text()[lo] != '(' || src.Text()[hi-1] != ')' || r.Operator != (syntax.Atom{}) ||
			r.Right != nil || c.right != nil {
			return ""
		}
		var child *boundValue
		if v != nil {
			child = v.group
		}
		typ = sourceDoubleExpressionType(proc, r.Left, c.left, child, lo+1, hi-1)
	case syntax.BinaryExpression:
		if !longLocalToken(src, r.Operator, lo, hi) {
			return ""
		}
		var left, right *boundValue
		if v != nil {
			if v.binary.operator != r.Operator || v.binary.stringComparison != "" {
				return ""
			}
			left, right = &v.binary.left, &v.binary.right
		}
		opStart, opEnd := r.Operator.Span.Bounds()
		leftType := sourceDoubleExpressionType(proc, r.Left, c.left, left, lo, opStart)
		rightType := sourceDoubleExpressionType(proc, r.Right, c.right, right, opEnd, hi)
		typ = doubleEntryBinaryType(r.Operator.Text, leftType, rightType)
		if v != nil && (v.binary.leftConversion != (letConversion{leftType, typ}) ||
			v.binary.rightConversion != (letConversion{rightType, typ})) {
			return ""
		}
	default:
		return ""
	}
	if c.typ != typ || c.declaration != declaration || v != nil && (v.typ != typ || v.declaration != id) {
		return ""
	}
	return typ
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
		!uniquePairFormalNames(*raw) || firstInvalidDoubleStatement(*raw) != nil ||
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
