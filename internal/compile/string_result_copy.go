package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// A bare String Function result copied to a distinct local has a dedicated
// source witness. The result and procedure share a name token but never a role.
type stringResultCopyEvidence struct {
	owner, result, formal, local  boundID
	procedure, statement          source.Span
	header, resultType            syntax.Atom
	formalName, formalType        syntax.Atom
	passing, localName, localType syntax.Atom
	target, value                 syntax.Atom
	private                       bool
	sourceIndex, operationIndex   int
}

func stringResultCopyShape(proc, item syntax.Item) bool {
	return proc.Kind == syntax.Function && scalarDeclaration(proc) && resultLocationKnown(proc) &&
		strings.EqualFold(proc.Type.Text, "String") && len(proc.Parameters) == 1 &&
		requiredScalarByVal(proc.Parameters[0]) && strings.EqualFold(proc.Parameters[0].Type.Text, "String") &&
		item.Kind == syntax.Assignment && syntax.IsPlainIdentifier(item.Name.Text) &&
		syntax.IsPlainIdentifier(item.Value.Text) && item.LiteralKind == 0 && item.Expression == nil &&
		item.Arithmetic == nil && item.Comparison == nil && item.Qualifier == (syntax.Atom{}) &&
		item.Member == (syntax.Atom{}) && len(item.Indices) == 0 && !item.ArrayAccessSpan.HasLocation() &&
		item.ArrayBounds == (syntax.Atom{}) && len(item.ArrayDimensions) == 0 && !item.DynamicArrayDeclaration &&
		!item.Preserve && len(item.Arguments) == 0 && !item.ArgumentsKnown && len(item.Body) == 0 &&
		len(item.Alternative) == 0 && item.Condition == nil && item.Case == nil && item.Else == (syntax.Atom{}) &&
		item.End == (syntax.Atom{}) && !item.ElseIf && item.For == nil && item.Private == false &&
		len(item.Parameters) == 0 && item.PassingMode == syntax.UnknownPassingMode && item.Passing == (syntax.Atom{}) &&
		item.Optional == (syntax.Atom{}) && item.ParamArray == (syntax.Atom{}) && item.Type == (syntax.Atom{}) && !item.SimpleType &&
		(item.Grammar == "assignment_statement" || item.Grammar == "let_statement") &&
		!strings.EqualFold(item.Name.Text, proc.Name.Text) &&
		strings.EqualFold(item.Value.Text, proc.Name.Text)
}

func (r *Result) stringResultCopySource(proc, item syntax.Item) (stringResultCopyEvidence, bool) {
	var p stringResultCopyEvidence
	if !stringResultCopyShape(proc, item) {
		return p, false
	}
	key := strings.ToLower(proc.Name.Text)
	defs := r.moduleNames.procedures[key]
	if len(defs) != 1 || defs[0].Name != proc.Name || defs[0].Type != proc.Type || defs[0].Span != proc.Span ||
		defs[0].Kind != syntax.Function || defs[0].Private != proc.Private || len(r.moduleNames.variables[key]) != 0 {
		return p, false
	}
	for _, name := range r.unknownModuleNames {
		if name.Span.Source() == proc.Span.Source() && strings.EqualFold(name.Text, proc.Name.Text) {
			return p, false
		}
	}

	formal := proc.Parameters[0]
	uniqueFormal, ok := copyUniqueDeclaration(proc, formal.Name.Text)
	if !ok || !reflect.DeepEqual(uniqueFormal, formal) {
		return p, false
	}
	local, ok := copyUniqueDeclaration(proc, item.Name.Text)
	if !ok || local.Kind != syntax.Local || !strings.EqualFold(local.Type.Text, "String") ||
		local.PassingMode != syntax.UnknownPassingMode || local.Passing != (syntax.Atom{}) ||
		local.Optional != (syntax.Atom{}) || local.Value != (syntax.Atom{}) ||
		local.ParamArray != (syntax.Atom{}) || len(local.ArrayDimensions) != 0 || local.DynamicArrayDeclaration ||
		local.ArrayBounds != (syntax.Atom{}) {
		return p, false
	}

	src := proc.Span.Source()
	begin, end := proc.Span.Bounds()
	stmt, stop := item.Span.Bounds()
	formalStart, formalEnd := formal.Span.Bounds()
	formalNameStart, _ := formal.Name.Span.Bounds()
	_, formalNameEnd := formal.Name.Span.Bounds()
	_, headerEnd := proc.Type.Span.Bounds()
	localStart, localEnd := local.Span.Bounds()
	_, localNameEnd := local.Name.Span.Bounds()
	targetStart, targetEnd := item.Name.Span.Bounds()
	valueStart, valueEnd := item.Value.Span.Bounds()
	if !proc.Span.HasLocation() || item.Span.Source() != src || stmt < headerEnd || stop > end ||
		formal.Span.Source() != src || formalStart < begin || formalEnd > headerEnd ||
		local.Span.Source() != src || localStart < headerEnd || localEnd > stmt ||
		!longLocalToken(src, proc.Name, begin, formalStart) || !longLocalToken(src, formal.Passing, formalStart, formalNameStart) ||
		!longLocalToken(src, formal.Name, formalStart, formalEnd) || !longLocalToken(src, formal.Type, formalNameEnd, formalEnd) ||
		!longLocalToken(src, proc.Type, formalEnd, stmt) || !longLocalToken(src, local.Name, localStart, localEnd) ||
		!longLocalToken(src, local.Type, localNameEnd, localEnd) || !longLocalToken(src, item.Name, stmt, stop) ||
		!longLocalToken(src, item.Value, targetEnd, stop) || targetEnd > valueStart || valueEnd > stop {
		return p, false
	}
	for _, atom := range []syntax.Atom{local.Name, local.Type} {
		if atom.Span.Source() != src {
			return p, false
		}
	}
	for _, atom := range []syntax.Atom{formal.Passing, formal.Name, formal.Type} {
		if atom.Span.Source() != src {
			return p, false
		}
	}
	if !strings.EqualFold(strings.TrimSpace(src.Text()[stmt:targetStart]), "") &&
		!strings.EqualFold(strings.TrimSpace(src.Text()[stmt:targetStart]), "Let") {
		return p, false
	}
	between := src.Text()[targetEnd:valueStart]
	if strings.Count(between, "=") != 1 || strings.TrimSpace(strings.Replace(between, "=", "", 1)) != "" {
		return p, false
	}
	if tail := strings.TrimSpace(src.Text()[valueEnd:stop]); tail != "" && !strings.HasPrefix(tail, "'") {
		return p, false
	}

	direct, ordinal := false, 0
	for i, raw := range proc.Body {
		if raw.Span == item.Span {
			if direct || !reflect.DeepEqual(raw, item) {
				return p, false
			}
			direct, p.sourceIndex, p.operationIndex = true, i, ordinal
		}
		if raw.Kind != syntax.Local {
			ordinal++
		}
	}
	if !direct {
		return p, false
	}

	p.owner = boundID{proc.Name.Span, boundProcedureRole}
	p.result = boundID{proc.Name.Span, boundResultRole}
	p.formal = boundID{formal.Name.Span, boundParameterRole}
	p.local = boundID{local.Name.Span, boundLocalRole}
	p.procedure, p.statement, p.private = proc.Span, item.Span, proc.Private
	p.header, p.resultType = proc.Name, proc.Type
	p.formalName, p.formalType, p.passing = formal.Name, formal.Type, formal.Passing
	p.localName, p.localType, p.target, p.value = local.Name, local.Type, item.Name, item.Value
	return p, true
}

func (p stringResultCopyEvidence) assignment() ValueAssignment {
	leaf := &checkedExpression{kind: syntax.NameExpression, site: p.value, declaration: p.header,
		result: p.result, typ: "String"}
	return ValueAssignment{Span: p.statement, Target: p.target, Declaration: p.localName, TargetType: p.localType,
		Value: p.value, SourceDeclaration: p.header, SourceType: "String", expression: leaf}
}

func (r *Result) stringResultCopyAssignment(proc, item syntax.Item) (ValueAssignment, bool) {
	p, ok := r.stringResultCopySource(proc, item)
	if !ok {
		return ValueAssignment{}, false
	}
	return p.assignment(), true
}

func retainStringResultCopies(dst *boundSourceEvidence) {
	for _, proc := range dst.module.Items {
		for _, item := range proc.Body {
			p, ok := dst.checks.stringResultCopySource(proc, item)
			if !ok || !uniqueStringResultMember(dst.module, proc) {
				continue
			}
			count := 0
			for _, a := range dst.checks.ValueAssignments {
				if a.Span == item.Span && reflect.DeepEqual(a, p.assignment()) {
					count++
				}
			}
			if count == 1 {
				if dst.stringResultCopies == nil {
					dst.stringResultCopies = make(map[source.Span]stringResultCopyEvidence)
				}
				dst.stringResultCopies[p.statement] = p
			}
		}
	}
}

func (m *boundModule) bindStringResultCopy(proc, item syntax.Item, a *ValueAssignment) *boundAssignment {
	if m.original == nil || m.original.module.Source != m.source || proc.Span.Source() != m.source || a == nil {
		return nil
	}
	p, ok := m.original.checks.stringResultCopySource(proc, item)
	retained, exists := m.original.stringResultCopies[item.Span]
	if !ok || !exists || p != retained || !uniqueStringResultMember(m.original.module, proc) ||
		!reflect.DeepEqual(*a, p.assignment()) {
		return nil
	}
	originalSymbols := boundSymbols(m.original.module)
	for _, id := range []boundID{p.owner, p.result, p.formal, p.local} {
		symbol, exists := m.symbols[id]
		expected, known := originalSymbols[id]
		if !exists || !known || !reflect.DeepEqual(symbol, expected) || symbol.owner != p.owner {
			return nil
		}
	}
	owner := m.symbols[p.owner]
	result := m.symbols[p.result]
	formal := m.symbols[p.formal]
	local := m.symbols[p.local]
	if owner.kind != syntax.Function || owner.private != p.private || owner.name != p.header || owner.typ != p.resultType ||
		result.kind != syntax.Function || result.name != p.header || result.typ != p.resultType ||
		formal.kind != syntax.Local || formal.name != p.formalName || formal.typ != p.formalType ||
		formal.passing != p.passing || formal.passingMode != syntax.ByVal ||
		local.kind != syntax.Local || local.name != p.localName || local.typ != p.localType ||
		boundStorage(m.symbols, p.localName) != p.local {
		return nil
	}
	return &boundAssignment{
		target:      boundLocation{id: p.local, site: p.target, typ: "String"},
		value:       boundValue{site: p.value, typ: "String", declaration: p.result},
		association: a, conversion: letConversion{"String", "String"},
	}
}

func isBoundStringResultCopy(a *boundAssignment, header syntax.Atom) bool {
	return a != nil && a.target.id.role == boundLocalRole && a.target.typ == "String" &&
		a.association != nil && !a.association.FunctionResult && a.association.SourceDeclaration == header &&
		a.association.SourceType == "String" && a.association.expression != nil &&
		a.association.expression.kind == syntax.NameExpression && a.association.expression.site == a.association.Value &&
		a.association.expression.declaration == header && a.association.expression.result == (boundID{header.Span, boundResultRole}) &&
		a.value.declaration == (boundID{header.Span, boundResultRole}) && a.value.typ == "String" &&
		a.value.site == a.association.Value && a.value.binary == nil && a.value.group == nil && a.value.call == nil &&
		a.value.unary == nil && a.value.array == nil && a.value.intrinsic == 0 &&
		a.conversion == (letConversion{"String", "String"}) && a.integer == nil
}

// Verify both source-to-operation and operation-to-source directions. This is
// called before the visited shortcut and again at the actual function/slot edge.
func (m *boundModule) validateStringResultCopyPreparation(proc *boundProcedure) error {
	fail := func(site source.Span) error {
		return unsupported("String result copy lacks its unique direct source, checked fact and Bound operation", site)
	}
	if m.original == nil || m.original.module.Source != m.source {
		for _, op := range proc.operations {
			if op.assignment != nil && isBoundStringResultCopy(op.assignment, m.symbols[proc.id].name) {
				return fail(op.span)
			}
		}
		return nil
	}
	var raw *syntax.Item
	for i := range m.original.module.Items {
		candidate := &m.original.module.Items[i]
		if (boundID{candidate.Name.Span, boundProcedureRole}) == proc.id {
			if raw != nil {
				return fail(candidate.Span)
			}
			raw = candidate
		}
	}
	if raw == nil {
		return fail(proc.span)
	}
	proofs := make(map[source.Span]stringResultCopyEvidence)
	for sourceIndex, item := range raw.Body {
		p, ok := m.original.checks.stringResultCopySource(*raw, item)
		if !ok {
			continue
		}
		if p.owner != proc.id || p.procedure != proc.span || p.sourceIndex != sourceIndex ||
			p.result != proc.result || len(proc.parameters) != 1 || p.formal != proc.parameters[0] ||
			p.operationIndex >= len(proc.operations) || !uniqueStringResultMember(m.original.module, *raw) {
			return fail(item.Span)
		}
		if _, exists := proofs[p.statement]; exists {
			return fail(p.statement)
		}
		retained, exists := m.original.stringResultCopies[p.statement]
		if !exists || retained != p {
			return fail(p.statement)
		}
		var checked *ValueAssignment
		for i := range m.original.checks.ValueAssignments {
			candidate := &m.original.checks.ValueAssignments[i]
			if candidate.Span == p.statement {
				if checked != nil {
					return fail(p.statement)
				}
				checked = candidate
			}
		}
		if checked == nil || !reflect.DeepEqual(*checked, p.assignment()) {
			return fail(p.statement)
		}
		expected := m.bindStringResultCopy(*raw, item, checked)
		op := proc.operations[p.operationIndex]
		if expected == nil || op.span != p.statement || !reflect.DeepEqual(op.assignment, expected) ||
			op.call != nil || op.jump != nil || op.label != nil || op.branch != nil || op.loop != nil ||
			op.doWhile != nil || op.exit != nil || op.redim != nil {
			return fail(p.statement)
		}
		proofs[p.statement] = p
	}
	for span, p := range m.original.stringResultCopies {
		if p.owner == proc.id {
			if proof, ok := proofs[span]; !ok || proof != p {
				return fail(span)
			}
		}
	}
	var walk func([]boundOperation, bool) error
	walk = func(ops []boundOperation, direct bool) error {
		for index, op := range ops {
			if isBoundStringResultCopy(op.assignment, raw.Name) {
				p, ok := proofs[op.span]
				if !ok || !direct || p.operationIndex != index || p.statement != op.span {
					return fail(op.span)
				}
			}
			if op.branch != nil {
				if err := walk(op.branch.then, false); err != nil {
					return err
				}
				if err := walk(op.branch.otherwise, false); err != nil {
					return err
				}
			}
			if op.loop != nil {
				if err := walk(op.loop.body, false); err != nil {
					return err
				}
			}
			if op.doWhile != nil {
				if err := walk(op.doWhile.body, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(proc.operations, true); err != nil {
		return err
	}
	return nil
}
