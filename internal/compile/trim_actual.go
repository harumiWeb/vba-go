package compile

import (
	"reflect"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// This finite witness contains source values only, independently of checked
// expression pointers, argument associations and the mutable Bound graph.
type trimActualEvidence struct {
	caller, callee, statement, formalSite source.Span
	destinationSite, leafSite             source.Span
	sourceIndex, index, leafFormal        int
	owner, helper, formal, destination    longLocalDeclaration
	callerParameters                      [3]longLocalDeclaration
	parameterCount                        int
	private                               bool
	target, value, member, actual, trim   syntax.Atom
	leaf                                  syntax.Atom
	leafKind                              syntax.ExpressionKind
	intrinsicID                           intrinsic.ID
	arrayCandidate                        bool // Normalizer's optional index-shaped syntax; never an array binding.
	leafDeclaration                       longLocalDeclaration
}

// Resolve from the original token, independently of checked expressions and
// registry-wide lookup. Only these three String intrinsics belong to this route.
func trimActualIntrinsic(name string) intrinsic.ID {
	switch strings.ToLower(name) {
	case "trim$":
		return intrinsic.TrimString
	case "rtrim$":
		return intrinsic.RTrimString
	case "ltrim$":
		return intrinsic.LTrimString
	}
	return intrinsic.Invalid
}

func singleStringLong(d syntax.Item) bool {
	return d.Kind == syntax.Function && scalarDeclaration(d) && strings.EqualFold(d.Type.Text, "Long") &&
		len(d.Parameters) == 1 && requiredScalarByVal(d.Parameters[0]) && strings.EqualFold(d.Parameters[0].Type.Text, "String")
}

func (r *Result) trimActualSource(proc, call syntax.Item) (trimActualEvidence, bool) {
	p := trimActualEvidence{leafFormal: -1}
	d := r.moduleNames
	key, owner := strings.ToLower(call.Name.Text), strings.ToLower(proc.Name.Text)
	if !d.complete || !d.explicit || !proc.Span.HasLocation() || proc.Kind != syntax.Function ||
		!scalarDeclaration(proc) || !resultLocationKnown(proc) || len(proc.Parameters) > len(p.callerParameters) ||
		len(d.procedures[key]) != 1 || len(d.variables[key]) != 0 || len(d.procedures[owner]) != 1 ||
		len(d.variables[owner]) != 0 || d.procedures[owner][0].Span != proc.Span ||
		call.Kind != syntax.SimpleValueCall || !call.ArgumentsKnown || call.Qualifier != (syntax.Atom{}) || len(call.Arguments) != 1 {
		return p, false
	}
	helper := d.procedures[key][0]
	if !singleStringLong(helper) || !helper.Private || !resultLocationKnown(helper) || helper.Name == proc.Name ||
		helper.Span.Source() != proc.Span.Source() || !caseSites(helper.Span, helper.Name, helper.Parameters[0].Passing,
		helper.Parameters[0].Name, helper.Parameters[0].Type, helper.Type) || !caseSites(call.Span, call.Name) {
		return p, false
	}
	f := helper.Parameters[0]
	unique, ok := uniqueProcedureScalar(helper, syntax.Item{Span: helper.Type.Span}, f.Name.Text)
	if !ok || unique.Name != f.Name || !mixedParameter(helper, f) {
		return p, false
	}
	for i, param := range proc.Parameters {
		if !mixedParameter(proc, param) || strings.EqualFold(param.Name.Text, call.Name.Text) {
			return p, false
		}
		p.callerParameters[i] = mixedDeclaration(param, boundParameterRole)
	}
	var stmt *syntax.Item
	ordinal := 0
	for i := range proc.Body {
		item := &proc.Body[i]
		if item.Kind == syntax.Local && strings.EqualFold(item.Name.Text, call.Name.Text) {
			return p, false
		}
		if item.Expression != nil && item.Expression.Span == call.Span {
			if stmt != nil || !reflect.DeepEqual(*item.Expression, call) {
				return p, false
			}
			stmt, p.sourceIndex, p.index = item, i, ordinal
		}
		if item.Kind != syntax.Local {
			ordinal++
		}
	}
	if stmt == nil || stmt.Kind != syntax.ValueAssignment || !syntax.IsPlainIdentifier(stmt.Name.Text) ||
		stmt.Qualifier != (syntax.Atom{}) || stmt.Member != (syntax.Atom{}) || len(stmt.Indices) != 0 || stmt.ArrayAccessSpan.HasLocation() ||
		stmt.LiteralKind != 0 || stmt.Value.Span != call.Span ||
		stmt.Arithmetic != nil || stmt.Comparison != nil || stmt.Condition != nil || stmt.For != nil || stmt.Case != nil ||
		len(stmt.Body)+len(stmt.Alternative)+len(stmt.Arguments) != 0 || !caseSites(stmt.Span, stmt.Name, stmt.Value) ||
		!caseSites(proc.Span, proc.Name, proc.Type, stmt.Name, stmt.Value) {
		return p, false
	}
	p.caller, p.callee, p.statement, p.formalSite = proc.Span, helper.Span, stmt.Span, f.Span
	p.owner, p.helper, p.formal = mixedDeclaration(proc, boundProcedureRole), mixedDeclaration(helper, boundProcedureRole), mixedDeclaration(f, boundParameterRole)
	p.target, p.value, p.member, p.private, p.parameterCount = stmt.Name, stmt.Value, call.Name, proc.Private, len(proc.Parameters)
	if strings.EqualFold(stmt.Name.Text, proc.Name.Text) {
		p.destination = mixedDeclaration(proc, boundResultRole)
	} else {
		local, declaration, ok := mixedScalar(proc, *stmt, stmt.Name)
		if !ok || local.id.role != boundLocalRole {
			return p, false
		}
		p.destination, p.destinationSite = local, declaration
	}
	if !strings.EqualFold(p.destination.typ.Text, "Long") {
		return p, false
	}
	a := call.Arguments[0]
	e := a.Expression
	if a.Label != (syntax.Atom{}) || a.Omitted != (syntax.Atom{}) || a.Group != nil || e == nil ||
		e.Kind != syntax.FunctionCallExpression || e.Site != a.Value || e.Call == nil ||
		e.Operator != (syntax.Atom{}) || e.Left != nil || e.Right != nil || e.Qualifier != (syntax.Atom{}) ||
		e.Member != (syntax.Atom{}) {
		return p, false
	}
	inner := e.Call
	id := trimActualIntrinsic(inner.Name.Text)
	if inner.Kind != syntax.SimpleValueCall || inner.Qualifier != (syntax.Atom{}) || inner.Member != (syntax.Atom{}) ||
		inner.Span != e.Site.Span || !inner.ArgumentsKnown || id == intrinsic.Invalid ||
		len(inner.Arguments) != 1 || stringIntrinsicShadowed(r, proc, inner.Name.Text) || stringIntrinsicShadowed(r, proc, strings.TrimSuffix(inner.Name.Text, "$")) || !caseSites(inner.Span, inner.Name) ||
		!caseSites(call.Span, call.Name, a.Value) {
		return p, false
	}
	leaf := inner.Arguments[0]
	if leaf.Label != (syntax.Atom{}) || leaf.Omitted != (syntax.Atom{}) || leaf.Group != nil ||
		!caseSites(inner.Span, inner.Name, leaf.Value) {
		return p, false
	}
	l := expressionForStringCallArgument(leaf)
	// The parser's arithmetic-only index candidate admits a bare name, but
	// deliberately does not normalize an ordinary String literal as an index.
	var indices []*syntax.Expression
	if l.Kind == syntax.NameExpression {
		indices = []*syntax.Expression{{Kind: syntax.NameExpression, Site: leaf.Value}}
	}
	if l.Kind != syntax.NameExpression && l.Kind != syntax.StringExpression ||
		!reflect.DeepEqual(l, &syntax.Expression{Kind: l.Kind, Site: leaf.Value}) ||
		!reflect.DeepEqual(e.ArrayIndices, indices) || len(indices) > 1 || len(indices) == 1 && !reflect.DeepEqual(indices[0], l) {
		return p, false
	}
	p.actual, p.trim, p.leaf, p.leafKind = a.Value, inner.Name, leaf.Value, l.Kind
	p.intrinsicID = id
	p.arrayCandidate = len(indices) == 1
	if l.Kind == syntax.StringExpression {
		if _, ok := decodeStringLiteral(l.Site.Text); !ok {
			return p, false
		}
	} else {
		decl, declaration, ok := mixedScalar(proc, *stmt, leaf.Value)
		if !ok || !strings.EqualFold(decl.typ.Text, "String") {
			return p, false
		}
		p.leafDeclaration, p.leafSite = decl, declaration
		for i, formal := range p.callerParameters[:p.parameterCount] {
			if formal == decl {
				p.leafFormal = i
			}
		}
	}
	return p, true
}

func (p trimActualEvidence) expression() *checkedExpression {
	return &checkedExpression{kind: syntax.FunctionCallExpression, site: p.actual, typ: "String", intrinsic: p.intrinsicID,
		arguments: []*checkedExpression{{kind: p.leafKind, site: p.leaf, typ: "String", declaration: p.leafDeclaration.name}}}
}

func trimExpressionCall(c *Call) bool {
	if c == nil {
		return false
	}
	if c.trimStatement.HasLocation() {
		return true
	}
	return strings.EqualFold(c.ReturnType.Text, "Long") && len(c.parameters) == 1 &&
		strings.EqualFold(c.parameters[0].Type.Text, "String") && (slices.ContainsFunc(c.Arguments, func(a Argument) bool { return a.expression != nil }) ||
		slices.ContainsFunc(c.associations, func(a argumentAssociation) bool { return a.actual.Expression != nil }))
}

func rawLongExpression(d moduleDeclarations, item syntax.Item) bool {
	c := item.Expression
	if c == nil || len(c.Arguments) != 1 || c.Arguments[0].Expression == nil {
		return false
	}
	defs := d.procedures[strings.ToLower(c.Name.Text)]
	return len(defs) == 1 && singleStringLong(defs[0])
}

// Deep copies are bounded by the new two-node checked expression. The source
// witness above never contains either of these pointers.
func cloneTrimCall(c *Call) *Call {
	if c == nil {
		return nil
	}
	copy := cloneMixedNamedCall(c)
	for i := range copy.Arguments {
		a := &copy.Arguments[i]
		if a.expression != nil {
			a.expression = new(*a.expression)
			a.expression.arguments = slices.Clone(a.expression.arguments)
			for j, leaf := range a.expression.arguments {
				if leaf != nil {
					a.expression.arguments[j] = new(*leaf)
				}
			}
		}
	}
	for i := range copy.associations {
		a := &copy.associations[i].actual
		if a.Expression != nil && a.Expression.Call != nil {
			a.Expression = new(*a.Expression)
			a.Expression.ArrayIndices = slices.Clone(a.Expression.ArrayIndices)
			for j, leaf := range a.Expression.ArrayIndices {
				if leaf != nil {
					a.Expression.ArrayIndices[j] = new(*leaf)
				}
			}
			a.Expression.Call = new(*a.Expression.Call)
			a.Expression.Call.Arguments = slices.Clone(a.Expression.Call.Arguments)
			for j := range a.Expression.Call.Arguments {
				l := &a.Expression.Call.Arguments[j]
				if l.Expression != nil {
					l.Expression = new(*l.Expression)
				}
			}
		}
	}
	return copy
}

// The checked indexes point into the separately retained slices. The live
// pointer is used only for identity with the association supplied to Bound.
type trimActualChecks struct {
	assignment, listed int
	assignments, calls int
	live               *ValueAssignment
}

type trimActualReceipt struct {
	owner     boundID
	statement source.Span
	index     int
}

func retainTrimActuals(dst *boundSourceEvidence, src *Result) {
	var byRHS map[source.Span]trimActualEvidence
	var owners []trimSourceOwner
	for _, proc := range dst.module.Items {
		if (proc.Kind == syntax.Function || proc.Kind == syntax.Sub) && trimContains(proc.Span, proc.Name.Span) &&
			proc.Span.Source() == dst.module.Source {
			owners = append(owners, trimSourceOwner{boundID{proc.Name.Span, boundProcedureRole}, proc.Span})
		}
		for _, item := range proc.Body {
			if !rawLongExpression(src.moduleNames, item) {
				continue
			}
			p, ok := src.trimActualSource(proc, *item.Expression)
			if !ok {
				continue
			}
			if dst.trimActuals == nil {
				dst.trimActuals = make(map[source.Span]trimActualEvidence)
				dst.trimActualOrder = make(map[boundID][]source.Span)
				dst.trimFormals = make(map[boundID]syntax.Item)
				byRHS = make(map[source.Span]trimActualEvidence)
			}
			dst.trimActuals[item.Span] = p
			dst.trimActualOrder[p.owner.id] = append(dst.trimActualOrder[p.owner.id], item.Span)
			byRHS[p.value.Span] = p
			if _, held := dst.trimFormals[p.formal.id]; !held {
				// trimActualSource resolved this one original formal. Keep
				// its entire normalized shape apart from the checked copies.
				helper := src.moduleNames.procedures[strings.ToLower(p.helper.name.Text)][0]
				dst.trimFormals[p.formal.id] = cloneLongLocalItems(helper.Parameters)[0]
			}
		}
	}
	if len(dst.trimActuals) != 0 {
		dst.trimChecks = make(map[source.Span]trimActualChecks, len(dst.trimActuals))
		dst.trimCheckedOrder = make(map[boundID][]source.Span)
		// Preserve any independent named-call copies already retained above.
		if dst.checks.Calls == nil {
			dst.checks.Calls = slices.Clone(src.Calls)
		}
	}
	index := func(p trimActualEvidence) trimActualChecks {
		c, exists := dst.trimChecks[p.statement]
		if !exists {
			dst.trimCheckedOrder[p.owner.id] = append(dst.trimCheckedOrder[p.owner.id], p.statement)
		}
		return c
	}
	for i := range src.Calls {
		call := &src.Calls[i]
		if p, ok := byRHS[call.Span]; ok {
			c := index(p)
			c.listed, c.calls = i, c.calls+1
			dst.trimChecks[p.statement] = c
		} else if unmatchedTrimCheckedCall(call) {
			dst.recordTrimCheckedResidue(owners, call.Span, call.trimStatement)
		}
		if len(dst.trimActuals) != 0 && trimExpressionCall(call) {
			dst.checks.Calls[i] = *cloneTrimCall(call)
		}
	}
	for i := range dst.checks.ValueAssignments {
		a := &dst.checks.ValueAssignments[i]
		p, ok := dst.trimActuals[a.Span]
		if !ok {
			if unmatchedTrimCheckedCall(a.Call) {
				dst.recordTrimCheckedResidue(owners, a.Span, a.Value.Span, a.Call.Span, a.Call.trimStatement)
			}
			if a.expression != nil && unmatchedTrimCheckedCall(a.expression.call) {
				call := a.expression.call
				dst.recordTrimCheckedResidue(owners, a.Span, a.Value.Span, call.Span, call.trimStatement)
			}
			continue
		}
		c := index(p)
		c.assignment, c.assignments = i, c.assignments+1
		c.live = &src.ValueAssignments[i]
		dst.trimChecks[p.statement] = c
		a.Call = cloneTrimCall(a.Call)
		if a.expression != nil {
			a.expression = new(*a.expression)
			a.expression.call = cloneTrimCall(a.expression.call)
		}
	}
}

func (p trimActualEvidence) matchesCall(c *Call) bool {
	if c == nil || c.trimStatement != p.statement || c.mixedStatement != (source.Span{}) || !c.ArgumentsChecked || !c.argumentsAssociated ||
		c.ProcedureKind != syntax.Function || c.Span != p.value.Span || c.Member != p.member || c.Qualifier != (syntax.Atom{}) ||
		c.Declaration != p.helper.name || c.ReturnType != p.helper.typ || len(c.parameters) != 1 || len(c.associations) != 1 ||
		len(c.Arguments) != 1 || c.paramArray != nil || c.byrefStaticComplete || c.omitted != nil || c.byrefLocals != nil {
		return false
	}
	f, pair, a := c.parameters[0], c.associations[0], c.Arguments[0]
	if !mixedParameter(syntax.Item{Name: p.helper.name, Type: p.helper.typ, Span: p.callee}, f) || f.Span != p.formalSite ||
		mixedDeclaration(f, boundParameterRole) != p.formal || !sameResultArithmeticEvidence(pair.parameter, f) ||
		a.Label != (syntax.Atom{}) || a.Expression != p.actual || a.Parameter != p.formal.name || a.Declaration != (syntax.Atom{}) ||
		a.SourceType != "String" || !sameResultArithmeticEvidence(a.expression, p.expression()) {
		return false
	}
	raw := pair.actual
	if raw.Label != (syntax.Atom{}) || raw.Omitted != (syntax.Atom{}) || raw.Group != nil || raw.Value != p.actual || raw.Expression == nil || raw.Expression.Call == nil {
		return false
	}
	e, inner := raw.Expression, raw.Expression.Call
	if e.Kind != syntax.FunctionCallExpression || e.Site != p.actual || inner.Span != p.actual.Span || inner.Name != p.trim ||
		inner.Kind != syntax.SimpleValueCall || !inner.ArgumentsKnown || inner.Qualifier != (syntax.Atom{}) || len(inner.Arguments) != 1 {
		return false
	}
	l := inner.Arguments[0]
	indices := []*syntax.Expression(nil)
	if p.arrayCandidate {
		indices = []*syntax.Expression{{Kind: p.leafKind, Site: p.leaf}}
	}
	return l.Label == (syntax.Atom{}) && l.Omitted == (syntax.Atom{}) && l.Group == nil && l.Value == p.leaf &&
		reflect.DeepEqual(expressionForStringCallArgument(l), &syntax.Expression{Kind: p.leafKind, Site: p.leaf}) && reflect.DeepEqual(e.ArrayIndices, indices)
}

func (p trimActualEvidence) assignmentCall(a *ValueAssignment) *Call {
	if a == nil || a.Span != p.statement || a.Target != p.target || a.Declaration != p.destination.name || a.TargetType != p.destination.typ ||
		a.Value != p.value || a.SourceType != "Long" || a.FunctionResult != (p.destination.id.role == boundResultRole) || a.arrayTarget != nil || a.longLiteral != nil ||
		a.longResultCopy {
		return nil
	}
	if a.FunctionResult {
		e := a.expression
		if e == nil || a.Call != nil || a.SourceDeclaration != (syntax.Atom{}) || e.call == nil {
			return nil
		}
		expected := &checkedExpression{kind: syntax.FunctionCallExpression, site: p.value, typ: "Long", call: e.call}
		if !sameResultArithmeticEvidence(e, expected) {
			return nil
		}
		return e.call
	}
	if a.SourceDeclaration != p.helper.name || a.expression != nil {
		return nil
	}
	return a.Call
}

// Pair the live association with both independent checked copies. The
// normalized actual is also compared to its original source occurrence.
func (m *boundModule) trimCheckedCalls(p trimActualEvidence, item syntax.Item, a *ValueAssignment) (live, frozen *Call) {
	original := m.original
	if retained, ok := original.trimActuals[item.Span]; !ok || p != retained {
		return nil, nil
	}
	c := original.trimChecks[item.Span]
	if c.assignments != 1 || c.calls != 1 || a == nil || a != c.live ||
		c.assignment < 0 || c.assignment >= len(original.checks.ValueAssignments) ||
		c.listed < 0 || c.listed >= len(original.checks.Calls) {
		return nil, nil
	}
	checked := &original.checks.ValueAssignments[c.assignment]
	listed := &original.checks.Calls[c.listed]
	formal, hasFormal := original.trimFormals[p.formal.id]
	live, frozen = p.assignmentCall(a), p.assignmentCall(checked)
	if a == checked || live == frozen || frozen == listed || !hasFormal || !p.matchesCall(live) ||
		!sameResultArithmeticEvidence(formal, live.parameters[0]) ||
		!sameResultArithmeticEvidence(formal, live.associations[0].parameter) ||
		!sameResultArithmeticEvidence(checked, a) || !sameResultArithmeticEvidence(listed, frozen) ||
		!sameResultArithmeticEvidence(item.Expression.Arguments[0], frozen.associations[0].actual) {
		return nil, nil
	}
	return live, frozen
}

func (p trimActualEvidence) matchesSymbols(m *boundModule) bool {
	if !p.owner.matches(m, p.owner.id, p.private) || !p.helper.matches(m, p.helper.id, true) ||
		!p.destination.matches(m, p.owner.id, false) || !p.formal.matches(m, p.helper.id, false) {
		return false
	}
	ownerResult, helperResult := p.owner, p.helper
	ownerResult.id.role, helperResult.id.role = boundResultRole, boundResultRole
	if !ownerResult.matches(m, p.owner.id, false) || !helperResult.matches(m, p.helper.id, false) {
		return false
	}
	if p.destination.id.role == boundLocalRole && boundStorage(m.symbols, p.destination.name) != p.destination.id {
		return false
	}
	if p.leafKind == syntax.NameExpression &&
		(!p.leafDeclaration.matches(m, p.owner.id, false) || boundStorage(m.symbols, p.leafDeclaration.name) != p.leafDeclaration.id) {
		return false
	}
	original := boundSymbols(m.original.module)
	for id, symbol := range original {
		if (symbol.owner == p.owner.id || symbol.owner == p.helper.id) &&
			!sameResultArithmeticEvidence(m.symbols[id], symbol) {
			return false
		}
	}
	for id, symbol := range m.symbols {
		want, exists := original[id]
		owner := want.owner
		switch {
		case trimContains(p.caller, id.declaration):
			owner = p.owner.id
		case trimContains(p.callee, id.declaration):
			owner = p.helper.id
		}
		// The actual owner can pull a suspicious symbol into the
		// inventory, but only the original declaration can authorize it.
		if symbol.owner == p.owner.id || symbol.owner == p.helper.id || owner == p.owner.id || owner == p.helper.id {
			if !exists || (owner != p.owner.id && owner != p.helper.id) || want.owner != owner ||
				!sameResultArithmeticEvidence(want, symbol) {
				return false
			}
		}
	}
	return true
}

func (p trimActualEvidence) matchesBoundCall(c *boundCall, live, frozen *Call) bool {
	if c == nil || c.fact != live || c.target != p.helper.id ||
		c.result != (boundID{p.helper.name.Span, boundResultRole}) || c.paramArray != nil ||
		!sameResultArithmeticEvidence(c.omitted, frozen.omitted) || len(c.arguments) != 1 {
		return false
	}
	arg := c.arguments[0]
	if arg.formalIndex != 0 || arg.passingMode != syntax.ByVal ||
		arg.parameter != (boundLocation{id: p.formal.id, site: p.formal.name, typ: "String"}) ||
		arg.fact != live.Arguments[0] || !sameResultArithmeticEvidence(arg.fact, frozen.Arguments[0]) {
		return false
	}
	value := arg.value
	if value.intrinsic != p.intrinsicID || len(value.arguments) != 1 {
		return false
	}
	leaf := value.arguments[0]
	value.intrinsic, value.arguments = intrinsic.Invalid, nil
	return (declaredRead{use: p.actual, typ: "String"}).matchesBoundLeaf(value) &&
		(declaredRead{use: p.leaf, declaration: p.leafDeclaration, typ: "String"}).matchesBoundLeaf(leaf)
}

func (m *boundModule) bindTrimActual(proc, item syntax.Item, a *ValueAssignment) *boundAssignment {
	if m.original == nil || m.original.module.Source != m.source {
		return nil
	}
	p, ok := m.original.checks.trimActualSource(proc, *item.Expression)
	if !ok {
		return nil
	}
	live, frozen := m.trimCheckedCalls(p, item, a)
	if live == nil || !p.matchesSymbols(m) {
		return nil
	}
	call := assembleBoundCall(live, m.symbols, false)
	if !p.matchesBoundCall(call, live, frozen) {
		return nil
	}
	destination := typedResultDestination{owner: p.owner.id, declaration: p.destination, use: p.target}
	return destination.bindLet(m, a, boundValue{site: a.Value, typ: a.SourceType, call: call})
}
