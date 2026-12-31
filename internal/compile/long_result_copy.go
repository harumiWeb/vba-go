package compile

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// A Long result local assignment gets its origin from the direct normalized
// body and the exact source tokens. The two admitted RHS shapes do not overlap.
func (r *Result) longResultLocalOrigin(proc, item syntax.Item) (longLocalEvidence, bool) {
	var p longLocalEvidence
	if !longLocalReadSite(proc, item) {
		return p, false
	}
	switch item.Kind {
	case syntax.Assignment:
		return r.longResultCopyOrigin(proc, item)
	case syntax.ArithmeticAssignment:
		local, ok := uniqueProcedureScalar(proc, item, item.Name.Text)
		if !ok {
			return p, false
		}
		a := ValueAssignment{Span: item.Span, Target: item.Name, Declaration: local.Name, TargetType: local.Type, Value: item.Value}
		p, ok := r.longLocalSource(proc, item, &a)
		if !ok {
			return p, false
		}
		p.rhs = checkArithmeticIn(&Result{}, proc, item, item.Arithmetic, resultAssignmentRoot)
		return p, p.rhs != nil && p.rhs.typ == "Long"
	}
	return p, false
}

func longLocalReadSite(proc, item syntax.Item) bool {
	return proc.Kind == syntax.Function && strings.EqualFold(proc.Type.Text, "Long") &&
		!strings.EqualFold(item.Name.Text, proc.Name.Text) &&
		(item.Kind == syntax.Assignment && strings.EqualFold(item.Value.Text, proc.Name.Text) ||
			item.Kind == syntax.ArithmeticAssignment && rawLongResult(item.Arithmetic, proc.Name.Text))
}

func (r *Result) longResultCopyOrigin(proc, item syntax.Item) (longLocalEvidence, bool) {
	local, ok := uniqueProcedureScalar(proc, item, item.Name.Text)
	if !ok {
		return longLocalEvidence{}, false
	}
	position, ok := r.longResultCopySite(proc, item, local)
	if !ok {
		return longLocalEvidence{}, false
	}
	p := newLongLocalEvidence(proc, item)
	for i, formal := range proc.Parameters {
		id := p.parameters[i]
		p.declarations[id.declaration] = longLocalDeclaration{id, formal.Name, formal.Type, formal.Passing}
	}
	destination := boundID{local.Name.Span, boundLocalRole}
	p.declarations[destination.declaration] = longLocalDeclaration{destination, local.Name, local.Type, local.Passing}
	p.destination, p.bare = destination, true
	p.sourceIndex, p.index = position.sourceIndex, position.ordinal
	p.rhs = functionResultRead(item.Value, proc.Name, proc.Type, "Long").checkedLeaf()
	return p, true
}

func (r *Result) longResultCopySite(proc, item, local syntax.Item) (directStatementPosition, bool) {
	if proc.Private || !stringLongFunctionSignature(proc) || !r.uniqueResultOwner(proc) ||
		!resultLocationKnown(proc) || !longLocalReadSite(proc, item) || item.Kind != syntax.Assignment ||
		!plainLongLocalTarget(item) || item.Arithmetic != nil || !syntax.IsPlainIdentifier(item.Value.Text) ||
		(item.Grammar != "assignment_statement" && item.Grammar != "let_statement") {
		return directStatementPosition{}, false
	}
	// Only these fields have meaning on the supported whole assignment.
	shape := syntax.Item{Kind: syntax.Assignment, Grammar: item.Grammar, Span: item.Span, Name: item.Name, Value: item.Value}
	if !reflect.DeepEqual(item, shape) {
		return directStatementPosition{}, false
	}

	src := proc.Span.Source()
	begin, end := proc.Span.Bounds()
	headerStart, _ := proc.Name.Span.Bounds()
	headerTypeStart, headerEnd := proc.Type.Span.Bounds()
	start, stop := item.Span.Bounds()
	leftStart, leftEnd := item.Name.Span.Bounds()
	rightStart, rightEnd := item.Value.Span.Bounds()
	if !proc.Span.HasLocation() || item.Span.Source() != src || stop > end || headerEnd > start ||
		!longLocalToken(src, proc.Name, begin, headerTypeStart) || !longLocalToken(src, proc.Type, headerStart, start) ||
		!longLocalToken(src, item.Name, start, stop) || !longLocalToken(src, item.Value, leftEnd, stop) {
		return directStatementPosition{}, false
	}
	if !strings.EqualFold(strings.Join(strings.Fields(src.Text()[begin:headerStart]), " "), "Public Function") {
		return directStatementPosition{}, false
	}
	prefix := strings.TrimSpace(src.Text()[start:leftStart])
	if item.Grammar == "let_statement" && !strings.EqualFold(prefix, "Let") ||
		item.Grammar == "assignment_statement" && prefix != "" ||
		strings.TrimSpace(src.Text()[leftEnd:rightStart]) != "=" {
		return directStatementPosition{}, false
	}
	if tail := strings.TrimSpace(src.Text()[rightEnd:stop]); tail != "" && !strings.HasPrefix(tail, "'") {
		return directStatementPosition{}, false
	}

	priorEnd := headerStart + len(proc.Name.Text)
	for _, formal := range proc.Parameters {
		unique, ok := copyUniqueDeclaration(proc, formal.Name.Text)
		first, last := formal.Span.Bounds()
		fname, afterName := formal.Name.Span.Bounds()
		if !ok || !reflect.DeepEqual(formal, unique) || formal.Span.Source() != src || first < priorEnd || last > headerTypeStart ||
			!longLocalToken(src, formal.Passing, first, fname) || !longLocalToken(src, formal.Name, first, last) ||
			!longLocalToken(src, formal.Type, afterName, last) {
			return directStatementPosition{}, false
		}
		priorEnd = last
	}
	declaration, ok := longLocalScalarDeclaration(proc, item, local)
	if !ok || declaration.id.role != boundLocalRole {
		return directStatementPosition{}, false
	}
	return directStatementSite(proc, item)
}

func newLongLocalEvidence(proc, item syntax.Item) longLocalEvidence {
	p := longLocalEvidence{span: item.Span, procedure: proc.Span, header: proc.Name, target: item.Name, private: proc.Private}
	p.declarations = map[source.Span]longLocalDeclaration{
		proc.Name.Span: {boundID{proc.Name.Span, boundResultRole}, proc.Name, proc.Type, syntax.Atom{}},
	}
	for _, formal := range proc.Parameters {
		p.parameters = append(p.parameters, boundID{formal.Name.Span, boundParameterRole})
	}
	return p
}

func (p *longLocalEvidence) directSite(proc, item syntax.Item) bool {
	position, ok := directStatementSite(proc, item)
	p.sourceIndex, p.index = position.sourceIndex, position.ordinal
	return ok
}

func (p longLocalEvidence) resultRead() typedResultRead {
	result := p.declarations[p.header.Span]
	return functionResultRead(p.rhs.site, p.header, result.typ, "Long")
}

func (p longLocalEvidence) matchesAssignment(a *ValueAssignment) bool {
	projected := p.assignment()
	if p.bare {
		return p.resultRead().matchesCopyAssignment(a, projected)
	}
	return a != nil && reflect.DeepEqual(*a, projected)
}

func (p longLocalEvidence) assignment() ValueAssignment {
	dst := p.declarations[p.destination.declaration]
	if p.bare {
		return bareResultCopyProjection(p.span, p.target, dst, p.resultRead())
	}
	return ValueAssignment{Span: p.span, Target: p.target, Declaration: dst.name, TargetType: dst.typ,
		Value: p.rhs.site, SourceType: "Long", expression: p.rhs}
}

func (m *boundModule) longLocalAssignment(p longLocalEvidence, owner *boundProcedure, proc *syntax.Item, item syntax.Item, a *ValueAssignment) *boundAssignment {
	if !p.matchesAssignment(a) {
		return nil
	}
	var value boundValue
	var ok bool
	if p.bare {
		result := p.declarations[p.header.Span]
		read := functionResultRead(item.Value, p.header, result.typ, "Long")
		value, ok = read.bind(m.symbols, a.expression)
	} else {
		binding := longLocalBinding{proof: &p, owner: owner, proc: proc}
		value, ok = makeBoundOperand(a.expression, m.symbols, resultContext{
			header: p.header, raw: item.Arithmetic, mode: resultAssignmentRoot, longLocal: &binding, expected: p.rhs,
		})
	}
	if !ok {
		return nil
	}
	dst := typedResultDestination{boundID{p.header.Span, boundProcedureRole}, p.declarations[p.destination.declaration], p.target}
	b := dst.bindLet(m, a, value)
	if !p.valid(m, b) {
		return nil
	}
	return b
}

// Freeze the normalized nodes that supply ownership, declaration, and body
// order independently of both the checked assignments and the Bound operations.
func retainLongLocalModule(module syntax.Module) syntax.Module {
	return syntax.Module{Source: module.Source, Items: cloneLongLocalItems(module.Items)}
}

func cloneLongLocalItems(items []syntax.Item) []syntax.Item {
	out := slices.Clone(items)
	for i := range out {
		d := &out[i]
		d.Parameters = cloneLongLocalItems(d.Parameters)
		d.Body = cloneLongLocalItems(d.Body)
		d.Alternative = cloneLongLocalItems(d.Alternative)
		d.ArrayDimensions = slices.Clone(d.ArrayDimensions)
		d.Arithmetic = cloneLongLocalSyntaxOperand(d.Arithmetic)
		// Scope checks inspect the presence of these payloads or the shape of
		// the limited direct statements. None authorizes an operand here.
		if d.Case != nil {
			value := *d.Case
			d.Case = &value
		}
		if d.Expression != nil {
			value := cloneLongLocalItems([]syntax.Item{*d.Expression})
			d.Expression = &value[0]
		}
		d.Comparison = cloneLongLocalSyntaxOperand(d.Comparison)
		d.Condition = cloneLongLocalSyntaxOperand(d.Condition)
		d.Indices = cloneLongLocalSyntaxOperands(d.Indices)
		d.Arguments = slices.Clone(d.Arguments)
		for j := range d.Arguments {
			argument := &d.Arguments[j]
			// Both fields can refer to a single normalized CST occurrence.
			sharedGroup := argument.Group == argument.Expression
			argument.Group = cloneLongLocalSyntaxOperand(argument.Group)
			if sharedGroup {
				argument.Expression = argument.Group
			} else {
				argument.Expression = cloneLongLocalSyntaxOperand(argument.Expression)
			}
		}
		if d.For != nil {
			value := *d.For
			value.Start = cloneLongLocalSyntaxOperand(value.Start)
			value.Limit = cloneLongLocalSyntaxOperand(value.Limit)
			value.Step = cloneLongLocalSyntaxOperand(value.Step)
			d.For = &value
		}
	}
	return out
}

func cloneLongLocalSyntaxOperand(e *syntax.Expression) *syntax.Expression {
	if e == nil {
		return nil
	}
	copy := *e
	copy.Left, copy.Right = cloneLongLocalSyntaxOperand(e.Left), cloneLongLocalSyntaxOperand(e.Right)
	copy.ArrayIndices = cloneLongLocalSyntaxOperands(e.ArrayIndices)
	if e.Call != nil {
		call := cloneLongLocalItems([]syntax.Item{*e.Call})
		copy.Call = &call[0]
	}
	return &copy
}

func cloneLongLocalSyntaxOperands(args []*syntax.Expression) []*syntax.Expression {
	out := slices.Clone(args)
	for i := range out {
		out[i] = cloneLongLocalSyntaxOperand(out[i])
	}
	return out
}

func (p longLocalEvidence) retained() longLocalEvidence {
	p.parameters = slices.Clone(p.parameters)
	p.declarations = maps.Clone(p.declarations)
	p.rhs = cloneLongLocalCheckedOperand(p.rhs)
	return p
}

func cloneLongLocalCheckedOperand(e *checkedExpression) *checkedExpression {
	if e == nil {
		return nil
	}
	copy := *e
	copy.left, copy.right = cloneLongLocalCheckedOperand(e.left), cloneLongLocalCheckedOperand(e.right)
	return &copy
}

// Establish the owner of every direct statement in the frozen snapshot
// before testing either RHS shape or consulting checked/retained claims.
func (m *boundModule) longLocalOrigins() (map[source.Span]longLocalEvidence, error) {
	if m.original == nil || !m.original.longLocalModule.Source.IsValid() {
		return nil, nil
	}
	module := m.original.longLocalModule
	if module.Source != m.source {
		return nil, unsupported("local Long result evidence has a different source snapshot", source.Span{})
	}
	type directStatement struct {
		procedure, statement *syntax.Item
	}
	statements := make(map[source.Span]directStatement)
	checks := Result{moduleNames: collectDeclarations(projectModule{}, module)}
	for i := range module.Items {
		member := &module.Items[i]
		if retainedModuleDeclaration(*member, module.Source) {
			checks.unknownModuleNames = append(checks.unknownModuleNames, member.Name)
		}
		if member.Kind != syntax.Function && member.Kind != syntax.Sub {
			continue
		}
		begin, end := member.Span.Bounds()
		for j := range member.Body {
			item := &member.Body[j]
			start, stop := item.Span.Bounds()
			if member.Span.Source() != module.Source || item.Span.Source() != module.Source ||
				!item.Span.HasLocation() || start < begin || stop > end || start >= stop {
				return nil, unsupported("local Long result source statement is outside its original procedure", item.Span)
			}
			if _, duplicate := statements[item.Span]; duplicate {
				return nil, unsupported("local Long result source statement is ambiguous", item.Span)
			}
			statements[item.Span] = directStatement{procedure: member, statement: item}
		}
	}

	origins := make(map[source.Span]longLocalEvidence)
	for span, site := range statements {
		if p, ok := checks.longResultLocalOrigin(*site.procedure, *site.statement); ok {
			origins[span] = p
		}
	}
	return origins, nil
}

func (m *boundModule) validateLongLocals(proc *boundProcedure) error {
	origins, err := m.longLocalOrigins()
	if err != nil {
		return err
	}
	expected := make(map[source.Span]int)
	if m.original != nil {
		for _, a := range m.original.checks.Assignments {
			if _, ok := origins[a.Span]; ok {
				return unsupported("local Long result statement also has an Integer assignment fact", a.Span)
			}
		}
		checked := make(map[source.Span]*ValueAssignment)
		for i := range m.original.checks.ValueAssignments {
			a := &m.original.checks.ValueAssignments[i]
			p, ok := origins[a.Span]
			if !ok {
				if a.longResultCopy || !a.FunctionResult && strings.EqualFold(a.TargetType.Text, "Long") && checkedContainsLongResult(a.expression) {
					return unsupported("local Long result fact has no direct source statement", a.Span)
				}
				continue
			}
			if checked[a.Span] != nil || !p.matchesAssignment(a) {
				return unsupported("local Long result statement lacks a unique checked fact", a.Span)
			}
			checked[a.Span] = a
		}
		retained := make(map[source.Span]bool)
		for i := range m.procedures {
			owner := &m.procedures[i]
			for _, record := range owner.longLocals {
				p, ok := origins[record.span]
				if !ok || retained[record.span] || !reflect.DeepEqual(record, p) ||
					owner.id != (boundID{p.header.Span, boundProcedureRole}) || owner.span != p.procedure ||
					owner.result != (boundID{p.header.Span, boundResultRole}) || !slices.Equal(owner.parameters, p.parameters) ||
					checked[p.span] == nil {
					return unsupported("local Long result record disagrees with its original owner or fact", record.span)
				}
				retained[p.span] = true
			}
		}
		for span, p := range origins {
			if !retained[span] {
				return unsupported("local Long result statement is missing its retained record", span)
			}
			if proc.id != (boundID{p.header.Span, boundProcedureRole}) {
				continue
			}
			if proc.span != p.procedure || proc.result != (boundID{p.header.Span, boundResultRole}) || !slices.Equal(proc.parameters, p.parameters) ||
				p.index >= len(proc.operations) || !p.valid(m, proc.operations[p.index].assignment) {
				return unsupported("local Long result lacks its checked Bound assignment", span)
			}
			// p.valid verifies every field of the assignment, including the
			// association. The walker consumes the actual operation only once.
			expected[span] = p.index
		}
	}
	return m.validateLongLocalOps(proc.operations, origins, expected, true, make(map[*boundOperation]bool))
}

// Source spans and actual payload independently require a match. Only direct
// operations may consume either family, regardless of a nested operation index.
func (m *boundModule) validateLongLocalOps(ops []boundOperation, origins map[source.Span]longLocalEvidence,
	expected map[source.Span]int, direct bool, seen map[*boundOperation]bool) error {
	for i := range ops {
		op := &ops[i]
		p, fromSource := origins[op.span]
		a := op.assignment
		fromFact := false
		if a != nil && a.association != nil {
			_, fromFact = origins[a.association.Span]
		}
		if fromSource || fromFact || isBoundLongLocalRead(a) {
			want, ok := expected[op.span]
			if !direct || !ok || want != i || a == nil || a.association == nil || a.association.Span != p.span ||
				*op != (boundOperation{span: p.span, assignment: a}) {
				return unsupported("local Long result operation has no unique direct source witness", op.span)
			}
			delete(expected, op.span)
		}
		if op.branch != nil || op.loop != nil || op.doWhile != nil {
			if seen[op] {
				return unsupported("repeated structured operation in local result validation", op.span)
			}
			seen[op] = true
		}
		if b := op.branch; b != nil {
			if err := m.validateLongLocalOps(b.then, origins, expected, false, seen); err != nil {
				return err
			}
			if err := m.validateLongLocalOps(b.otherwise, origins, expected, false, seen); err != nil {
				return err
			}
		}
		if op.loop != nil {
			if err := m.validateLongLocalOps(op.loop.body, origins, expected, false, seen); err != nil {
				return err
			}
		}
		if op.doWhile != nil {
			if err := m.validateLongLocalOps(op.doWhile.body, origins, expected, false, seen); err != nil {
				return err
			}
		}
	}
	if direct {
		for span := range expected {
			return unsupported("missing local Long result operation", span)
		}
	}
	return nil
}

func isBoundLongLocalRead(a *boundAssignment) bool {
	if a == nil {
		return false
	}
	if a.association != nil && a.association.longResultCopy {
		return true
	}
	return a.target.id.role == boundLocalRole && a.target.typ == "Long" && boundLongResult(&a.value)
}

func checkedContainsLongResult(e *checkedExpression) bool {
	return e != nil && (e.result.role == boundResultRole && e.typ == "Long" ||
		checkedContainsLongResult(e.left) || checkedContainsLongResult(e.right) || checkedContainsLongResult(e.operand))
}
