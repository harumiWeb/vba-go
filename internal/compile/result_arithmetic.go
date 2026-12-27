package compile

import (
	"reflect"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type resultArithmeticBranch struct {
	kind        syntax.Kind
	span        source.Span
	alternative bool
}

func arithmeticChild(path []resultArithmeticBranch, item syntax.Item, alternative bool) []resultArithmeticBranch {
	return append(path, resultArithmeticBranch{item.Kind, item.Span, alternative})
}

// Only successful arithmetic assignments to the existing scalar Long result
// have both records. The original expression is owned by the source record.
type resultArithmeticSource struct {
	procedure, statement     source.Span
	header, typ, target, rhs syntax.Atom
	private                  bool
	grammar                  string
	position                 directStatementPosition
	path                     []resultArithmeticBranch
	expression               *syntax.Expression
}

type resultArithmeticChecked struct {
	index int
	fact  ValueAssignment
}

func resultArithmeticTarget(proc, stmt syntax.Item) bool {
	return proc.Kind == syntax.Function && scalarDeclaration(proc) && strings.EqualFold(proc.Type.Text, "Long") &&
		stmt.Kind == syntax.ArithmeticAssignment && strings.EqualFold(stmt.Name.Text, proc.Name.Text) &&
		!stmt.Qualifier.Span.HasLocation() && len(stmt.Indices) == 0
}

func (r *Result) rememberResultArithmetic(proc, stmt syntax.Item, pos directStatementPosition, path []resultArithmeticBranch, index int) {
	owner := boundID{proc.Name.Span, boundProcedureRole}
	if r.resultArithmeticSources == nil {
		r.resultArithmeticSources = make(map[boundID][]resultArithmeticSource)
		r.resultArithmeticChecked = make(map[boundID][]resultArithmeticChecked)
	}
	r.resultArithmeticSources[owner] = append(r.resultArithmeticSources[owner], resultArithmeticSource{
		procedure: proc.Span, statement: stmt.Span, header: proc.Name, typ: proc.Type, target: stmt.Name, rhs: stmt.Value,
		private: proc.Private, grammar: stmt.Grammar, position: pos, path: slices.Clone(path),
		expression: cloneLongLocalSyntaxOperand(stmt.Arithmetic),
	})
	fact := r.ValueAssignments[index]
	fact.expression = freezeResultArithmeticExpression(fact.expression)
	r.resultArithmeticChecked[owner] = append(r.resultArithmeticChecked[owner], resultArithmeticChecked{index, fact})
}

func freezeResultArithmeticExpression(e *checkedExpression) *checkedExpression {
	if e == nil {
		return nil
	}
	copy := *e
	copy.left, copy.right = freezeResultArithmeticExpression(e.left), freezeResultArithmeticExpression(e.right)
	copy.operand = freezeResultArithmeticExpression(e.operand)
	copy.arguments = slices.Clone(e.arguments)
	for i, arg := range copy.arguments {
		copy.arguments[i] = freezeResultArithmeticExpression(arg)
	}
	copy.call = freezeResultArithmeticCall(e.call)
	if e.array != nil {
		copy.array = new(*e.array)
		copy.array.index = freezeResultArithmeticExpression(e.array.index)
	}
	if e.arrayBound != nil {
		copy.arrayBound = new(*e.arrayBound)
	}
	return &copy
}

func freezeResultArithmeticCall(call *Call) *Call {
	if call == nil {
		return nil
	}
	// Expression calls require checked arguments. Static ByRef and ParamArray
	// records do not arise on this successful value-expression route.
	out := cloneMixedNamedCall(call)
	out.parameters = cloneLongLocalItems(call.parameters)
	for i := range out.Arguments {
		out.Arguments[i].expression = freezeResultArithmeticExpression(call.Arguments[i].expression)
	}
	for i := range out.associations {
		a := &out.associations[i]
		a.actual.Group = cloneLongLocalSyntaxOperand(a.actual.Group)
		a.actual.Expression = cloneLongLocalSyntaxOperand(a.actual.Expression)
		a.parameter = cloneLongLocalItems([]syntax.Item{a.parameter})[0]
	}
	out.omitted = slices.Clone(out.omitted)
	for i := range out.omitted {
		out.omitted[i].parameter = cloneLongLocalItems([]syntax.Item{out.omitted[i].parameter})[0]
	}
	return out
}

// Compare detached operands, including exact immutable source identities.
// DeepEqual alone treats two different snapshot handles with equal text alike.
func sameResultArithmeticEvidence(expected, actual any) bool {
	return equalResultArithmeticValue(reflect.ValueOf(expected), reflect.ValueOf(actual))
}

func equalResultArithmeticValue(expected, actual reflect.Value) bool {
	if expected.Type() != actual.Type() {
		return false
	}
	switch expected.Kind() {
	case reflect.Pointer:
		if expected.IsNil() || actual.IsNil() {
			return expected.IsNil() == actual.IsNil()
		}
		return equalResultArithmeticValue(expected.Elem(), actual.Elem())
	case reflect.Slice:
		if expected.IsNil() != actual.IsNil() || expected.Len() != actual.Len() {
			return false
		}
		for i := range expected.Len() {
			if !equalResultArithmeticValue(expected.Index(i), actual.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Struct:
		if expected.Type() == reflect.TypeFor[source.Span]() {
			return expected.Equal(actual)
		}
		for i := range expected.NumField() {
			if !equalResultArithmeticValue(expected.Field(i), actual.Field(i)) {
				return false
			}
		}
		return true
	default:
		return expected.Equal(actual)
	}
}

func (s resultArithmeticSource) destination() typedResultDestination {
	return typedResultDestination{
		boundID{s.header.Span, boundProcedureRole},
		longLocalDeclaration{id: boundID{s.header.Span, boundResultRole}, name: s.header, typ: s.typ},
		s.target,
	}
}

func (s resultArithmeticSource) matchesOwner(m *boundModule, proc *boundProcedure) bool {
	dst := s.destination()
	owner, ok := m.symbols[dst.owner]
	witness := resultArithmeticSymbols{actual: m.symbols, original: m.resultArithmetic.declarations}
	return ok && witness.matches(dst.owner) && witness.matches(dst.declaration.id) && proc.id == dst.owner && proc.result == dst.declaration.id && proc.span == s.procedure &&
		owner.id == dst.owner && owner.owner == dst.owner && owner.kind == syntax.Function && owner.private == s.private &&
		owner.name == s.header && owner.typ == s.typ && strings.EqualFold(s.typ.Text, "Long") &&
		s.procedure.Source() == m.source && dst.declaration.matchesSymbol(m.symbols, proc.id, false)
}

func (s resultArithmeticSource) matchesFact(a *ValueAssignment) bool {
	start, end := s.statement.Bounds()
	src := s.procedure.Source()
	return a != nil && s.statement.Source() == src && a.Span == s.statement &&
		a.FunctionResult && a.Target == s.target && a.Declaration == s.header && a.TargetType == s.typ &&
		a.Value == s.rhs && a.SourceDeclaration == (syntax.Atom{}) && a.Call == nil && a.arrayTarget == nil &&
		a.longLiteral == nil && !a.longResultCopy && a.expression != nil &&
		longLocalToken(src, s.target, start, end) && longLocalToken(src, s.rhs, start, end) &&
		strings.EqualFold(s.target.Text, s.header.Text) &&
		(a.SourceType == "Integer" || a.SourceType == "Long") && a.SourceType == a.expression.typ &&
		s.expression != nil && a.expression.kind == s.expression.Kind && a.expression.site == s.expression.Site
}

type resultArithmeticSite struct {
	sourceOwner, checkedOwner boundID
	source                    *resultArithmeticSource
	checked                   *resultArithmeticChecked
	sources, checks, facts    int
	actualIndex               int
	visited                   bool
}

type resultArithmeticReceipt struct {
	statement          source.Span
	checked, operation int
	path               []resultArithmeticBranch
}

type resultArithmeticEvidence struct {
	declarations map[boundID]boundSymbol
	sources      map[boundID][]resultArithmeticSource
	checked      map[boundID][]resultArithmeticChecked
	live         map[int]*ValueAssignment
	receipts     map[boundID][]resultArithmeticReceipt
}

func (e *resultArithmeticEvidence) index(r *Result) map[source.Span]*resultArithmeticSite {
	e.sources, e.checked = r.resultArithmeticSources, r.resultArithmeticChecked
	if len(e.sources) == 0 && len(e.checked) == 0 {
		return nil
	}
	sites := make(map[source.Span]*resultArithmeticSite)
	get := func(span source.Span) *resultArithmeticSite {
		if sites[span] == nil {
			sites[span] = new(resultArithmeticSite)
		}
		return sites[span]
	}
	for owner, statements := range e.sources {
		for i := range statements {
			s := get(statements[i].statement)
			s.sourceOwner, s.source = owner, &statements[i]
			s.sources++
		}
	}
	for owner, facts := range e.checked {
		for i := range facts {
			s := get(facts[i].fact.Span)
			s.checkedOwner, s.checked = owner, &facts[i]
			s.checks++
		}
	}
	e.live = make(map[int]*ValueAssignment)
	e.receipts = make(map[boundID][]resultArithmeticReceipt)
	return sites
}

func (s *resultArithmeticSite) matches(m *boundModule, owner *boundProcedure, proc, stmt *syntax.Item, pos directStatementPosition, path []resultArithmeticBranch, fact *ValueAssignment) bool {
	if s == nil || s.visited || s.sources != 1 || s.checks != 1 || s.facts != 1 ||
		s.sourceOwner != owner.id || s.checkedOwner != owner.id || s.actualIndex != s.checked.index {
		return false
	}
	raw := s.source
	return raw.matchesOwner(m, owner) && resultArithmeticTarget(*proc, *stmt) &&
		raw.header == proc.Name && raw.typ == proc.Type && raw.private == proc.Private &&
		raw.statement == stmt.Span && raw.grammar == stmt.Grammar && raw.position == pos && slices.Equal(raw.path, path) &&
		raw.matchesFact(&s.checked.fact) && sameResultArithmeticEvidence(raw.expression, stmt.Arithmetic) &&
		sameResultArithmeticEvidence(&s.checked.fact, fact)
}

func (e *resultArithmeticEvidence) record(owner boundID, site *resultArithmeticSite, operation int, path []resultArithmeticBranch, actual *ValueAssignment) {
	site.visited = true
	e.live[site.actualIndex] = actual
	e.receipts[owner] = append(e.receipts[owner], resultArithmeticReceipt{actual.Span, site.actualIndex, operation, slices.Clone(path)})
}

func earlierArithmeticSpan(a, b source.Span) bool {
	start, end := a.Bounds()
	otherStart, otherEnd := b.Bounds()
	return start < otherStart || start == otherStart && end < otherEnd
}

func firstUnvisitedResultArithmetic(sites map[source.Span]*resultArithmeticSite) (source.Span, bool) {
	var first source.Span
	found := false
	for span, site := range sites {
		if !site.visited && (!found || earlierArithmeticSpan(span, first)) {
			first, found = span, true
		}
	}
	return first, found
}
