package compile

import (
	"reflect"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// This value-only witness is independent of assignment pointers and Bound
// symbols. Only a bare Public formal read into a preceding String local uses it.
type publicStringCopyEvidence struct {
	owner, parameter, destination boundID
	procedure, statement          source.Span
	header, resultType            syntax.Atom
	formalName, formalType        syntax.Atom
	passing, localName, localType syntax.Atom
	target, value                 syntax.Atom
	formalIndex                   int
	sourceIndex, operationIndex   int
}

func publicStringFormalName(proc syntax.Item, name string) bool {
	for _, formal := range proc.Parameters {
		if strings.EqualFold(formal.Name.Text, name) && strings.EqualFold(formal.Type.Text, "String") {
			return true
		}
	}
	return false
}

// Mirror existing executable Public profiles; this read adds no new signature
// or entry/callee restriction. In particular, one String -> Long stays callable.
func publicStringCopyProfile(proc syntax.Item) bool {
	if proc.Kind != syntax.Function || proc.Private || !scalarDeclaration(proc) || !resultLocationKnown(proc) {
		return false
	}
	if stringLongFunctionSignature(proc) {
		return true
	}
	return len(proc.Parameters) == 1 && requiredScalarByVal(proc.Parameters[0]) &&
		strings.EqualFold(proc.Parameters[0].Type.Text, "String") &&
		(strings.EqualFold(proc.Type.Text, "Long") || strings.EqualFold(proc.Type.Text, "String") || strings.EqualFold(proc.Type.Text, "Double"))
}

// Count all declarations, including later arrays. Do not reuse or widen the
// shared LHS lookup: a formal is a source here, never a new writable target.
func copyUniqueDeclaration(proc syntax.Item, name string) (syntax.Item, bool) {
	var found syntax.Item
	count := 0
	for _, d := range proc.Parameters {
		if strings.EqualFold(d.Name.Text, name) {
			found, count = d, count+1
		}
	}
	for _, d := range proc.Body {
		if syntax.UnverifiedScope(d) {
			return syntax.Item{}, false
		}
		if d.Kind == syntax.Local && strings.EqualFold(d.Name.Text, name) {
			found, count = d, count+1
		}
	}
	return found, count == 1 && scalarDeclaration(found)
}

func publicStringCopyShape(proc, item syntax.Item) bool {
	return publicStringCopyProfile(proc) && item.Kind == syntax.Assignment && syntax.IsPlainIdentifier(item.Name.Text) &&
		syntax.IsPlainIdentifier(item.Value.Text) && item.LiteralKind == 0 && item.Expression == nil && item.Arithmetic == nil &&
		item.Comparison == nil && item.Qualifier == (syntax.Atom{}) && item.Member == (syntax.Atom{}) &&
		len(item.Indices) == 0 && !item.ArrayAccessSpan.HasLocation() && len(item.Body) == 0 && len(item.Alternative) == 0 &&
		!strings.EqualFold(item.Name.Text, proc.Name.Text)
}

func stringCopyFormalIndex(proc, item syntax.Item) int {
	formalIndex := -1
	for i, formal := range proc.Parameters {
		if strings.EqualFold(formal.Name.Text, item.Value.Text) {
			if formalIndex != -1 || !requiredScalarByVal(formal) || !strings.EqualFold(formal.Type.Text, "String") {
				return -1
			}
			formalIndex = i
		}
	}
	return formalIndex
}

// Validate the selected declarations without choosing either one.
func publicStringCopySite(proc, item, formal, local syntax.Item) (directStatementPosition, bool) {
	if !strings.EqualFold(local.Type.Text, "String") || local.PassingMode != syntax.UnknownPassingMode ||
		local.Passing != (syntax.Atom{}) || local.Optional != (syntax.Atom{}) || local.Value != (syntax.Atom{}) {
		return directStatementPosition{}, false
	}
	src := proc.Span.Source()
	begin, end := proc.Span.Bounds()
	stmt, stop := item.Span.Bounds()
	_, headerNameEnd := proc.Name.Span.Bounds()
	_, headerEnd := proc.Type.Span.Bounds()
	formalStart, formalEnd := formal.Span.Bounds()
	formalNameStart, _ := formal.Name.Span.Bounds()
	_, formalNameEnd := formal.Name.Span.Bounds()
	_, targetEnd := item.Name.Span.Bounds()
	if !proc.Span.HasLocation() || item.Span.Source() != src || stmt < headerEnd || stop > end ||
		formal.Span.Source() != src || formalStart < headerNameEnd || formalEnd > headerEnd ||
		!longLocalToken(src, proc.Name, begin, formalStart) || !longLocalToken(src, proc.Type, formalEnd, stmt) ||
		!longLocalToken(src, formal.Passing, formalStart, formalNameStart) ||
		!longLocalToken(src, formal.Name, formalStart, formalEnd) || !longLocalToken(src, formal.Type, formalNameEnd, formalEnd) ||
		!longLocalToken(src, item.Name, stmt, stop) || !longLocalToken(src, item.Value, targetEnd, stop) {
		return directStatementPosition{}, false
	}
	localStart, localEnd := local.Span.Bounds()
	_, localNameEnd := local.Name.Span.Bounds()
	if local.Span.Source() != src || localStart < headerEnd || localEnd > stmt ||
		!longLocalToken(src, local.Name, localStart, localEnd) || !longLocalToken(src, local.Type, localNameEnd, localEnd) {
		return directStatementPosition{}, false
	}
	direct, preceding := false, false
	var position directStatementPosition
	ordinal := 0
	for index, raw := range proc.Body {
		if raw.Kind == syntax.Local {
			if !direct && raw.Span == local.Span && raw.Name == local.Name && raw.Type == local.Type {
				preceding = true
			}
			continue
		}
		if raw.Span == item.Span {
			if direct || !reflect.DeepEqual(raw, item) {
				return directStatementPosition{}, false
			}
			direct, position = true, directStatementPosition{sourceIndex: index, ordinal: ordinal}
		}
		ordinal++
	}
	return position, direct && preceding
}

func publicStringCopySource(proc, item syntax.Item) (publicStringCopyEvidence, bool) {
	if !publicStringCopyShape(proc, item) {
		return publicStringCopyEvidence{}, false
	}
	formalIndex := stringCopyFormalIndex(proc, item)
	if formalIndex < 0 {
		return publicStringCopyEvidence{}, false
	}
	formal := proc.Parameters[formalIndex]
	uniqueFormal, ok := copyUniqueDeclaration(proc, formal.Name.Text)
	if !ok || uniqueFormal.Name != formal.Name || uniqueFormal.Type != formal.Type || uniqueFormal.Passing != formal.Passing {
		return publicStringCopyEvidence{}, false
	}
	local, ok := copyUniqueDeclaration(proc, item.Name.Text)
	if !ok {
		return publicStringCopyEvidence{}, false
	}
	position, ok := publicStringCopySite(proc, item, formal, local)
	if !ok {
		return publicStringCopyEvidence{}, false
	}
	p := publicStringCopyEvidence{sourceIndex: position.sourceIndex, operationIndex: position.ordinal}
	p.owner, p.parameter, p.destination = boundID{proc.Name.Span, boundProcedureRole}, boundID{formal.Name.Span, boundParameterRole}, boundID{local.Name.Span, boundLocalRole}
	p.procedure, p.statement, p.header, p.resultType = proc.Span, item.Span, proc.Name, proc.Type
	p.formalName, p.formalType, p.passing = formal.Name, formal.Type, formal.Passing
	p.localName, p.localType, p.target, p.value, p.formalIndex = local.Name, local.Type, item.Name, item.Value, formalIndex
	return p, true
}

func (p publicStringCopyEvidence) assignment() ValueAssignment {
	return ValueAssignment{Span: p.statement, Target: p.target, Declaration: p.localName, TargetType: p.localType,
		Value: p.value, SourceDeclaration: p.formalName, SourceType: "String"}
}

func (r *Result) checkedPublicStringCopyFormal(proc, item, local syntax.Item) (syntax.Item, bool) {
	if !publicStringCopyShape(proc, item) {
		return syntax.Item{}, false
	}
	var formal syntax.Item
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, item.Value.Text) {
			formal = parameter
			break
		}
	}
	if !requiredScalarByVal(formal) || !strings.EqualFold(formal.Type.Text, "String") {
		return syntax.Item{}, false
	}
	// Check collisions without replacing the formal or local selected above.
	uniqueFormal, ok := copyUniqueDeclaration(proc, formal.Name.Text)
	if !ok || !reflect.DeepEqual(uniqueFormal, formal) {
		return syntax.Item{}, false
	}
	declared, ok := copyUniqueDeclaration(proc, item.Name.Text)
	if !ok || !reflect.DeepEqual(declared, local) {
		return syntax.Item{}, false
	}
	if _, ok := publicStringCopySite(proc, item, formal, local); !ok {
		return syntax.Item{}, false
	}
	defs := r.moduleNames.procedures[strings.ToLower(proc.Name.Text)]
	if len(defs) != 1 || defs[0].Name != proc.Name || defs[0].Span != proc.Span || defs[0].Private != proc.Private ||
		len(r.moduleNames.variables[strings.ToLower(proc.Name.Text)]) != 0 {
		return syntax.Item{}, false
	}
	for _, name := range r.unknownModuleNames {
		if strings.EqualFold(name.Text, proc.Name.Text) {
			return syntax.Item{}, false
		}
	}
	return formal, true
}

func (p publicStringCopyEvidence) read() declaredRead {
	return declaredRead{
		use:         p.value,
		declaration: longLocalDeclaration{id: p.parameter, name: p.formalName, typ: p.formalType, passing: p.passing},
		owner:       p.owner,
		typ:         "String",
	}
}

func (p publicStringCopyEvidence) matchesSymbols(actual, original map[boundID]boundSymbol) bool {
	for _, id := range []boundID{p.owner, {p.header.Span, boundResultRole}, p.parameter, p.destination} {
		symbol, exists := actual[id]
		expected, known := original[id]
		if !exists || !known || symbol.owner != p.owner || !sameBoundSymbol(symbol, expected) {
			return false
		}
	}
	return true
}

// Value equality preserves the snapshot in each ID and atom. Compare array
// bounds elementwise while preserving the distinction between nil and empty.
func sameBoundSymbol(actual, original boundSymbol) bool {
	return actual.id == original.id && actual.name == original.name && actual.typ == original.typ &&
		actual.owner == original.owner && actual.kind == original.kind && actual.passingMode == original.passingMode &&
		actual.passing == original.passing && actual.optional == original.optional && actual.defaultValue == original.defaultValue &&
		actual.paramArray == original.paramArray && actual.arrayBounds == original.arrayBounds &&
		actual.private == original.private && actual.dynamicArray == original.dynamicArray &&
		(actual.arrayDimensions == nil) == (original.arrayDimensions == nil) &&
		slices.Equal(actual.arrayDimensions, original.arrayDimensions)
}

func (p publicStringCopyEvidence) matchesRetained(original *boundSourceEvidence) bool {
	if original.publicCopies[p.statement] != p {
		return false
	}
	return p.matchingFacts(original.checks.ValueAssignments) == 1
}

func (p publicStringCopyEvidence) matchingFacts(facts []ValueAssignment) int {
	expected := p.assignment()
	count := 0
	for _, fact := range facts {
		if fact.Span == p.statement && fact == expected {
			count++
		}
	}
	return count
}

// Retain source-derived values and a separate checked value copy, never the
// mutable association pointer subsequently held by a Bound assignment.
func retainPublicStringCopies(dst *boundSourceEvidence) {
	for _, proc := range dst.module.Items {
		for _, item := range proc.Body {
			p, ok := publicStringCopySource(proc, item)
			if !ok || !uniqueStringResultMember(dst.module, proc) {
				continue
			}
			if p.matchingFacts(dst.checks.ValueAssignments) == 1 {
				if dst.publicCopies == nil {
					dst.publicCopies = make(map[source.Span]publicStringCopyEvidence)
				}
				dst.publicCopies[p.statement] = p
			}
		}
	}
}

// The frozen owner is looked up by its declaration ID, independently of
// the caller's normalized procedure and of any retained proof map.
func originalProcedureAt(module syntax.Module, id boundID) (proc, duplicate *syntax.Item) {
	for i := range module.Items {
		item := &module.Items[i]
		if (boundID{item.Name.Span, boundProcedureRole}) == id {
			if proc != nil {
				return nil, item
			}
			proc = item
		}
	}
	return proc, nil
}

func (m *boundModule) bindPublicStringCopy(owner *boundProcedure, proc, item syntax.Item, actual *ValueAssignment) *boundAssignment {
	if m.original == nil || m.original.module.Source != m.source || proc.Span.Source() != m.source || actual == nil {
		return nil
	}
	raw, _ := originalProcedureAt(m.original.module, owner.id)
	if raw == nil || !uniqueStringResultMember(m.original.module, *raw) {
		return nil
	}
	// Resolve the read from the retained statement. The live statement must
	// independently agree with it before its checked association can bind.
	var p publicStringCopyEvidence
	for _, original := range raw.Body {
		if original.Kind == syntax.Local || original.Span != item.Span {
			continue
		}
		proof, ok := publicStringCopySource(*raw, original)
		if !ok || !reflect.DeepEqual(original, item) {
			return nil
		}
		p = proof
		break
	}
	if p.owner != owner.id || !p.matchesRetained(m.original) || !p.matchesSymbols(m.symbols, boundSymbols(m.original.module)) {
		return nil
	}
	value, ok := p.bindFormalRead(m, owner, proc, actual)
	if !ok {
		return nil
	}
	dst := typedResultDestination{p.owner, longLocalDeclaration{id: p.destination, name: p.localName, typ: p.localType}, p.target}
	return dst.bindLet(m, actual, value)
}

func (p publicStringCopyEvidence) bindFormalRead(m *boundModule, owner *boundProcedure, proc syntax.Item, actual *ValueAssignment) (boundValue, bool) {
	if *actual != p.assignment() || owner.id != p.owner || owner.span != p.procedure ||
		owner.result != (boundID{p.header.Span, boundResultRole}) ||
		p.parameter.role != boundParameterRole {
		return boundValue{}, false
	}
	return p.read().bindStorage(m.symbols, owner, &proc, p.formalIndex, actual.Value, actual.SourceDeclaration, actual.SourceType)
}

func (p publicStringCopyEvidence) matchesOperation(op boundOperation) bool {
	a := op.assignment
	return op.span == p.statement && a != nil && a.association != nil && *a.association == p.assignment() &&
		a.target.id == p.destination && a.target.site == p.target && a.target.typ == "String" && a.target.array == nil &&
		p.read().matchesBoundLeaf(a.value) && a.conversion == (letConversion{"String", "String"}) &&
		a.integer == nil && op.call == nil && op.branch == nil && op.loop == nil && op.doWhile == nil &&
		op.jump == nil && op.label == nil && op.exit == nil && op.redim == nil && op.target == (boundID{})
}

func (m *boundModule) isPublicStringCopyFact(owner boundID, fact ValueAssignment) bool {
	if fact.FunctionResult || fact.longResultCopy || fact.SourceType != "String" ||
		basicLocalType(fact.TargetType.Text) != "String" || fact.expression != nil || fact.Call != nil ||
		fact.arrayTarget != nil || fact.longLiteral != nil || !syntax.IsPlainIdentifier(fact.Value.Text) {
		return false
	}
	id := boundID{fact.SourceDeclaration.Span, boundParameterRole}
	formal, ok := m.symbols[id]
	return ok && formal.owner == owner && !m.symbols[owner].private
}

// Reconstruct each original direct-body position before actual lowering and
// slot allocation. No marker on a mutable assignment can waive this check.
func (m *boundModule) validatePublicStringCopyPreparation(proc *boundProcedure, checkLocalCopies bool, arithmetic *resultArithmeticPreparation) error {
	fail := func(site source.Span) error {
		return unsupported("Public String copy lacks matching source, checked and Bound evidence", site)
	}
	consumed := make(map[source.Span]publicStringCopyEvidence)
	// The declared pair proves all of its assignments in the closed body.
	// The legacy single-formal copy inventory applies to other procedures.
	declaredPair := m.original != nil && m.original.checks.declaredString.isStringPair(proc.id)
	if m.original != nil {
		raw, duplicate := originalProcedureAt(m.original.module, proc.id)
		if duplicate != nil {
			return fail(duplicate.Span)
		}
		if raw != nil {
			var originalSymbols map[boundID]boundSymbol
			for _, item := range raw.Body {
				p, ok := publicStringCopySource(*raw, item)
				if !ok {
					continue
				}
				if m.original.module.Source != m.source || raw.Span != proc.span ||
					len(raw.Parameters) != len(proc.parameters) ||
					proc.result != (boundID{raw.Name.Span, boundResultRole}) {
					return fail(p.statement)
				}
				for i, formal := range raw.Parameters {
					if proc.parameters[i] != (boundID{formal.Name.Span, boundParameterRole}) {
						return fail(p.statement)
					}
				}
				count := 0
				for _, original := range raw.Body {
					if original.Span == p.statement {
						count++
					}
				}
				if count != 1 || !reflect.DeepEqual(raw.Body[p.sourceIndex], item) ||
					p.operationIndex >= len(proc.operations) || !uniqueStringResultMember(m.original.module, *raw) {
					return fail(p.statement)
				}
				if originalSymbols == nil {
					originalSymbols = boundSymbols(m.original.module)
				}
				if !p.matchesRetained(m.original) || !p.matchesSymbols(m.symbols, originalSymbols) ||
					boundStorage(m.symbols, p.formalName) != p.parameter || boundStorage(m.symbols, p.localName) != p.destination ||
					!p.matchesOperation(proc.operations[p.operationIndex]) {
					return fail(p.statement)
				}
				consumed[p.statement] = p
			}
		}
	}
	// Also reject an unwitnessed bare parameter->local String operation. Group
	// and concatenation controls keep their existing independent value trees.
	localCopies := basicCopyPreparation{module: m, proc: proc}
	if checkLocalCopies {
		localCopies.index()
	}
	var walk func([]boundOperation, bool, []resultArithmeticBranch) error
	walk = func(ops []boundOperation, direct bool, path []resultArithmeticBranch) error {
		for index, op := range ops {
			if a := op.assignment; !declaredPair && a != nil && a.target.array == nil && !m.symbols[proc.id].private && a.target.id.role == boundLocalRole &&
				a.target.typ == "String" && a.value.declaration.role == boundParameterRole {
				p, ok := consumed[op.span]
				if !ok || !direct || p.operationIndex != index || !p.matchesOperation(op) {
					return fail(op.span)
				}
			}
			if checkLocalCopies {
				localCopies.visit(index, op, direct)
			}
			if arithmetic != nil {
				arithmetic.visit(index, op, path, direct)
			}
			if op.branch != nil {
				if err := walk(op.branch.then, false, arithmeticChildForPreparation(arithmetic, path, op, syntax.BlockIf, false)); err != nil {
					return err
				}
				if err := walk(op.branch.otherwise, false, arithmeticChildForPreparation(arithmetic, path, op, syntax.BlockIf, true)); err != nil {
					return err
				}
			}
			if op.loop != nil {
				if err := walk(op.loop.body, false, arithmeticChildForPreparation(arithmetic, path, op, syntax.ForNext, false)); err != nil {
					return err
				}
			}
			if op.doWhile != nil {
				if err := walk(op.doWhile.body, false, arithmeticChildForPreparation(arithmetic, path, op, syntax.DoWhile, false)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(proc.operations, true, nil); err != nil {
		return err
	}
	if m.original == nil {
		return localCopies.finish()
	}
	residualSite := func(site source.Span) source.Span {
		if !site.HasLocation() || site.Source() != m.source {
			return proc.span
		}
		return site
	}
	for _, fact := range m.original.checks.ValueAssignments {
		if !declaredPair && m.isPublicStringCopyFact(proc.id, fact) {
			p, ok := consumed[fact.Span]
			if !ok || fact != p.assignment() {
				return fail(residualSite(fact.Span))
			}
		}
	}
	// Map order does not select the diagnostic when several records are left.
	var first source.Span
	found := false
	for span, p := range m.original.publicCopies {
		if p.owner == proc.id && consumed[span] != p {
			site := residualSite(span)
			start, end := site.Bounds()
			earliest, earliestEnd := first.Bounds()
			if !found || start < earliest || start == earliest && end < earliestEnd {
				first, found = site, true
			}
		}
	}
	if found {
		return fail(first)
	}
	return localCopies.finish()
}
