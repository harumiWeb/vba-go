package compile

import (
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Keep only value copies of the source evidence. The two checked Call
// records can share slices with one another and the normalized signature.
type mixedOrigin struct {
	statement, caller, callee  source.Span
	bodyIndex                  int
	formalSites                [2]source.Span
	destinationSite            source.Span
	target, value, member      syntax.Atom
	owner, helper, destination longLocalDeclaration
	private                    bool
	parameters                 [3]boundID
	formals                    [2]longLocalDeclaration
	actuals                    [2]mixedActual
	literalFamily              bool
	candidate                  syntax.NamedStringCandidate
}

type mixedActual struct {
	label, value syntax.Atom
	decl         longLocalDeclaration
	site         source.Span
	kind         syntax.ExpressionKind
	decoded      string // Immutable decoded value; a literal never has a declaration.
}

type mixedProof struct {
	origin mixedOrigin
	index  int
	listed *Call // Original inventory entry, independent of the assignment copy.
}

func hasMixedLabel(call syntax.Item) bool {
	return slices.ContainsFunc(call.Arguments, func(a syntax.Argument) bool { return a.Label != (syntax.Atom{}) })
}

func rawMixedNamed(d moduleDeclarations, item syntax.Item) bool {
	c := item.Expression
	if c == nil {
		return false
	}
	view, candidate := mixedLiteralCall(d, *c)
	if !hasMixedLabel(view) && candidate.Count == 0 {
		return false
	}
	defs := d.procedures[strings.ToLower(c.Name.Text)]
	return len(defs) == 1 && privateStringLongFunctionSignature(defs[0])
}

// Keep the inventory reachable even if a procedure loses its proof slice.
// A positional copy must not hide a named record at the same source site.
func (m *boundModule) indexMixedCalls(r *Result) {
	for i := range r.Calls {
		f := &r.Calls[i]
		if !f.mixedStatement.HasLocation() && !mixedSignature(f) {
			continue
		}
		if m.mixedCalls == nil {
			m.mixedCalls = make(map[source.Span]*Call)
			m.mixedSites = make(map[source.Span]source.Span)
		}
		if m.mixedCalls[f.Span] == nil || markedMixedFact(f) {
			m.mixedCalls[f.Span] = f
		}
		if f.mixedStatement.HasLocation() {
			m.mixedSites[f.mixedStatement] = f.Span
		} else if f.ArgumentsChecked && markedMixedFact(f) {
			// Damaged inventory only. Even the RHS may have been replaced.
			// Containment can prevent fallback, never establish a binding.
			start, end := f.Span.Bounds()
			for _, a := range r.ValueAssignments {
				from, to := a.Span.Bounds()
				if a.Span.Source() == f.Span.Source() && from <= start && end <= to {
					m.mixedSites[a.Span] = f.Span
				}
			}
		}
	}
}

func (m *boundModule) mixedAssignmentMarked(stmt, rhs source.Span, a *ValueAssignment) bool {
	if _, named := m.mixedSites[stmt]; named || markedMixedFact(m.mixedCalls[rhs]) {
		return true
	}
	return a != nil && (markedMixedFact(m.mixedCalls[a.Value.Span]) || markedMixedFact(a.Call) ||
		a.expression != nil && markedMixedFact(a.expression.call))
}

func firstMixedStatement(origins map[source.Span]mixedOrigin) source.Span {
	var first source.Span
	for site := range origins {
		if !first.HasLocation() {
			first = site
			continue
		}
		start, _ := site.Bounds()
		previous, _ := first.Bounds()
		if start < previous {
			first = site
		}
	}
	return first
}

func mixedDeclaration(d syntax.Item, role boundRole) longLocalDeclaration {
	return longLocalDeclaration{boundID{d.Name.Span, role}, d.Name, d.Type, d.Passing}
}

func mixedParameter(proc, d syntax.Item) bool {
	start, end := d.Span.Bounds()
	_, afterName := proc.Name.Span.Bounds()
	beforeType, _ := proc.Type.Span.Bounds()
	return d.Kind == syntax.Local && requiredScalarByVal(d) && d.Span.Source() == proc.Span.Source() &&
		start >= afterName && end <= beforeType && caseSites(d.Span, d.Passing, d.Name, d.Type)
}

func mixedScalar(proc, stmt syntax.Item, use syntax.Atom) (longLocalDeclaration, source.Span, bool) {
	// Boolean establishes a known name for association diagnostics only.
	// The mapped formal still requires an exact String or Long afterwards.
	d, ok := uniqueProcedureScalar(proc, stmt, use.Text)
	if !ok || d.Span.Source() != proc.Span.Source() || !caseSites(d.Span, d.Name, d.Type) ||
		!strings.EqualFold(d.Type.Text, "String") && !strings.EqualFold(d.Type.Text, "Long") && !strings.EqualFold(d.Type.Text, "Boolean") {
		return longLocalDeclaration{}, source.Span{}, false
	}
	for _, param := range proc.Parameters {
		if param.Name == d.Name {
			return mixedDeclaration(d, boundParameterRole), d.Span, mixedParameter(proc, d)
		}
	}
	_, header := proc.Type.Span.Bounds()
	start, _ := d.Span.Bounds()
	for _, item := range proc.Body {
		if item.Span == stmt.Span {
			break
		}
		if item.Kind == syntax.Local && item.Span == d.Span && item.Name == d.Name {
			_, end := d.Span.Bounds()
			before, _ := stmt.Span.Bounds()
			return mixedDeclaration(d, boundLocalRole), d.Span, start > header && end <= before && d.Passing == (syntax.Atom{}) &&
				d.PassingMode == syntax.UnknownPassingMode && d.Optional == (syntax.Atom{}) && d.Value == (syntax.Atom{})
		}
	}
	return longLocalDeclaration{}, source.Span{}, false
}

// Called before association and again from the original direct statement
// at assembly. No positional type or argument count test belongs here.
func mixedNamedSource(d moduleDeclarations, proc, call syntax.Item) *mixedOrigin {
	originalCall := call
	call, candidate := mixedLiteralCall(d, call)
	literalFamily := mixedLiteralFamily(d, call)
	src := proc.Span.Source()
	key, owner := strings.ToLower(call.Name.Text), strings.ToLower(proc.Name.Text)
	if !proc.Span.HasLocation() || !d.complete || !d.explicit || len(d.procedures[key]) != 1 || len(d.variables[key]) != 0 ||
		len(d.procedures[owner]) != 1 || len(d.variables[owner]) != 0 || d.procedures[owner][0].Span != proc.Span ||
		proc.Kind != syntax.Function || !scalarDeclaration(proc) || !resultLocationKnown(proc) ||
		call.Kind != syntax.SimpleValueCall || !call.ArgumentsKnown || call.Qualifier != (syntax.Atom{}) ||
		(!hasMixedLabel(call) && !literalFamily) || !caseSites(call.Span, call.Name) || call.Span.Source() != src {
		return nil
	}
	helper := d.procedures[key][0]
	if !privateStringLongFunctionSignature(helper) || !resultLocationKnown(helper) ||
		helper.Span.Source() != src || helper.Name == proc.Name || !strings.EqualFold(helper.Name.Text, call.Name.Text) {
		return nil
	}
	p := &mixedOrigin{caller: proc.Span, callee: helper.Span, member: call.Name, private: proc.Private,
		owner: mixedDeclaration(proc, boundProcedureRole), helper: mixedDeclaration(helper, boundProcedureRole),
		literalFamily: literalFamily, candidate: candidate}
	if len(proc.Parameters) > len(p.parameters) {
		return nil
	}
	for i, param := range proc.Parameters {
		if strings.EqualFold(param.Name.Text, call.Name.Text) {
			return nil
		}
		p.parameters[i] = boundID{param.Name.Span, boundParameterRole}
	}
	first, second := helper.Parameters[0], helper.Parameters[1]
	if !caseSites(helper.Span, helper.Name, first.Passing, first.Name, first.Type, second.Passing, second.Name, second.Type, helper.Type) {
		return nil
	}
	for i, param := range helper.Parameters {
		unique, ok := uniqueProcedureScalar(helper, syntax.Item{Span: helper.Type.Span}, param.Name.Text)
		if !ok || unique.Name != param.Name || !mixedParameter(helper, param) {
			return nil
		}
		p.formalSites[i] = param.Span
		p.formals[i] = mixedDeclaration(param, boundParameterRole)
	}
	var stmt *syntax.Item
	for i := range proc.Body {
		item := &proc.Body[i]
		if item.Kind == syntax.Local && strings.EqualFold(item.Name.Text, call.Name.Text) {
			return nil
		}
		if item.Expression != nil && item.Expression.Span == call.Span {
			if stmt != nil {
				return nil
			}
			p.bodyIndex = i
			stmt = item
		}
	}
	if stmt == nil || stmt.Kind != syntax.ValueAssignment || stmt.Qualifier != (syntax.Atom{}) || stmt.Member != (syntax.Atom{}) ||
		len(stmt.Indices) != 0 || stmt.ArrayAccessSpan.HasLocation() || stmt.Arithmetic != nil || stmt.Comparison != nil ||
		stmt.Condition != nil || stmt.LiteralKind != 0 || len(stmt.Body)+len(stmt.Alternative) != 0 ||
		stmt.Expression.Kind != originalCall.Kind || stmt.Expression.Name != originalCall.Name || stmt.Expression.ArgumentsKnown != originalCall.ArgumentsKnown ||
		stmt.Expression.Qualifier != originalCall.Qualifier || !slices.Equal(stmt.Expression.Arguments, originalCall.Arguments) ||
		stmt.Value.Span != call.Span || stmt.Span.Source() != src || !caseSites(stmt.Span, stmt.Name, stmt.Value) ||
		!caseSites(proc.Span, proc.Name, proc.Type, stmt.Name, stmt.Value) {
		return nil
	}
	start, stop := stmt.Span.Bounds()
	_, headerEnd := proc.Type.Span.Bounds()
	_, rhsEnd := stmt.Value.Span.Bounds()
	_, procEnd := proc.Span.Bounds()
	if start <= headerEnd || stop != rhsEnd || stop >= procEnd {
		return nil
	}
	p.statement, p.target, p.value = stmt.Span, stmt.Name, stmt.Value
	if candidate.Count != 0 && (candidate.Procedure != proc.Span || candidate.Statement != stmt.Span ||
		candidate.BodyIndex != p.bodyIndex || candidate.Target != stmt.Name || candidate.Call != stmt.Value) {
		return nil
	}
	if strings.EqualFold(stmt.Name.Text, proc.Name.Text) {
		p.destination = mixedDeclaration(proc, boundResultRole)
	} else {
		dst, site, ok := mixedScalar(proc, *stmt, stmt.Name)
		if !ok || dst.id.role != boundLocalRole {
			return nil
		}
		p.destination, p.destinationSite = dst, site
	}
	if !strings.EqualFold(p.destination.typ.Text, "Long") {
		return nil
	}
	_, cursor := call.Name.Span.Bounds()
	_, end := call.Span.Bounds()
	for i, actual := range call.Arguments {
		if actual.Group != nil || actual.Expression != nil || actual.Omitted != (syntax.Atom{}) {
			return nil
		}
		if !mixedTokens(src, &cursor, end, actual.Label, actual.Value) {
			return nil
		}
		a := mixedActual{label: actual.Label, value: actual.Value, kind: syntax.NameExpression}
		if literalFamily && !syntax.IsPlainIdentifier(actual.Value.Text) {
			decoded, ok := mixedDecoded(actual.Value.Text)
			if !ok {
				return nil
			}
			a.kind, a.site, a.decoded = syntax.StringExpression, actual.Value.Span, decoded
		} else {
			decl, site, ok := mixedScalar(proc, *stmt, actual.Value)
			if !ok {
				return nil
			}
			a.decl, a.site = decl, site
		}
		if i < len(p.actuals) {
			p.actuals[i] = a
		}
	}
	return p
}

func mixedTokens(src source.Snapshot, cursor *int, end int, label, value syntax.Atom) bool {
	if label != (syntax.Atom{}) {
		if !syntax.IsPlainIdentifier(label.Text) || !longLocalToken(src, label, *cursor, end) {
			return false
		}
		_, *cursor = label.Span.Bounds()
	}
	_, literal := decodeStringLiteral(value.Text)
	if (!syntax.IsPlainIdentifier(value.Text) && (!literal || strings.ContainsAny(value.Text, "\r\n"))) || !longLocalToken(src, value, *cursor, end) {
		return false
	}
	_, *cursor = value.Span.Bounds()
	return true
}

func (p *mixedOrigin) matchesCall(c *Call) bool {
	if c == nil || !c.ArgumentsChecked || !c.argumentsAssociated || c.ProcedureKind != syntax.Function ||
		c.mixedStatement != p.statement || c.Span != p.value.Span || c.Declaration != p.helper.name ||
		c.ReturnType != p.helper.typ || c.Member != p.member || c.Qualifier != (syntax.Atom{}) ||
		len(c.Arguments) != 2 || len(c.associations) != 2 || len(c.parameters) != 2 ||
		c.paramArray != nil || c.byrefStaticComplete || len(c.byrefLocals)+len(c.omitted) != 0 {
		return false
	}
	if !caseSites(p.callee, p.helper.name, p.formals[0].passing, p.formals[0].name, p.formals[0].typ,
		p.formals[1].passing, p.formals[1].name, p.formals[1].typ, p.helper.typ) ||
		!caseSites(p.value.Span, p.member) {
		return false
	}
	for i, d := range p.formals {
		param := c.parameters[i]
		if param.Kind != syntax.Local || param.Span != p.formalSites[i] || !requiredScalarByVal(param) ||
			mixedDeclaration(param, boundParameterRole) != d || !caseSites(param.Span, d.passing, d.name, d.typ) {
			return false
		}
	}
	var used [2]bool
	_, cursor := p.member.Span.Bounds()
	_, end := p.value.Span.Bounds()
	for i, actual := range p.actuals {
		a, pair := c.Arguments[i], c.associations[i]
		if !mixedTokens(p.statement.Source(), &cursor, end, actual.label, actual.value) ||
			!actual.validOrigin() || p.literalFamily && actual.label == (syntax.Atom{}) {
			return false
		}
		// Reconstruct the expected ordinal from original tokens alone.
		j := i
		if actual.label != (syntax.Atom{}) {
			j = 0
			if strings.EqualFold(actual.label.Text, p.formals[1].name.Text) {
				j = 1
			} else if !strings.EqualFold(actual.label.Text, p.formals[0].name.Text) {
				return false
			}
		} else if i != 0 {
			return false
		}
		formal := p.formals[j]
		typ := executionTypeName(formal.typ.Text)
		if used[j] || actual.sourceType() != typ ||
			a != (Argument{Label: actual.label, Expression: actual.value, Declaration: actual.decl.name, Parameter: formal.name, SourceType: typ}) ||
			pair.actual != (syntax.Argument{Label: actual.label, Value: actual.value}) ||
			pair.parameter.Kind != syntax.Local || pair.parameter.Span != c.parameters[j].Span ||
			!requiredScalarByVal(pair.parameter) || mixedDeclaration(pair.parameter, boundParameterRole) != formal {
			return false
		}
		used[j] = true
	}
	return true
}

func (p *mixedOrigin) assignmentCall(a *ValueAssignment) *Call {
	if a == nil || a.Span != p.statement || a.Target != p.target || a.Declaration != p.destination.name ||
		a.TargetType != p.destination.typ || a.Value != p.value || a.SourceType != "Long" ||
		a.FunctionResult != (p.destination.id.role == boundResultRole) || a.arrayTarget != nil || a.longLiteral != nil {
		return nil
	}
	if a.FunctionResult {
		e := a.expression
		if a.Call != nil || a.SourceDeclaration != (syntax.Atom{}) || e == nil ||
			e.kind != syntax.FunctionCallExpression || e.site != p.value || e.typ != "Long" ||
			e.operator != (syntax.Atom{}) || e.declaration != (syntax.Atom{}) || e.result != (boundID{}) ||
			e.left != nil || e.right != nil || e.operand != nil || e.intrinsic != intrinsic.Invalid ||
			e.array != nil || e.arrayBound != nil || len(e.arguments) != 0 || e.stringComparison != "" || e.operandType != "" {
			return nil
		}
		return e.call
	}
	if a.SourceDeclaration != p.helper.name || a.expression != nil {
		return nil
	}
	return a.Call
}

func (p *mixedOrigin) matchesSymbols(m *boundModule) bool {
	if p.statement.Source() != m.source || !caseSites(p.statement, p.target, p.value) ||
		!caseSites(p.caller, p.owner.name, p.owner.typ, p.target, p.value) ||
		!caseSites(p.callee, p.helper.name, p.helper.typ) || p.callee.Source() != m.source {
		return false
	}
	for _, proc := range []longLocalDeclaration{p.owner, p.helper} {
		id := proc.id
		if !proc.matches(m, id, id == p.helper.id || p.private) {
			return false
		}
		proc.id.role = boundResultRole
		if !proc.matches(m, id, false) {
			return false
		}
	}
	for _, d := range []longLocalDeclaration{p.destination, p.actuals[0].decl, p.actuals[1].decl, p.formals[0], p.formals[1]} {
		if d == (longLocalDeclaration{}) {
			continue
		} // Literal origin has no symbol.
		owner := p.owner.id
		if d == p.formals[0] || d == p.formals[1] {
			owner = p.helper.id
		}
		if !d.matches(m, owner, false) || d.id.role != boundResultRole && boundStorage(m.symbols, d.name) != d.id {
			return false
		}
		for id, s := range m.symbols {
			if s.owner == owner && id != d.id && (id.role == boundLocalRole || id.role == boundParameterRole || id.role == boundResultRole) &&
				strings.EqualFold(s.name.Text, d.name.Text) {
				return false
			}
		}
	}
	return true
}

func (proof *mixedProof) valid(m *boundModule, b *boundAssignment) bool {
	p := &proof.origin
	if b == nil || b.integer != nil || b.conversion != (letConversion{"Long", "Long"}) ||
		b.target != (boundLocation{id: p.destination.id, site: p.target, typ: "Long"}) ||
		b.value.site != p.value || b.value.typ != "Long" || b.value.declaration != (boundID{}) ||
		m.mixedSites[p.statement] != p.value.Span || m.mixedCalls[p.value.Span] != proof.listed ||
		!p.matchesCall(proof.listed) || !p.matchesSymbols(m) {
		return false
	}
	v := b.value
	c := v.call
	v.call = nil
	if !plainCaseValue(v) || v.binary != nil || v.unarySpan != (source.Span{}) ||
		c == nil || c.fact != p.assignmentCall(b.association) || !p.matchesCall(c.fact) ||
		c.target != p.helper.id || c.result != (boundID{p.helper.name.Span, boundResultRole}) ||
		len(c.arguments) != 2 || c.paramArray != nil || len(c.omitted) != 0 {
		return false
	}
	for i, arg := range c.arguments {
		a := c.fact.Arguments[i]
		if arg.formalIndex >= 2 || p.formals[arg.formalIndex].name != a.Parameter ||
			arg.fact != a || arg.passingMode != syntax.ByVal ||
			arg.parameter != (boundLocation{id: boundID{a.Parameter.Span, boundParameterRole}, site: a.Parameter, typ: a.SourceType}) ||
			!plainCaseValue(arg.value) || arg.value.binary != nil || arg.value.unarySpan != (source.Span{}) ||
			arg.value.site != a.Expression || arg.value.typ != a.SourceType || arg.value.declaration != p.actuals[i].decl.id {
			return false
		}
	}
	return true
}

func (m *boundModule) bindMixedNamed(r *Result, declarations moduleDeclarations, proc, item syntax.Item, a *ValueAssignment, original mixedOrigin, index int) (*boundAssignment, mixedProof) {
	var proof mixedProof
	if item.Expression == nil || item.Span != original.statement {
		return nil, proof
	}
	p := mixedNamedSource(declarations, proc, *item.Expression)
	if p == nil || *p != original {
		return nil, proof
	}
	for i := range r.Calls {
		if r.Calls[i].Span == p.value.Span {
			if proof.listed != nil {
				return nil, proof
			}
			proof.listed = &r.Calls[i]
		}
	}
	fact := p.assignmentCall(a)
	if !p.matchesCall(fact) || !p.matchesCall(proof.listed) {
		return nil, proof
	}
	proof.origin, proof.index = *p, index
	b := &boundAssignment{
		target:      boundLocation{id: p.destination.id, site: a.Target, typ: "Long"},
		value:       boundValue{site: a.Value, typ: a.SourceType, call: assembleBoundCall(fact, m.symbols, false)},
		association: a,
		conversion:  letConversion{a.SourceType, "Long"},
	}
	if !proof.valid(m, b) {
		return nil, proof
	}
	return b, proof
}

func mixedSignature(f *Call) bool {
	return len(f.parameters) == 2 && strings.EqualFold(f.parameters[0].Type.Text, "String") &&
		strings.EqualFold(f.parameters[1].Type.Text, "Long") && strings.EqualFold(f.ReturnType.Text, "Long")
}

func markedMixedFact(f *Call) bool {
	if f == nil {
		return false
	}
	if f.mixedStatement.HasLocation() {
		return true
	}
	if !mixedSignature(f) {
		return false
	}
	for _, a := range f.Arguments {
		if a.Label != (syntax.Atom{}) {
			return true
		}
	}
	for _, a := range f.associations {
		if a.actual.Label != (syntax.Atom{}) {
			return true
		}
	}
	return false
}

func markedMixedEdge(c *boundCall) bool {
	if c == nil {
		return false
	}
	if c.fact == nil || markedMixedFact(c.fact) {
		return true
	}
	return mixedSignature(c.fact) && slices.ContainsFunc(c.arguments, func(a boundArgument) bool {
		return a.fact.Label != (syntax.Atom{})
	})
}

func (proc *boundProcedure) hasMixedProof(index int) bool {
	return slices.ContainsFunc(proc.mixedNamed, func(p mixedProof) bool { return p.index == index })
}

// Check the finite assignment shape before lowering or traversing operands.
// Even a cycle in a damaged argument must not reach a recursive walk.
func (m *boundModule) validateMixedNamed(proc *boundProcedure) error {
	if err := m.validateMixedNamedSource(proc); err != nil {
		return err
	}
	proofs := proc.mixedNamed
	for i, op := range proc.operations {
		if len(proofs) == 0 || proofs[0].index != i {
			if site, named := m.mixedSites[op.span]; named {
				return unsupported("named mixed call lost its assignment evidence", site)
			}
			if a := op.assignment; a != nil && (m.mixedAssignmentMarked(op.span, a.value.site.Span, a.association) ||
				markedMixedEdge(a.value.call)) {
				return unsupported("named mixed call lost its assignment evidence", a.value.site.Span)
			}
			continue
		}
		proof := &proofs[0]
		proofs = proofs[1:]
		p := &proof.origin
		if proc.id != p.owner.id || proc.span != p.caller || proc.result != (boundID{p.owner.name.Span, boundResultRole}) ||
			len(proc.parameters) > len(p.parameters) || !slices.Equal(proc.parameters, p.parameters[:len(proc.parameters)]) ||
			len(proc.parameters) < len(p.parameters) && p.parameters[len(proc.parameters)] != (boundID{}) ||
			op != (boundOperation{span: p.statement, assignment: op.assignment}) || !proof.valid(m, op.assignment) {
			return unsupported("named mixed call lacks original assignment evidence", p.value.Span)
		}
		var target *boundProcedure
		for j := range m.procedures {
			if m.procedures[j].id == p.helper.id {
				if target != nil {
					return unsupported("ambiguous named mixed target", p.value.Span)
				}
				target = &m.procedures[j]
			}
		}
		if target == nil || target.span != p.callee || target.result != op.assignment.value.call.result ||
			!slices.Equal(target.parameters, []boundID{p.formals[0].id, p.formals[1].id}) {
			return unsupported("named mixed target lost its signature", p.value.Span)
		}
	}
	if len(proofs) != 0 {
		return unsupported("missing named mixed assignment", proofs[0].origin.value.Span)
	}
	return nil
}

// Only a cycle containing the new edge is out of scope. Existing positional
// recursion below an otherwise nonrecursive named call remains supported.
func mixedCycle(start, caller boundID, edges map[boundID][]boundID) bool {
	stack := []boundID{start}
	seen := make(map[boundID]bool)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == caller {
			return true
		}
		if !seen[id] {
			seen[id] = true
			stack = append(stack, edges[id]...)
		}
	}
	return false
}
