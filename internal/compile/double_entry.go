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
	if runtime && (doubleEntrySource(module) != nil || variantArrayDeclaration(module) != nil || variantSubtotalDeclaration(module) != nil) {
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

func checkDoubleEntryBody(r *Result, proc syntax.Item) {
	// checkProcedure has already reported conflicting formals.
	if !uniquePairFormalNames(proc) {
		return
	}
	if r.runtimeVariantSlice {
		if item := doubleIfSource(r.sourceModule, &proc); item != nil {
			checkDoubleIf(r, proc, item)
			return
		}
	}
	var body doubleBody
	var invalid *syntax.Item
	if r.runtimeVariantSlice {
		body = doubleResultBody(r.sourceModule, doubleEntrySource(r.sourceModule))
	}
	if !body.scope.resultReads {
		body, invalid = doubleBodySource(proc)
	}
	if invalid != nil {
		r.gapWithReason(diagnostic.Unsupported, "compile.unsupported", invalid.Span, "Expected leading Double locals and straight-line Double assignments")
		return
	}
	for i, stmt := range proc.Body[body.locals:] {
		raw := stmt
		stmt.Arithmetic = doubleAssignmentRHS(stmt)
		mode := doubleEntryOperand
		if body.scope.resultReads {
			mode = body.resultReadMode(raw)
		}
		before := len(r.ValueAssignments)
		checkArithmeticAssignment(r, proc, stmt, directStatementPosition{body.locals + i, i}, nil, mode, body.destination(raw.Name).declaration.id.role == boundLocalRole)
		if len(r.ValueAssignments) == before {
			return
		}
		if !body.assignment(raw, &r.ValueAssignments[before], nil) {
			r.ValueAssignments = r.ValueAssignments[:before]
			r.gapWithReason(diagnostic.Unsupported, "compile.unsupported", raw.Span, "Double assignment requires a proved destination and already stored local operands")
			return
		}
	}
	if !body.complete() {
		r.gapWithReason(diagnostic.Unsupported, "compile.unsupported", proc.Span, "Double locals require a store and a later read, and the function requires a result assignment")
	}
}

// The caller has established a closed runtime entry and unique formals.
func doubleFormal(proc syntax.Item, use syntax.Atom) (syntax.Item, bool) {
	start, _ := use.Span.Bounds()
	for _, formal := range proc.Parameters {
		_, end := formal.Span.Bounds()
		if strings.EqualFold(formal.Type.Text, "Double") && strings.EqualFold(formal.Name.Text, use.Text) &&
			formal.Name.Span.Source() == use.Span.Source() && end <= start {
			return formal, true
		}
	}
	return syntax.Item{}, false
}

func doubleResultRHS(proc, stmt syntax.Item) *syntax.Expression {
	if !strings.EqualFold(stmt.Name.Text, proc.Name.Text) {
		return nil
	}
	return doubleAssignmentRHS(stmt)
}

func doubleAssignmentRHS(stmt syntax.Item) *syntax.Expression {
	if !directScalarAssignment(stmt) ||
		!reflect.DeepEqual(stmt, syntax.Item{Kind: stmt.Kind, Grammar: stmt.Grammar, Span: stmt.Span,
			Name: stmt.Name, Value: stmt.Value, Arithmetic: stmt.Arithmetic, Expression: stmt.Expression}) {
		return nil
	}
	switch stmt.Kind {
	case syntax.ArithmeticAssignment:
		// The parser records a whole-RHS call as a ValueAssignment.
		if stmt.Expression == nil && stmt.Arithmetic != nil && stmt.Arithmetic.Kind != syntax.FunctionCallExpression {
			return stmt.Arithmetic
		}
	case syntax.ValueAssignment:
		if stmt.Arithmetic == nil && stmt.Expression != nil {
			return &syntax.Expression{Kind: syntax.FunctionCallExpression, Site: stmt.Value, Call: stmt.Expression}
		}
	case syntax.Assignment:
		if stmt.Expression == nil && stmt.Arithmetic == nil && syntax.IsPlainIdentifier(stmt.Value.Text) {
			return &syntax.Expression{Kind: syntax.NameExpression, Site: stmt.Value}
		}
	}
	return nil
}

func (s doubleSourceScope) matchesAssignment(stmt syntax.Item, dst typedResultDestination, fact *ValueAssignment, actual *boundAssignment) bool {
	raw := doubleAssignmentRHS(stmt)
	if raw == nil || raw.Site != stmt.Value || fact == nil || fact.expression == nil {
		return false
	}
	want := ValueAssignment{Span: stmt.Span, Target: stmt.Name, Declaration: dst.declaration.name, TargetType: dst.declaration.typ,
		Value: stmt.Value, SourceType: fact.SourceType, FunctionResult: dst.declaration.id.role == boundResultRole, expression: fact.expression}
	if *fact != want {
		return false
	}
	src := s.procedure.Span.Source()
	lo, hi := stmt.Span.Bounds()
	nameStart, afterName := stmt.Name.Span.Bounds()
	if stmt.Span.Source() != src || !longLocalToken(src, stmt.Name, lo, hi) ||
		!longLocalToken(src, stmt.Value, afterName, hi) {
		return false
	}
	start, end := stmt.Value.Span.Bounds()
	prefix := strings.TrimSpace(src.Text()[lo:nameStart])
	if (prefix != "" && !(stmt.Grammar == "let_statement" && strings.EqualFold(prefix, "Let"))) ||
		strings.TrimSpace(src.Text()[afterName:start]) != "=" || strings.TrimSpace(src.Text()[end:hi]) != "" {
		return false
	}
	var value *boundValue
	if actual != nil {
		target := boundLocation{id: dst.declaration.id, site: stmt.Name, typ: "Double"}
		if actual.integer != nil || actual.association == nil || *actual.association != want ||
			actual.target != target {
			return false
		}
		value = &actual.value
	}
	allowRound := !s.resultReads
	s.resultReads = s.resultReads && dst.declaration.id.role == boundResultRole
	typ := s.expressionType(raw, fact.expression, value, start, end, stmt.Expression != nil, allowRound)
	conversion := doubleLetConversion(raw, typ, dst.declaration.id.role, s.integerLocalStores)
	return conversion.to == "Double" && fact.SourceType == conversion.from &&
		(actual == nil || actual.conversion == conversion)
}

// doubleEntryPrecedence returns zero for operators outside the Double result
// profile. Multiplication binds tighter than either additive operator.
func doubleEntryPrecedence(operator string) int {
	switch operator {
	case "+", "-":
		return 1
	case "*":
		return 2
	default:
		return 0
	}
}

// Keep the existing Integer/Double promotion rule for the supported operators.
// Each operation has its own type, even inside a Double result.
func doubleEntryBinaryType(operator, left, right string) string {
	if doubleEntryPrecedence(operator) == 0 ||
		(left != "Integer" && left != "Double") || (right != "Integer" && right != "Double") {
		return ""
	}
	if left == "Double" || right == "Double" {
		return "Double"
	}
	return "Integer"
}

type doubleSourceScope struct {
	procedure          syntax.Item
	names              map[string]longLocalDeclaration
	flow               *doubleBodyFlow // Present only in the two-Double entry.
	integerLocalStores bool            // Straight-line body, including the result-read profile.
	resultReads        bool
}

func (s doubleSourceScope) declaration(site syntax.Atom) longLocalDeclaration {
	if s.names != nil {
		d := s.names[strings.ToLower(site.Text)]
		if strings.EqualFold(d.typ.Text, "Double") && (d.id.role == boundParameterRole || d.id.role == boundLocalRole) {
			if s.flow != nil && d.id.role == boundLocalRole {
				if !s.flow.stored[d.id] {
					return longLocalDeclaration{}
				}
				s.flow.read[d.id] = true
			}
			return d
		}
		return longLocalDeclaration{}
	}
	if formal, ok := doubleFormal(s.procedure, site); ok {
		return subtotalDeclaration(formal, boundParameterRole)
	}
	return longLocalDeclaration{}
}

// Derive each type and conversion from raw syntax in postorder. Every
// recursive edge must fit a strictly smaller source range, so checked or
// Bound cycles fail before conversion to Bound or lowering can follow them.
func (s doubleSourceScope) expressionType(r *syntax.Expression, c *checkedExpression, v *boundValue, start, end int, directCall, allowRound bool) string {
	return s.operandType(r, c, v, start, end, directCall, allowRound, false)
}

func (s doubleSourceScope) operandType(r *syntax.Expression, c *checkedExpression, v *boundValue, start, end int, directCall, allowRound, underBinary bool) string {
	src := s.procedure.Span.Source()
	if r == nil || c == nil || !longLocalToken(src, r.Site, start, end) ||
		r.Qualifier != (syntax.Atom{}) || r.Member != (syntax.Atom{}) ||
		c.kind != r.Kind || c.site != r.Site || c.operator != r.Operator ||
		c.result != (boundID{}) && !(s.resultReads && r.Kind == syntax.NameExpression) ||
		c.stringComparison != "" || c.operandType != "" || c.operand != nil ||
		c.call != nil || c.array != nil || c.arrayBound != nil {
		return ""
	}
	if v != nil && (v.site != r.Site || v.call != nil || v.unary != nil ||
		v.unarySpan.HasLocation() || v.array != nil || v.arrayBound || v.arrayBoundUpper || v.arrayBoundVariant ||
		(v.group != nil) != (r.Kind == syntax.GroupExpression) || (v.binary != nil) != (r.Kind == syntax.BinaryExpression)) {
		return ""
	}

	lo, hi := r.Site.Span.Bounds()
	if strings.TrimSpace(src.Text()[start:lo]) != "" || strings.TrimSpace(src.Text()[hi:end]) != "" {
		return ""
	}
	if r.Kind == syntax.FunctionCallExpression && allowRound {
		return s.roundType(r, c, v, directCall)
	}
	if !validDoubleRawOperand(r) || c.intrinsic != intrinsic.Invalid || c.arguments != nil ||
		v != nil && (v.intrinsic != intrinsic.Invalid || v.arguments != nil) {
		return ""
	}
	if s.resultReads && r.Kind == syntax.NameExpression && strings.EqualFold(r.Site.Text, s.procedure.Name.Text) {
		read := functionResultRead(r.Site, s.procedure.Name, s.procedure.Type, "Double")
		if underBinary && s.flow.result && syntax.IsPlainIdentifier(r.Site.Text) &&
			read.matchesCheckedLeaf(c) && (v == nil || read.matchesBoundLeaf(*v)) {
			return "Double"
		}
		return ""
	}
	if c.result != (boundID{}) {
		return ""
	}
	var typ string
	switch r.Kind {
	case syntax.NameExpression, syntax.NumberExpression:
		if c.left != nil || c.right != nil {
			return ""
		}
		if r.Kind == syntax.NameExpression {
			decl := s.declaration(r.Site)
			if decl.id == (boundID{}) {
				return ""
			}
			read := declaredRead{use: r.Site, declaration: decl, typ: "Double"}
			if !read.matchesCheckedName(c, boundID{}) || v != nil && !read.matchesBoundLeaf(*v) {
				return ""
			}
			return "Double"
		} else {
			if _, ok := smallInteger(r.Site.Text); !ok {
				return ""
			}
			typ = "Integer"
		}
	case syntax.GroupExpression:
		if c.right != nil {
			return ""
		}
		var child *boundValue
		if v != nil {
			child = v.group
		}
		typ = s.operandType(r.Left, c.left, child, lo+1, hi-1, false, allowRound, underBinary)
	case syntax.BinaryExpression:
		var left, right *boundValue
		if v != nil {
			if v.binary.operator != r.Operator || v.binary.stringComparison != "" {
				return ""
			}
			left, right = &v.binary.left, &v.binary.right
		}
		opStart, opEnd := r.Operator.Span.Bounds()
		leftType := s.operandType(r.Left, c.left, left, lo, opStart, false, allowRound, true)
		rightType := s.operandType(r.Right, c.right, right, opEnd, hi, false, allowRound, true)
		typ = doubleEntryBinaryType(r.Operator.Text, leftType, rightType)
		if v != nil && (v.binary.leftConversion != (letConversion{leftType, typ}) ||
			v.binary.rightConversion != (letConversion{rightType, typ})) {
			return ""
		}
	default:
		return ""
	}
	if c.typ != typ || c.declaration != (syntax.Atom{}) || v != nil && (v.typ != typ || v.declaration != (boundID{})) {
		return ""
	}
	return typ
}

// Check the node's allowed branches and both shrinking child ranges before
// following either edge. A group marks an explicit change in association.
func validDoubleRawOperand(e *syntax.Expression) bool {
	if e.Call != nil || e.ArrayIndices != nil || e.Qualifier != (syntax.Atom{}) || e.Member != (syntax.Atom{}) {
		return false
	}
	src := e.Site.Span.Source()
	lo, hi := e.Site.Span.Bounds()
	fits := func(child *syntax.Expression, start, end int) bool {
		return child != nil && longLocalToken(src, child.Site, start, end)
	}
	switch e.Kind {
	case syntax.NameExpression, syntax.NumberExpression:
		return e.Operator == (syntax.Atom{}) && e.Left == nil && e.Right == nil
	case syntax.GroupExpression:
		return e.Operator == (syntax.Atom{}) && e.Right == nil && hi-lo >= 3 &&
			src.Text()[lo] == '(' && src.Text()[hi-1] == ')' && fits(e.Left, lo+1, hi-1)
	case syntax.BinaryExpression:
		precedence := doubleEntryPrecedence(e.Operator.Text)
		start, end := e.Operator.Span.Bounds()
		if precedence == 0 || !longLocalToken(src, e.Operator, lo+1, hi-1) ||
			!fits(e.Left, lo, start) || !fits(e.Right, end, hi) {
			return false
		}
		// At the same precedence, only an ungrouped left child is valid.
		// An unsupported operator on the left is diagnosed at that child.
		left := doubleEntryPrecedence(e.Left.Operator.Text)
		return (e.Left.Kind != syntax.BinaryExpression || left == 0 || left >= precedence) &&
			(e.Right.Kind != syntax.BinaryExpression || doubleEntryPrecedence(e.Right.Operator.Text) > precedence)
	default:
		return false
	}
}

func (m *boundModule) validateDoubleEntry(proc *boundProcedure, isCallee bool) (bool, error) {
	ok, _, err := m.validateDoubleEntryWithReads(proc, isCallee)
	return ok, err
}

func (m *boundModule) validateDoubleEntryWithReads(proc *boundProcedure, isCallee bool) (bool, map[int]*boundAssignment, error) {
	reads, err := m.validateDoubleResultReads(proc, isCallee)
	if reads != nil || err != nil {
		return reads != nil, reads, err
	}
	ok, err := m.validateDoubleEntryWithoutReads(proc, isCallee)
	return ok, nil, err
}

func (m *boundModule) validateDoubleEntryWithoutReads(proc *boundProcedure, isCallee bool) (bool, error) {
	if m.doubleIfSnapshot.IsValid() || m.doubleIfSite.HasLocation() || m.original != nil &&
		(m.original.checks.doubleEntrySnapshot.IsValid() || m.original.checks.doubleIfSite.HasLocation()) {
		return m.validateDoubleIf(proc, isCallee)
	}
	var raw *syntax.Item
	if m.original != nil {
		raw = doubleEntrySource(m.original.module)
	}
	hasDouble := false
	for _, id := range proc.parameters {
		hasDouble = hasDouble || strings.EqualFold(m.symbols[id].typ.Text, "Double")
	}
	if raw == nil {
		// A mixed entry is verified by the independent Variant subtotal
		// validator before generic traversal of its Bound operations.
		if !hasDouble || m.hasVariantSubtotalSource() {
			return false, nil
		}
	}
	reject := unsupported("Double entry does not match its checked source", proc.span)
	if raw == nil || isCallee || !m.original.checks.runtimeVariantSlice || m.original.module.Source != m.source ||
		!uniquePairFormalNames(*raw) ||
		len(m.procedures) != 1 || proc.span != raw.Span || proc.id != (boundID{raw.Name.Span, boundProcedureRole}) ||
		proc.result != (boundID{raw.Name.Span, boundResultRole}) || len(proc.parameters) != len(raw.Parameters) {
		return false, reject
	}
	for i, formal := range raw.Parameters {
		if proc.parameters[i] != (boundID{formal.Name.Span, boundParameterRole}) {
			return false, reject
		}
	}
	body, invalid := doubleBodySource(*raw)
	if invalid != nil {
		return false, reject
	}
	facts := m.original.checks.ValueAssignments
	statements := raw.Body[body.locals:]
	if body.locals != 0 {
		original, originalProc, _ := originalDoubleIf(m.source)
		if originalProc == nil || proc != &m.procedures[0] || !m.coverage.complete() || len(m.byrefArguments) != 0 ||
			m.original.checks.sourceModule.Source != m.source ||
			!sameResultArithmeticEvidence(original, m.original.module) ||
			!sameResultArithmeticEvidence(original, m.original.checks.sourceModule) ||
			len(m.original.doubleLocalAssignments) != len(statements) {
			return false, reject
		}
	}
	if !body.matchesSymbols(m.original.module, m.symbols) || len(m.original.checks.Assignments) != 0 ||
		len(facts) != len(statements) || len(proc.operations) != len(statements) {
		return false, reject
	}
	for i, stmt := range statements {
		op := proc.operations[i]
		var live *ValueAssignment
		if body.locals != 0 {
			live = &m.original.doubleLocalAssignments[i]
		}
		if !body.matchesOperation(m, stmt, op, &facts[i], live) {
			return false, unsupported("Double assignment does not match its checked source", stmt.Span)
		}
	}
	if !body.complete() {
		return false, reject
	}
	return true, nil
}
