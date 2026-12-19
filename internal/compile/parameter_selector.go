package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const selectorCallMessage = "Functions selecting on their String parameter are entry-only"

// A value copy made at check time, independent of the parameter slice,
// checked expression, symbols and bound procedure. Only a required scalar
// ByVal parameter can produce one. The zero value denotes the old Dim path.
type selectorFormal struct {
	owner, id                    boundID
	ordinal                      int
	procedure, declaration, site source.Span
	name, result, variable, typ  syntax.Atom
	passing, otherwise, end      syntax.Atom
	mode                         syntax.PassingMode
	clause                       syntax.StringCase
}

func selectorParameter(proc, d, item syntax.Item) bool {
	// Normalization requires explicit Public for a non-Private Function
	// with a single String parameter. No header text parsing here.
	_, headerEnd := proc.Type.Span.Bounds()
	start, _ := item.Span.Bounds()
	return proc.Kind == syntax.Function && !proc.Private && scalarDeclaration(proc) &&
		strings.EqualFold(proc.Type.Text, "Long") && resultLocationKnown(proc) &&
		d.Kind == syntax.Local && requiredScalarByVal(d) && headerEnd < start &&
		caseSites(d.Span, d.Passing, d.Name, d.Type) &&
		caseSites(proc.Span, proc.Name, d.Passing, d.Name, d.Type, proc.Type, item.Case.Selector, item.End)
}

// Classify even forward calls before checking any arguments. A Dim
// selector in a Function of the same signature does not restrict calls.
func usesParameterSelector(proc syntax.Item) bool {
	if len(proc.Parameters) != 1 || !strings.EqualFold(proc.Parameters[0].Type.Text, "String") {
		return false
	}
	for _, stmt := range proc.Body {
		if stmt.Kind == syntax.SingleCase && stmt.Case != nil && strings.EqualFold(stmt.Case.Selector.Text, proc.Parameters[0].Name.Text) {
			if proof, ok := caseSource(proc, stmt); ok && proof.local.role == boundParameterRole {
				return true
			}
		}
	}
	return false
}

func (p caseEvidence) selectorSymbol(s boundSymbol) bool {
	f := p.formal
	if f == (selectorFormal{}) {
		return p.local == (boundID{p.variable.Span, boundLocalRole}) &&
			s.passingMode == syntax.UnknownPassingMode && s.passing == (syntax.Atom{})
	}
	return f.owner == p.owner && f.procedure == p.procedure && f.site == p.span &&
		f.name == p.name && f.result == p.result && f.variable == p.variable && f.typ == p.typ &&
		f.clause == p.clause && f.otherwise == p.otherwise && f.end == p.end &&
		f.declaration == p.declaration && f.id == p.local && f.ordinal == 0 &&
		f.id == (boundID{f.variable.Span, boundParameterRole}) &&
		f.mode == syntax.ByVal && s.passingMode == f.mode && s.passing == f.passing &&
		strings.EqualFold(f.passing.Text, "ByVal") && !s.private &&
		caseSites(f.declaration, f.passing, f.variable, f.typ) &&
		caseSites(f.procedure, f.name, f.passing, f.variable, f.typ, f.result, f.clause.Selector, f.end)
}

// Missing facts retain the ordinary child hole. A checked result store,
// however, must refer to the original Function declaration.
func (f selectorFormal) resultAssignments(item syntax.Item, values map[source.Span]*ValueAssignment) bool {
	for _, branch := range [][]syntax.Item{item.Body, item.Alternative} {
		for _, stmt := range branch {
			a := values[stmt.Span]
			if a == nil {
				continue
			}
			if a.FunctionResult != strings.EqualFold(stmt.Name.Text, f.name.Text) ||
				a.FunctionResult && (a.Declaration != f.name || a.TargetType != f.result) {
				return false
			}
		}
	}
	return true
}

// The independent inventory survives loss of proc.cases, even if the
// tokenless comparison has also been replaced with an explicit equality.
func (m *boundModule) invalidSelectorOrigin(proc *boundProcedure) source.Span {
	origins := m.selectorOrigins[proc.id]
	matched, previous := 0, -1
	for _, p := range proc.cases {
		if origins[p.span] != p.formal {
			return p.span
		}
		if p.formal == (selectorFormal{}) {
			continue
		}
		f := p.formal
		if proc.span != f.procedure || len(proc.parameters) != 1 || proc.parameters[0] != f.id ||
			proc.result != (boundID{f.name.Span, boundResultRole}) ||
			matched > 0 && p.index <= previous {
			return p.span
		}
		previous = p.index
		matched++
	}
	if matched != len(origins) {
		var first source.Span
		for site := range origins {
			start, _ := site.Bounds()
			before, _ := first.Bounds()
			if !first.HasLocation() || start < before {
				first = site
			}
		}
		return first
	}
	return source.Span{}
}

// Call inventory and assignment copies can diverge. Retain each original
// call site separately from the mutable target, including expression calls.
type selectorCall struct {
	site   source.Span
	listed *Call
	use    **Call
}

func (m *boundModule) indexSelectorOrigins(r *Result) {
	if len(r.selectorOrigins) == 0 {
		return
	}
	m.selectorOrigins = make(map[boundID]map[source.Span]selectorFormal)
	for site, f := range r.selectorOrigins {
		if m.selectorOrigins[f.owner] == nil {
			m.selectorOrigins[f.owner] = make(map[source.Span]selectorFormal)
		}
		m.selectorOrigins[f.owner][site] = f
	}
	for i := range r.Calls {
		m.selectorCalls = append(m.selectorCalls, selectorCall{site: r.Calls[i].Span, listed: &r.Calls[i]})
	}
	var stack []*checkedExpression
	for i := range r.ValueAssignments {
		a := &r.ValueAssignments[i]
		if a.Call != nil {
			m.selectorCalls = append(m.selectorCalls, selectorCall{site: a.Value.Span, use: &a.Call})
		}
		stack = append(stack, a.expression)
	}
	seen := make(map[*checkedExpression]bool)
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e == nil || seen[e] {
			continue
		}
		seen[e] = true
		if e.call != nil {
			m.selectorCalls = append(m.selectorCalls, selectorCall{site: e.site.Span, use: &e.call})
		}
		stack = append(stack, e.left, e.right, e.operand)
		stack = append(stack, e.arguments...)
	}
}

func (m *boundModule) selectorTarget(c *Call) bool {
	return c != nil && len(m.selectorOrigins[boundID{c.Declaration.Span, boundProcedureRole}]) != 0
}

func (m *boundModule) forbiddenSelectorCall(proc *boundProcedure) source.Span {
	start, end := proc.span.Bounds()
	for _, edge := range m.selectorCalls {
		from, to := edge.site.Bounds()
		if edge.site.Source() != m.source || from < start || to > end {
			continue
		}
		if m.selectorTarget(edge.listed) || edge.use != nil && m.selectorTarget(*edge.use) {
			return edge.site
		}
	}
	return source.Span{}
}

// Run after finite Case and named-call validation, before lowering can
// inspect the argument types or graph traversal can skip a visited target.
func (m *boundModule) validateSelectorCalls(proc *boundProcedure) error {
	if m.original != nil {
		for _, edge := range m.original.formalCalls {
			if edge.owner == proc.id {
				return unsupported(selectorCallMessage, edge.site)
			}
		}
	}
	if len(m.selectorOrigins) == 0 && (m.original == nil || len(m.original.formalCases) == 0) {
		return nil
	}
	if site := m.forbiddenSelectorCall(proc); site.HasLocation() {
		return unsupported(selectorCallMessage, site)
	}
	for _, op := range proc.operations {
		for _, c := range operationCalls(op) {
			if c == nil || c.fact == nil {
				return unsupported("reachable call target is unavailable", op.span)
			}
			if m.hasFormalSelector(c.target) || m.hasFormalSelector(boundID{c.fact.Declaration.Span, boundProcedureRole}) {
				return unsupported(selectorCallMessage, c.fact.Span)
			}
		}
	}
	return nil
}
