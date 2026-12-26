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

func stringResultCopySignature(proc syntax.Item) bool {
	return proc.Kind == syntax.Function && scalarDeclaration(proc) && resultLocationKnown(proc) &&
		strings.EqualFold(proc.Type.Text, "String") && len(proc.Parameters) == 1 &&
		requiredScalarByVal(proc.Parameters[0]) && strings.EqualFold(proc.Parameters[0].Type.Text, "String")
}

func stringResultCopyShape(proc, item syntax.Item) bool {
	return stringResultCopySignature(proc) && item.Kind == syntax.Assignment && syntax.IsPlainIdentifier(item.Name.Text) &&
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

// Recover the owner from the normalized original held by this proof pass.
func stringCopyOwner(module syntax.Module, proc syntax.Item) *syntax.Item {
	if module.Source != proc.Span.Source() {
		return nil
	}
	var owner *syntax.Item
	key := strings.ToLower(proc.Name.Text)
	for i := range module.Items {
		member := &module.Items[i]
		if retainedModuleDeclaration(*member, module.Source) && strings.EqualFold(member.Name.Text, proc.Name.Text) {
			return nil
		}
		if strings.ToLower(member.Name.Text) != key {
			continue
		}
		switch member.Kind {
		case syntax.Sub, syntax.ModuleVariable:
			return nil
		case syntax.Function:
			if owner != nil || member.Name != proc.Name || member.Type != proc.Type ||
				member.Span != proc.Span || member.Private != proc.Private {
				return nil
			}
			owner = member
		}
	}
	return owner
}

func (r *Result) stringResultCopySource(proc, item syntax.Item) (stringResultCopyEvidence, bool) {
	var p stringResultCopyEvidence
	if !stringResultCopyShape(proc, item) {
		return p, false
	}
	owner := stringCopyOwner(r.sourceModule, proc)
	if owner == nil {
		return p, false
	}
	proc = *owner
	local, ok := copyUniqueDeclaration(proc, item.Name.Text)
	if !ok {
		return p, false
	}
	position, ok := stringResultCopySite(proc, item, local)
	if !ok {
		return p, false
	}
	item = proc.Body[position.sourceIndex]
	formal := proc.Parameters[0]
	p.owner = boundID{proc.Name.Span, boundProcedureRole}
	p.result = boundID{proc.Name.Span, boundResultRole}
	p.formal = boundID{formal.Name.Span, boundParameterRole}
	p.local = boundID{local.Name.Span, boundLocalRole}
	p.procedure, p.statement, p.private = proc.Span, item.Span, proc.Private
	p.header, p.resultType = proc.Name, proc.Type
	p.formalName, p.formalType, p.passing = formal.Name, formal.Type, formal.Passing
	p.localName, p.localType, p.target, p.value = local.Name, local.Type, item.Name, item.Value
	p.sourceIndex, p.operationIndex = position.sourceIndex, position.ordinal
	return p, true
}

// Validate source admission against a supplied declaration. The checker
// supplies its own binding; source reconstruction supplies an independent one.
func stringResultCopySite(proc, item, local syntax.Item) (directStatementPosition, bool) {
	if !stringResultCopyShape(proc, item) {
		return directStatementPosition{}, false
	}
	formal := proc.Parameters[0]
	uniqueFormal, ok := copyUniqueDeclaration(proc, formal.Name.Text)
	if !ok || !reflect.DeepEqual(uniqueFormal, formal) {
		return directStatementPosition{}, false
	}
	if local.Kind != syntax.Local || !strings.EqualFold(local.Type.Text, "String") ||
		local.PassingMode != syntax.UnknownPassingMode || local.Passing != (syntax.Atom{}) ||
		local.Optional != (syntax.Atom{}) || local.Value != (syntax.Atom{}) ||
		local.ParamArray != (syntax.Atom{}) || len(local.ArrayDimensions) != 0 || local.DynamicArrayDeclaration ||
		local.ArrayBounds != (syntax.Atom{}) {
		return directStatementPosition{}, false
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
		return directStatementPosition{}, false
	}
	for _, atom := range []syntax.Atom{local.Name, local.Type} {
		if atom.Span.Source() != src {
			return directStatementPosition{}, false
		}
	}
	for _, atom := range []syntax.Atom{formal.Passing, formal.Name, formal.Type} {
		if atom.Span.Source() != src {
			return directStatementPosition{}, false
		}
	}
	if !strings.EqualFold(strings.TrimSpace(src.Text()[stmt:targetStart]), "") &&
		!strings.EqualFold(strings.TrimSpace(src.Text()[stmt:targetStart]), "Let") {
		return directStatementPosition{}, false
	}
	between := src.Text()[targetEnd:valueStart]
	if strings.Count(between, "=") != 1 || strings.TrimSpace(strings.Replace(between, "=", "", 1)) != "" {
		return directStatementPosition{}, false
	}
	if tail := strings.TrimSpace(src.Text()[valueEnd:stop]); tail != "" && !strings.HasPrefix(tail, "'") {
		return directStatementPosition{}, false
	}

	return directStatementSite(proc, item)
}

func (p stringResultCopyEvidence) read() typedResultRead {
	return functionResultRead(p.value, p.header, p.resultType, "String")
}

func (p stringResultCopyEvidence) matchesAssignment(a *ValueAssignment) bool {
	return p.read().matchesCopyAssignment(a, p.assignment())
}

func (p stringResultCopyEvidence) assignment() ValueAssignment {
	local := longLocalDeclaration{id: p.local, name: p.localName, typ: p.localType}
	return bareResultCopyProjection(p.statement, p.target, local, p.read())
}

func retainStringResultCopies(dst *boundSourceEvidence) {
	for _, proc := range dst.module.Items {
		for _, item := range proc.Body {
			p, ok := dst.checks.stringResultCopySource(proc, item)
			if !ok || !uniqueStringResultMember(dst.module, proc) {
				continue
			}
			count := 0
			for i := range dst.checks.ValueAssignments {
				a := &dst.checks.ValueAssignments[i]
				if a.Span == item.Span && p.matchesAssignment(a) {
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
		!p.matchesAssignment(a) {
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
		local.kind != syntax.Local || local.name != p.localName || local.typ != p.localType {
		return nil
	}
	value, ok := p.read().bind(m.symbols, a.expression)
	if !ok {
		return nil
	}
	dst := typedResultDestination{p.owner, longLocalDeclaration{id: p.local, name: p.localName, typ: p.localType}, p.target}
	return dst.bindLet(m, a, value)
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

// Attribute a bare String result read to the reached owner using the checked
// declaration or role. A result-role read inside the owner's body also needs
// a witness when the checked declaration points elsewhere.
func stringResultCopyFactInOwner(a *ValueAssignment, proc syntax.Item) bool {
	read := a.expression
	if proc.Kind != syntax.Function || !strings.EqualFold(proc.Type.Text, "String") ||
		a.FunctionResult || a.SourceType != "String" || read == nil || read.kind != syntax.NameExpression {
		return false
	}
	if a.SourceDeclaration == proc.Name || read.declaration == proc.Name ||
		read.result == (boundID{proc.Name.Span, boundResultRole}) {
		return true
	}
	start, end := a.Span.Bounds()
	ownerStart, ownerEnd := proc.Span.Bounds()
	return read.result.role == boundResultRole && a.Span.Source() == proc.Span.Source() &&
		ownerStart <= start && start < end && end <= ownerEnd
}
