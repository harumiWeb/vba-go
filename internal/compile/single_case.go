package compile

import (
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Keep source identity independent of the mutable symbol and operation
// tables. No CST nodes, guest values or additional runtime slots.
type caseEvidence struct {
	formal                       selectorFormal
	index                        int
	owner, local                 boundID
	procedure, span, declaration source.Span
	kind                         syntax.Kind
	private                      bool
	name, result, variable, typ  syntax.Atom
	clause                       syntax.StringCase
	otherwise, end               syntax.Atom
	yes, no                      []caseStatement
	rhs                          map[source.Span][]caseOperand
}

type caseStatement struct {
	span          source.Span
	target, value syntax.Atom
	kind          syntax.Kind
}

func caseScalarLocal(proc syntax.Item, name string) bool {
	for _, d := range proc.Body {
		if d.Kind == syntax.Local && strings.EqualFold(d.Name.Text, name) && !scalarDeclaration(d) {
			return false
		}
	}
	return true
}

// Reject known whole arrays before the ordinary Long lookup can publish
// their element type. Leave unresolved names to the normal diagnostics.
func caseScalarRHS(proc, item syntax.Item) bool {
	scalar := func(name string) bool {
		for _, d := range proc.Parameters {
			if strings.EqualFold(d.Name.Text, name) && !scalarDeclaration(d) {
				return false
			}
		}
		return caseScalarLocal(proc, name)
	}
	if item.Arithmetic == nil {
		return !syntax.IsPlainIdentifier(item.Value.Text) || scalar(item.Value.Text)
	}
	stack := []*syntax.Expression{item.Arithmetic}
	seen := make(map[*syntax.Expression]bool)
	for len(stack) != 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[e] || e.Kind == syntax.NameExpression && !scalar(e.Site.Text) {
			return false
		}
		seen[e] = true
		if e.Right != nil {
			stack = append(stack, e.Right)
		}
		if e.Left != nil {
			stack = append(stack, e.Left)
		}
	}
	return true
}

func caseSites(outer source.Span, atoms ...syntax.Atom) bool {
	src := outer.Source()
	if !src.IsValid() {
		return false
	}
	cursor, end := outer.Bounds()
	for _, a := range atoms {
		lo, hi := a.Span.Bounds()
		if a.Span.Source() != src || lo < cursor || hi <= lo || hi > end || src.Text()[lo:hi] != a.Text {
			return false
		}
		cursor = hi
	}
	return true
}

func caseStatements(items []syntax.Item, before, after source.Span) ([]caseStatement, bool) {
	_, cursor := before.Bounds()
	stop, _ := after.Bounds()
	out := make([]caseStatement, 0, len(items))
	for _, stmt := range items {
		start, end := stmt.Span.Bounds()
		if stmt.Span.Source() != before.Source() || start <= cursor || end >= stop ||
			!syntax.StructuredBodyStatement(stmt, syntax.SingleCase) || !caseSites(stmt.Span, stmt.Name, stmt.Value) {
			return nil, false
		}
		out = append(out, caseStatement{stmt.Span, stmt.Name, stmt.Value, stmt.Kind})
		cursor = end
	}
	return out, len(out) > 0
}

// Branch layout is independent of selector binding. Keep original body sites
// even when the selector cannot provide a checked condition.
func caseBodySource(proc, item syntax.Item) caseEvidence {
	p := caseEvidence{
		owner:     boundID{proc.Name.Span, boundProcedureRole},
		procedure: proc.Span, span: item.Span, kind: proc.Kind, private: proc.Private,
		name: proc.Name, result: proc.Type, otherwise: item.Else, end: item.End,
	}
	if item.Case != nil && caseSites(item.Span, item.Case.Header, item.Else, item.End) {
		p.clause = *item.Case
		p.yes, _ = caseStatements(item.Body, p.clause.Header.Span, p.otherwise.Span)
		p.no, _ = caseStatements(item.Alternative, p.otherwise.Span, p.end.Span)
	}
	return p
}

// Recheck the original declaration and statement at assembly. In particular
// distinguish a parameter from a preceding Dim even though both are Local.
func caseSource(proc, item syntax.Item) (caseEvidence, bool) {
	if item.Kind != syntax.SingleCase || syntax.UnverifiedScope(item) || item.Condition != nil ||
		(proc.Kind != syntax.Function && proc.Kind != syntax.Sub) || !caseSites(proc.Span, proc.Name) {
		return caseEvidence{}, false
	}
	c := *item.Case
	d, ok := uniqueProcedureScalar(proc, item, c.Selector.Text)
	if !ok || !strings.EqualFold(d.Type.Text, "String") ||
		!caseSites(d.Span, d.Name, d.Type) || !caseSites(proc.Span, proc.Name, d.Name, d.Type, c.Selector, item.End) ||
		!caseSites(item.Span, c.Selector, c.Header, item.Else, item.End) || !caseSites(c.Header.Span, c.Literal) {
		return caseEvidence{}, false
	}
	parameter := len(proc.Parameters) == 1 && proc.Parameters[0].Name == d.Name
	_, headerEnd := proc.Name.Span.Bounds()
	if parameter {
		if !selectorParameter(proc, d, item) {
			return caseEvidence{}, false
		}
	} else if d.PassingMode != syntax.UnknownPassingMode || d.Passing != (syntax.Atom{}) || d.Optional != (syntax.Atom{}) {
		return caseEvidence{}, false
	} else if proc.Kind == syntax.Function {
		if !caseSites(proc.Span, proc.Name, proc.Type, d.Name) {
			return caseEvidence{}, false
		}
		_, headerEnd = proc.Type.Span.Bounds()
	}
	declStart, declEnd := d.Span.Bounds()
	_, typeEnd := d.Type.Span.Bounds()
	start, end := item.Span.Bounds()
	selectorStart, _ := c.Selector.Span.Bounds()
	literalStart, literalEnd := c.Literal.Span.Bounds()
	caseStart, caseEnd := c.Header.Span.Bounds()
	_, endSelect := item.End.Span.Bounds()
	if declStart <= headerEnd || declEnd != typeEnd || declEnd >= start ||
		start >= selectorStart || end != endSelect || caseStart >= literalStart || literalEnd != caseEnd {
		return caseEvidence{}, false
	}
	found, direct := parameter, false
	for _, stmt := range proc.Body {
		if stmt.Kind == syntax.Label || stmt.Kind == syntax.GoTo {
			return caseEvidence{}, false
		}
		if stmt.Span == item.Span {
			if direct || !found || stmt.Kind != syntax.SingleCase || stmt.Case == nil || *stmt.Case != c {
				return caseEvidence{}, false
			}
			direct = true
		}
		if stmt.Kind == syntax.Local && stmt.Name == d.Name && stmt.Span == d.Span {
			found = true
		}
	}
	if !direct {
		return caseEvidence{}, false
	}
	p := caseBodySource(proc, item)
	p.local, p.declaration = boundID{d.Name.Span, boundLocalRole}, d.Span
	p.variable, p.typ = d.Name, d.Type
	if parameter {
		p.local.role = boundParameterRole
		p.formal = selectorFormal{
			owner: p.owner, id: p.local, ordinal: 0, procedure: proc.Span, declaration: d.Span,
			name: proc.Name, result: proc.Type, variable: d.Name, typ: d.Type, passing: d.Passing, mode: d.PassingMode,
			site: item.Span, clause: c, otherwise: item.Else, end: item.End,
		}
	}
	return p, len(p.yes) > 0 && len(p.no) > 0
}

// MS-VBAL Select Case [2551-2556]: one evaluation and one implicit
// equality. The real header is the expression site, never an "=" token.
func checkSingleCase(r *Result, proc, item syntax.Item) *caseEvidence {
	proof, ok := caseSource(proc, item)
	if !ok || !r.moduleNames.complete || !r.moduleNames.explicit {
		r.gapWithReason(diagnostic.Unverified, "compile.case-condition-unverified", item.Span, "Case requires default comparison and a supported scalar String local or entry parameter")
		return nil
	}
	c := proof.clause
	e := checkedExpression{kind: syntax.ComparisonExpression, site: c.Header}
	e.left = checkComparisonOperand(r, proc, item, &syntax.Expression{Kind: syntax.NameExpression, Site: c.Selector})
	e.right = checkComparisonOperand(r, proc, item, &syntax.Expression{Kind: syntax.StringExpression, Site: c.Literal})
	if !setStringComparison(&e, "=") || e.left.declaration != proof.variable {
		r.gap("compile.case-condition-unverified", c.Header.Span, "Case operands lack checked String equality")
		return nil
	}
	if proof.formal != (selectorFormal{}) {
		if r.selectorOrigins == nil {
			r.selectorOrigins = make(map[source.Span]selectorFormal)
		}
		r.selectorOrigins[item.Span] = proof.formal
	}
	r.conditions = append(r.conditions, checkedCondition{
		span: item.Span, value: e, conversion: &letConversion{"Boolean", "Boolean"}, singleCase: &proof,
	})
	return &proof
}

func (p caseEvidence) sameSource(q *caseEvidence) bool {
	return q != nil && p.formal == q.formal && p.owner == q.owner && p.local == q.local && p.procedure == q.procedure &&
		p.span == q.span && p.declaration == q.declaration && p.kind == q.kind && p.private == q.private && p.name == q.name &&
		p.result == q.result && p.variable == q.variable && p.typ == q.typ && p.clause == q.clause &&
		p.otherwise == q.otherwise && p.end == q.end && slices.Equal(p.yes, q.yes) && slices.Equal(p.no, q.no)
}

func (p *caseEvidence) ownsCase(proc, item syntax.Item) bool {
	return p != nil && item.Case != nil && p.owner == (boundID{proc.Name.Span, boundProcedureRole}) &&
		p.procedure == proc.Span && p.span == item.Span && p.clause == *item.Case &&
		p.otherwise == item.Else && p.end == item.End
}

func (p caseEvidence) symbolsMatch(m *boundModule) bool {
	owner, local := m.symbols[p.owner], m.symbols[p.local]
	_, declEnd := p.declaration.Bounds()
	start, _ := p.span.Bounds()
	if p.procedure.Source() != m.source || p.span.Source() != m.source ||
		p.declaration.Source() != m.source || declEnd >= start || !caseSites(p.declaration, p.variable, p.typ) ||
		p.owner != (boundID{p.name.Span, boundProcedureRole}) || !p.selectorSymbol(local) ||
		owner.id != p.owner || owner.owner != p.owner || owner.kind != p.kind || owner.private != p.private ||
		owner.name != p.name || owner.typ != p.result || local.id != p.local || local.owner != p.owner ||
		local.kind != syntax.Local || local.name != p.variable || local.typ != p.typ ||
		!strings.EqualFold(local.typ.Text, "String") || !strings.EqualFold(local.name.Text, p.clause.Selector.Text) ||
		local.dynamicArray || len(local.arrayDimensions) != 0 || local.arrayBounds != (syntax.Atom{}) ||
		local.paramArray != (syntax.Atom{}) || local.optional != (syntax.Atom{}) || local.defaultValue != (syntax.Atom{}) {
		return false
	}
	for id, s := range m.symbols {
		if id != p.local && s.owner == p.owner && (id.role == boundLocalRole || id.role == boundParameterRole || id.role == boundResultRole) &&
			strings.EqualFold(s.name.Text, p.variable.Text) {
			return false
		}
	}
	return true
}

func caseExpression(e *checkedExpression) bool {
	return e != nil && e.operator == (syntax.Atom{}) && e.result == (boundID{}) && e.operand == nil &&
		e.call == nil && e.intrinsic == intrinsic.Invalid && len(e.arguments) == 0 && e.array == nil && e.arrayBound == nil
}

func caseLeaf(e *checkedExpression, kind syntax.ExpressionKind, site, declaration syntax.Atom) bool {
	return caseExpression(e) && e.kind == kind && e.site == site && e.declaration == declaration &&
		e.typ == "String" && e.operandType == "" && e.stringComparison == "" && e.left == nil && e.right == nil
}

// One preorder entry per normalized operand. Retain only value evidence:
// the original atoms and declaration, plus the type selected by the checker.
// Neither checked nor bound expression pointers survive in this sequence.
type caseOperand struct {
	kind           syntax.ExpressionKind
	site, operator syntax.Atom
	typ            string
	id             boundID
	name, declared syntax.Atom
	declKind       syntax.Kind
}

func (o *caseOperand) identify(r *Result, proc, stmt syntax.Item, name syntax.Atom) bool {
	if !strings.EqualFold(name.Text, o.site.Text) || name.Span.Source() != proc.Span.Source() {
		return false
	}
	set := func(d syntax.Item, role boundRole) bool {
		o.id, o.name, o.declared, o.declKind = boundID{name.Span, role}, name, d.Type, d.Kind
		return scalarDeclaration(d) && strings.EqualFold(d.Type.Text, o.typ) && d.Type.Span.Source() == proc.Span.Source()
	}
	if proc.Kind == syntax.Function && proc.Name == name {
		return set(proc, boundResultRole)
	}
	for _, d := range proc.Parameters {
		if d.Name == name {
			return set(d, boundParameterRole)
		}
	}
	for _, d := range proc.Body {
		if d.Kind == syntax.Local && d.Name == name {
			return set(d, boundLocalRole)
		}
	}
	// Reuse the binder's module tier and require the exact declaration that
	// the checker selected. This evidence does not supply a runtime slot.
	d, ok := r.longBinding(proc, stmt, o.site.Text)
	return ok && d.Kind == syntax.ModuleVariable && d.Name == name && o.typ == "Long" &&
		caseSites(d.Span, d.Name, d.Type) && set(d, boundModuleVariableRole)
}

func (o caseOperand) matchesChecked(e *checkedExpression) bool {
	var result boundID
	if o.id.role == boundResultRole {
		result = o.id
	}
	return e != nil && e.kind == o.kind && e.site == o.site && e.operator == o.operator &&
		e.typ == o.typ && e.declaration == o.name && e.result == result && e.operandType == "" &&
		e.stringComparison == "" && e.call == nil && e.intrinsic == intrinsic.Invalid &&
		len(e.arguments) == 0 && e.array == nil && e.arrayBound == nil &&
		(e.left != nil) == (o.kind == syntax.GroupExpression || o.kind == syntax.BinaryExpression) &&
		(e.right != nil) == (o.kind == syntax.BinaryExpression) && (e.operand != nil) == (o.kind == syntax.UnaryExpression)
}

func caseOperands(r *Result, proc, stmt syntax.Item, f *ValueAssignment) []caseOperand {
	if f.Span != stmt.Span || f.Target != stmt.Name || f.Value != stmt.Value || f.Call != nil ||
		f.longLiteral != nil || f.arrayTarget != nil || f.SourceType == "" {
		return nil
	}
	if stmt.Kind == syntax.Assignment {
		if f.expression != nil {
			return nil
		}
		o := caseOperand{kind: stmt.LiteralKind, site: stmt.Value, typ: f.SourceType}
		if o.kind == 0 {
			o.kind = syntax.NumberExpression
			if syntax.IsPlainIdentifier(stmt.Value.Text) {
				o.kind = syntax.NameExpression
			}
		}
		if o.kind == syntax.NameExpression {
			if !o.identify(r, proc, stmt, f.SourceDeclaration) || o.id.role == boundResultRole {
				return nil
			}
		} else if f.SourceDeclaration != (syntax.Atom{}) {
			return nil
		}
		return []caseOperand{o}
	}
	if stmt.Kind != syntax.ArithmeticAssignment || stmt.Arithmetic == nil || stmt.Arithmetic.Site != stmt.Value ||
		f.expression == nil || f.expression.typ != f.SourceType || f.SourceDeclaration != (syntax.Atom{}) {
		return nil
	}
	type pair struct {
		raw *syntax.Expression
		e   *checkedExpression
	}
	stack := []pair{{stmt.Arithmetic, f.expression}}
	var out []caseOperand
	// Every admitted node owns at least one byte (leaf, operator or
	// parentheses). Bound the walk even if both trees have been damaged.
	for len(stack) != 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		raw, e := cur.raw, cur.e
		if len(out) >= len(stmt.Value.Text) || raw == nil || e == nil || raw.Call != nil ||
			len(raw.ArrayIndices) != 0 || raw.Qualifier != (syntax.Atom{}) || raw.Member != (syntax.Atom{}) {
			return nil
		}
		o := caseOperand{kind: raw.Kind, site: raw.Site, operator: raw.Operator, typ: e.typ}
		if raw.Kind == syntax.NameExpression && !o.identify(r, proc, stmt, e.declaration) {
			return nil
		}
		if !o.matchesChecked(e) || (raw.Left != nil) != (e.left != nil || e.operand != nil) ||
			(raw.Right != nil) != (e.right != nil) {
			return nil
		}
		switch raw.Kind {
		case syntax.BinaryExpression:
			stack = append(stack, pair{raw.Right, e.right}, pair{raw.Left, e.left})
		case syntax.GroupExpression:
			stack = append(stack, pair{raw.Left, e.left})
		case syntax.UnaryExpression:
			stack = append(stack, pair{raw.Left, e.operand})
		case syntax.NumberExpression, syntax.NameExpression, syntax.StringExpression, syntax.BooleanExpression, syntax.NullExpression:
		default:
			return nil
		}
		out = append(out, o)
	}
	return out
}

func (p *caseEvidence) recordOperands(r *Result, proc, item syntax.Item, facts []ValueAssignment) {
	values := make(map[source.Span]*ValueAssignment, len(facts))
	for i := range facts {
		values[facts[i].Span] = &facts[i]
	}
	p.rhs = make(map[source.Span][]caseOperand)
	for _, branch := range [][]syntax.Item{item.Body, item.Alternative} {
		for _, stmt := range branch {
			if f := values[stmt.Span]; f != nil {
				if parts := caseOperands(r, proc, stmt, f); len(parts) != 0 {
					p.rhs[stmt.Span] = parts
				}
			}
		}
	}
}

// Validate the finite witness before bindValue walks the checked expression.
// Filtering a statement never changes either shared index.
func (m *boundModule) caseOperandsMatch(r *Result, proc, stmt syntax.Item, f *ValueAssignment, original []caseOperand) bool {
	if f == nil {
		return len(original) == 0
	}
	parts := caseOperands(r, proc, stmt, f)
	if len(parts) == 0 || !slices.Equal(parts, original) {
		return false
	}
	for _, o := range parts {
		if o.id.role != boundModuleVariableRole {
			continue
		}
		s := m.symbols[o.id]
		if o.id.declaration.Source() != m.source || boundStorage(m.symbols, o.name) != o.id ||
			s.id != o.id || s.owner != (boundID{}) || s.kind != o.declKind || s.name != o.name ||
			s.typ != o.declared || s.dynamicArray || len(s.arrayDimensions) != 0 ||
			s.arrayBounds != (syntax.Atom{}) || s.paramArray != (syntax.Atom{}) {
			return false
		}
	}
	return true
}

func (m *boundModule) bindCase(proc, item syntax.Item, c checkedCondition, b *boundIf) (caseEvidence, bool) {
	p, ok := caseSource(proc, item)
	e := &c.value
	if !ok || c.span != p.span || !p.sameSource(c.singleCase) || !p.symbolsMatch(m) ||
		m.selectorOrigins[p.owner][p.span] != p.formal ||
		p.formal != (selectorFormal{}) && !p.matchesResult(m, boundID{proc.Name.Span, boundResultRole}) ||
		c.conversion == nil || *c.conversion != (letConversion{"Boolean", "Boolean"}) ||
		!caseExpression(e) || e.kind != syntax.ComparisonExpression || e.site != p.clause.Header ||
		e.declaration != (syntax.Atom{}) || e.stringComparison != "=" || e.typ != "Boolean" || e.operandType != "String" ||
		!caseLeaf(e.left, syntax.NameExpression, p.clause.Selector, p.variable) ||
		!caseLeaf(e.right, syntax.StringExpression, p.clause.Literal, syntax.Atom{}) {
		return caseEvidence{}, false
	}
	value, ok := makeBoundExpression(e, m.symbols)
	if !ok || !p.matchesCondition(value) {
		return caseEvidence{}, false
	}
	p.rhs = c.singleCase.rhs
	b.condition, b.conversion = value, c.conversion
	return p, true
}

func plainCaseValue(v boundValue) bool {
	return v.group == nil && v.unary == nil && v.array == nil && v.call == nil && v.intrinsic == intrinsic.Invalid &&
		len(v.arguments) == 0 && !v.arrayBound && !v.arrayBoundUpper && !v.arrayBoundVariant
}

func (p caseEvidence) matchesCondition(v boundValue) bool {
	b := v.binary
	identity := letConversion{"String", "String"}
	return plainCaseValue(v) && v.site == p.clause.Header && v.typ == "Boolean" && v.declaration == (boundID{}) &&
		b != nil && b.operator == (syntax.Atom{}) && b.stringComparison == "=" &&
		b.leftConversion == identity && b.rightConversion == identity &&
		plainCaseValue(b.left) && b.left.binary == nil && b.left.typ == "String" &&
		b.left.declaration == p.local && b.left.site == p.clause.Selector &&
		plainCaseValue(b.right) && b.right.binary == nil && b.right.typ == "String" &&
		b.right.declaration == (boundID{}) && b.right.site == p.clause.Literal
}

// Drive both mutable walks by the finite, independently assembled sequence.
// A cycle or an extra child cannot extend the walk.
func (p caseEvidence) matchesOperands(m *boundModule, site caseStatement, a *boundAssignment) bool {
	f := a.association
	parts := p.rhs[site.span]
	if f == nil || len(parts) == 0 || f.Call != nil || f.arrayTarget != nil || f.longLiteral != nil ||
		(f.expression != nil) != (site.kind == syntax.ArithmeticAssignment) {
		return false
	}
	if f.expression == nil {
		if f.SourceDeclaration != parts[0].name || len(parts) != 1 {
			return false
		}
	} else if f.SourceDeclaration != (syntax.Atom{}) {
		return false
	}
	type pair struct {
		e *checkedExpression
		v *boundValue
	}
	stack := []pair{{f.expression, &a.value}}
	for _, o := range parts {
		if len(stack) == 0 {
			return false
		}
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		e, v := cur.e, cur.v
		if site.kind == syntax.ArithmeticAssignment && !o.matchesChecked(e) {
			return false
		}
		if v == nil || v.site != o.site || v.typ != o.typ || v.declaration != o.id ||
			v.array != nil || v.call != nil || v.intrinsic != intrinsic.Invalid || len(v.arguments) != 0 ||
			v.arrayBound || v.arrayBoundUpper || v.arrayBoundVariant ||
			(v.binary != nil) != (o.kind == syntax.BinaryExpression) ||
			(v.group != nil) != (o.kind == syntax.GroupExpression) ||
			(v.unary != nil) != (o.kind == syntax.UnaryExpression) || v.unary == nil && v.unarySpan != (source.Span{}) {
			return false
		}
		if o.kind == syntax.NameExpression {
			// Module reads have static evidence, but this preparation slice
			// still requires procedure-owned scalar storage.
			if o.id.role == boundModuleVariableRole {
				return false
			}
			s, ok := m.symbols[o.id]
			if !ok || s.id != o.id || s.owner != p.owner || s.name != o.name || s.typ != o.declared ||
				s.kind != o.declKind || s.dynamicArray || len(s.arrayDimensions) != 0 ||
				s.arrayBounds != (syntax.Atom{}) || s.paramArray != (syntax.Atom{}) {
				return false
			}
		}
		switch o.kind {
		case syntax.BinaryExpression:
			b := v.binary
			if e == nil || b.operator != o.operator || b.stringComparison != "" ||
				b.leftConversion != (letConversion{b.left.typ, o.typ}) || b.rightConversion != (letConversion{b.right.typ, o.typ}) {
				return false
			}
			stack = append(stack, pair{e.right, &b.right}, pair{e.left, &b.left})
		case syntax.GroupExpression:
			if e == nil {
				return false
			}
			stack = append(stack, pair{e.left, v.group})
		case syntax.UnaryExpression:
			if e == nil || v.unarySpan != o.operator.Span {
				return false
			}
			stack = append(stack, pair{e.operand, v.unary})
		}
	}
	return len(stack) == 0
}

func (p caseEvidence) matchesBranch(m *boundModule, ops []boundOperation, sites []caseStatement) bool {
	if len(ops) == 0 || len(ops) != len(sites) {
		return false
	}
	for i, op := range ops {
		a, site := op.assignment, sites[i]
		if a == nil || op.span != site.span || a.target.site != site.target || a.value.site != site.value ||
			a.target.array != nil || a.target.id == (boundID{}) || op.branch != nil || op.call != nil ||
			op.loop != nil || op.doWhile != nil || op.jump != nil || op.exit != nil || op.label != nil || op.redim != nil {
			return false
		}
		if p.formal != (selectorFormal{}) && strings.EqualFold(site.target.Text, p.name.Text) &&
			a.target.id != (boundID{p.name.Span, boundResultRole}) {
			return false
		}
		if a.integer != nil {
			n, ok := smallInteger(site.value.Text)
			if !ok || a.integer.Integer != n || site.kind != syntax.Assignment || len(p.rhs[site.span]) != 0 ||
				!plainCaseValue(a.value) || a.conversion != (letConversion{}) ||
				a.value.binary != nil || a.value.declaration != (boundID{}) || a.value.unarySpan != (source.Span{}) ||
				a.association != nil || a.integer.Span != site.span || a.integer.Declaration.Span != a.target.id.declaration ||
				a.integer.Target != site.target || a.integer.Literal != site.value || a.value.typ != "Integer" || a.target.typ != "Long" {
				return false
			}
		} else if f := a.association; !p.matchesOperands(m, site, a) || f.Span != site.span || f.Target != site.target || f.Value != site.value ||
			f.Declaration.Span != a.target.id.declaration || f.FunctionResult != (a.target.id.role == boundResultRole) ||
			f.Declaration != m.symbols[a.target.id].name || f.TargetType != m.symbols[a.target.id].typ ||
			f.SourceType != a.value.typ || a.conversion != (letConversion{a.value.typ, a.target.typ}) {
			return false
		}
		s := m.symbols[a.target.id]
		if s.id != a.target.id || s.owner != p.owner || s.name.Span != s.id.declaration ||
			!strings.EqualFold(s.name.Text, site.target.Text) || !strings.EqualFold(s.typ.Text, a.target.typ) ||
			s.dynamicArray || len(s.arrayDimensions) != 0 || s.arrayBounds != (syntax.Atom{}) ||
			(s.id.role != boundLocalRole && s.id.role != boundParameterRole && s.id.role != boundResultRole) {
			return false
		}
	}
	return true
}

// The result slot and procedure share the original header token, but
// only the result role can supply the return value.
func (p caseEvidence) matchesResult(m *boundModule, result boundID) bool {
	if p.kind == syntax.Sub {
		return result == (boundID{})
	}
	want := boundID{p.name.Span, boundResultRole}
	s, ok := m.symbols[want]
	return p.kind == syntax.Function && caseSites(p.procedure, p.name, p.result) &&
		result == want && ok && s.id == want && s.owner == p.owner && s.kind == syntax.Function &&
		s.name == p.name && s.typ == p.result && !s.dynamicArray && len(s.arrayDimensions) == 0 &&
		s.arrayBounds == (syntax.Atom{}) && s.paramArray == (syntax.Atom{})
}

// Validate again before slot assignment, even when the module was complete
// at assembly. A lost branch or redirected load must not become an ordinary If.
func (m *boundModule) validateCases(proc *boundProcedure) error {
	if site := m.invalidSelectorOrigin(proc); site.HasLocation() {
		return unsupported("Select Case entry no longer matches its source", site)
	}
	// Losing the evidence list cannot turn a tokenless comparison into an
	// explicit If. Only direct procedure children can own this origin.
	count := 0
	for i, op := range proc.operations {
		if op.branch == nil || op.branch.condition.binary == nil {
			continue
		}
		b := op.branch.condition.binary
		if b.stringComparison != "" && b.operator == (syntax.Atom{}) {
			if count >= len(proc.cases) || proc.cases[count].index != i {
				return unsupported("Select Case source evidence is unavailable", op.span)
			}
			count++
		}
	}
	for _, p := range proc.cases {
		if p.index < 0 || p.index >= len(proc.operations) || proc.id != p.owner || proc.span != p.procedure || !p.symbolsMatch(m) {
			return unsupported("Select Case declaration evidence is unavailable", p.span)
		}
		if !p.matchesResult(m, proc.result) {
			return unsupported("Select Case result does not match the procedure header", p.name.Span)
		}
		op := proc.operations[p.index]
		b := op.branch
		if op.span != p.span || b == nil || op.assignment != nil || op.call != nil ||
			b.elseSite != p.otherwise || b.endSite != p.end || b.contextType != "Boolean" ||
			b.conversion == nil || *b.conversion != (letConversion{"Boolean", "Boolean"}) ||
			!p.matchesCondition(b.condition) || !p.matchesBranch(m, b.then, p.yes) || !p.matchesBranch(m, b.otherwise, p.no) {
			return unsupported("Select Case condition or branches are incomplete", p.span)
		}
	}
	return nil
}
