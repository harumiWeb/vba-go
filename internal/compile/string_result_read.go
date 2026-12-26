package compile

import (
	"reflect"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// These witnesses are retained independently of the mutable Bound operations
// and their association pointers. Absence is never permission to skip a proof.
type boundSourceEvidence struct {
	module             syntax.Module
	longLocalModule    syntax.Module
	checks             Result
	formalCases        map[boundID][]caseEvidence
	formalCalls        []selectorSourceCall
	publicCopies       map[source.Span]publicStringCopyEvidence
	stringResultCopies map[source.Span]stringResultCopyEvidence
	stringLocals       map[source.Span]stringLocalEvidence
	stringResultWraps  map[source.Span]stringResultWrapEvidence
	trimActuals        map[source.Span]trimActualEvidence
}

func retainBoundSourceEvidence(module syntax.Module, r *Result) *boundSourceEvidence {
	module.NamedStringCandidates = slices.Clone(module.NamedStringCandidates)
	proof := &boundSourceEvidence{module: module, checks: Result{
		sourceModule:       module,
		moduleNames:        r.moduleNames,
		unknownModuleNames: slices.Clone(r.unknownModuleNames),
		ValueAssignments:   slices.Clone(r.ValueAssignments),
		Assignments:        slices.Clone(r.Assignments),
	}}
	proof.checks.moduleNames.literalCandidates = slices.Clone(r.moduleNames.literalCandidates)
	proof.checks.moduleNames.stringTokens = slices.Clone(r.moduleNames.stringTokens)
	retainMixedNamedChecks(&proof.checks, r)
	retainFormalSelectorSource(proof, r)
	retainPublicStringCopies(proof)
	retainStringResultCopies(proof)
	retainStringLocals(proof)
	retainStringResultWraps(proof)
	retainTrimActuals(proof, r)
	// Only modules with one of the two direct syntactic Long shapes need
	// a separate normalized source copy for the Long proof.
	for _, proc := range module.Items {
		for _, item := range proc.Body {
			if longLocalReadSite(proc, item) {
				if !proof.longLocalModule.Source.IsValid() {
					proof.longLocalModule = retainLongLocalModule(module)
				}
				break
			}
		}
	}
	for i := range proof.checks.ValueAssignments {
		a := &proof.checks.ValueAssignments[i]
		if a.longResultCopy || !a.FunctionResult && a.SourceType == "Long" && checkedContainsLongResult(a.expression) {
			a.expression = cloneLongLocalCheckedOperand(a.expression)
		} else if a.FunctionResult && strings.EqualFold(a.TargetType.Text, "String") && a.expression != nil {
			// The finite contract has at most two binary levels. Retain all five
			// nodes independently of the association consumed by Bound.
			a.expression = cloneStringResultFact(a.expression, 2)
		} else if _, ok := proof.stringResultCopies[a.Span]; ok {
			a.expression = cloneStringResultFact(a.expression, 0)
		} else if _, ok := proof.stringLocals[a.Span]; ok {
			a.expression = cloneStringResultFact(a.expression, 1)
		} else if _, ok := proof.stringResultWraps[a.Span]; ok {
			a.expression = cloneStringResultFact(a.expression, 2)
		}
	}
	return proof
}

// Copy only the depth admitted by the finite String result contracts.
func cloneStringResultFact(e *checkedExpression, depth int) *checkedExpression {
	if e == nil {
		return nil
	}
	copy := new(*e)
	if depth > 0 {
		copy.left = cloneStringResultFact(e.left, depth-1)
		copy.right = cloneStringResultFact(e.right, depth-1)
	}
	return copy
}

// Run at the actual lowering boundary, including direct prepare helpers. The
// source body determines every operation's ancestry and ordinal; a source span
// by itself cannot prove that an operation still occupies its author's place.
func (m *boundModule) validateStringResultPreparation(p *boundProcedure) error {
	fail := func(span source.Span) error {
		return unsupported("String result preparation lacks matching source, checked and Bound evidence", span)
	}
	if m.original == nil || m.original.module.Source != m.source {
		return fail(p.span)
	}
	var proc *syntax.Item
	for i := range m.original.module.Items {
		item := &m.original.module.Items[i]
		if item.Kind == syntax.Function && (boundID{item.Name.Span, boundProcedureRole}) == p.id {
			if proc != nil {
				return fail(p.span)
			}
			proc = item
		}
	}
	if proc == nil {
		return fail(p.span)
	}
	if err := m.validateStringLocalPreparation(p); err != nil {
		return err
	}
	if !strings.EqualFold(proc.Type.Text, "String") {
		return nil
	}
	if p.span != proc.Span || p.result != (boundID{proc.Name.Span, boundResultRole}) || len(p.parameters) != len(proc.Parameters) {
		return fail(p.span)
	}
	for i, formal := range proc.Parameters {
		if p.parameters[i] != (boundID{formal.Name.Span, boundParameterRole}) {
			return fail(formal.Name.Span)
		}
	}
	// Compare the complete declaration records, including role, owner, type,
	// passing mode and source snapshot; no invented same-span local is a result.
	originalSymbols := boundSymbols(m.original.module)
	for id, symbol := range originalSymbols {
		if symbol.owner == p.id && !reflect.DeepEqual(m.symbols[id], symbol) {
			return fail(symbol.name.Span)
		}
	}
	for id, symbol := range m.symbols {
		if symbol.owner == p.id {
			if _, ok := originalSymbols[id]; !ok {
				return fail(symbol.name.Span)
			}
		}
	}
	var walk func([]syntax.Item, []boundOperation) error
	walk = func(items []syntax.Item, ops []boundOperation) error {
		index := 0
		for _, item := range items {
			if item.Kind == syntax.Local {
				continue
			}
			if index >= len(ops) || ops[index].span != item.Span {
				return fail(item.Span)
			}
			op := ops[index]
			index++
			// An operation must not hide a second payload that lowerOperations
			// might select instead of the one matched to the source statement.
			payloads := 0
			for _, present := range []bool{op.assignment != nil, op.call != nil, op.jump != nil, op.label != nil, op.branch != nil, op.loop != nil, op.doWhile != nil, op.exit != nil, op.redim != nil} {
				if present {
					payloads++
				}
			}
			if payloads != 1 {
				return fail(item.Span)
			}
			switch item.Kind {
			case syntax.SingleCase:
				if item.Case == nil || op.branch == nil || op.branch.elseSite != item.Else || op.branch.endSite != item.End {
					return fail(item.Span)
				}
				if err := walk(item.Body, op.branch.then); err != nil {
					return err
				}
				if err := walk(item.Alternative, op.branch.otherwise); err != nil {
					return err
				}
			case syntax.BlockIf:
				if op.branch == nil || op.branch.elseSite != item.Else || op.branch.endSite != item.End {
					return fail(item.Span)
				}
				if err := walk(item.Body, op.branch.then); err != nil {
					return err
				}
				if err := walk(item.Alternative, op.branch.otherwise); err != nil {
					return err
				}
			case syntax.ForNext:
				if op.loop == nil {
					return fail(item.Span)
				}
				if err := walk(item.Body, op.loop.body); err != nil {
					return err
				}
			case syntax.DoWhile, syntax.DoUntil:
				if op.doWhile == nil || op.doWhile.until != (item.Kind == syntax.DoUntil) {
					return fail(item.Span)
				}
				if err := walk(item.Body, op.doWhile.body); err != nil {
					return err
				}
			default:
				if op.branch != nil || op.loop != nil || op.doWhile != nil {
					return fail(item.Span)
				}
			}
			if !mayReadStringResult(item.Arithmetic, nil, proc.Name) {
				continue
			}
			if _, ok := m.original.stringResultCopies[item.Span]; ok {
				// The complete K source/checked/Bound bijection was reconstructed
				// above; its direct assignment is not a concat or local-chain case.
				continue
			}
			var checked *ValueAssignment
			for i := range m.original.checks.ValueAssignments {
				a := &m.original.checks.ValueAssignments[i]
				if a.Span == item.Span {
					if checked != nil {
						return fail(item.Span)
					}
					checked = a
				}
			}
			if checked == nil || op.assignment == nil || !reflect.DeepEqual(op.assignment.association, checked) {
				return fail(item.Span)
			}
			if !checked.FunctionResult {
				expected := m.bindStringLocal(*proc, item, checked)
				if expected == nil {
					expected = m.bindStringResultWrap(*proc, item, checked)
				}
				if expected == nil || !reflect.DeepEqual(op.assignment, expected) {
					return fail(item.Span)
				}
				continue
			}
			if possibleStringChain(item.Arithmetic, checked.expression, proc.Name) {
				// Reconstruct from independent source and checked snapshots at
				// this exact source-body position, not from an optional marker.
				expected, _ := m.bindStringChain(&m.original.checks, m.original.module, *proc, item, checked, index-1)
				if expected == nil || !reflect.DeepEqual(*op.assignment, *expected) {
					return fail(item.Span)
				}
				continue
			}
			ctx, ok := m.resultContext(proc, &item, checked)
			if !ok || ctx.mode != stringResultRoot || !m.validStringConcat(&m.original.checks, m.original.module, *proc, item, checked.expression) {
				return fail(item.Span)
			}
			value, ok := makeBoundOperand(checked.expression, m.symbols, ctx)
			expected := boundAssignment{
				target: boundLocation{id: p.result, site: item.Name, typ: "String"},
				value:  value, association: checked, conversion: letConversion{"String", "String"},
			}
			if !ok || !reflect.DeepEqual(*op.assignment, expected) {
				return fail(item.Span)
			}
		}
		if index != len(ops) {
			return fail(ops[index].span)
		}
		return nil
	}
	return walk(proc.Body, p.operations)
}

func retainedModuleDeclaration(item syntax.Item, src source.Snapshot) bool {
	return item.Kind == syntax.Unknown && item.Name.Text != "" && item.Type.Text != "" &&
		item.Span.Source() == src && item.Name.Span.Source() == src && item.Type.Span.Source() == src
}

// Select strict validation before trusting either operand kind or result ID.
func mayReadStringResult(raw *syntax.Expression, fact *checkedExpression, header syntax.Atom) bool {
	return stringResultHint(raw, fact, header, 2)
}

// Keep the hint finite and independent on either side of the checked association.
func stringResultHint(raw *syntax.Expression, fact *checkedExpression, header syntax.Atom, depth int) bool {
	if raw != nil && (strings.EqualFold(raw.Site.Text, header.Text) || depth > 0 &&
		(stringResultHint(raw.Left, nil, header, depth-1) || stringResultHint(raw.Right, nil, header, depth-1))) {
		return true
	}
	return fact != nil && (strings.EqualFold(fact.site.Text, header.Text) || fact.declaration == header || fact.result != (boundID{}) ||
		depth > 0 && (stringResultHint(nil, fact.left, header, depth-1) || stringResultHint(nil, fact.right, header, depth-1)))
}

func isStringResultName(e *syntax.Expression, header syntax.Atom) bool {
	return e != nil && e.Kind == syntax.NameExpression && strings.EqualFold(e.Site.Text, header.Text)
}

// Prove the whole assignment before permitting either immediate leaf to read
// the current invocation's implicit String result variable.
func (r *Result) stringResultAssignment(proc, item syntax.Item) bool {
	root := item.Arithmetic
	if proc.Kind != syntax.Function || !strings.EqualFold(proc.Type.Text, "String") || proc.DynamicArrayDeclaration ||
		len(proc.ArrayDimensions) != 0 || proc.ArrayBounds != (syntax.Atom{}) || proc.ParamArray != (syntax.Atom{}) ||
		len(proc.Parameters) != 1 || !resultLocationKnown(proc) ||
		item.Kind != syntax.ArithmeticAssignment || !strings.EqualFold(item.Name.Text, proc.Name.Text) ||
		item.Qualifier != (syntax.Atom{}) || item.Member != (syntax.Atom{}) || len(item.Indices) != 0 ||
		item.ArrayAccessSpan.HasLocation() || item.Expression != nil || item.Comparison != nil ||
		root == nil || root.Kind != syntax.BinaryExpression || root.Operator.Text != "&" || root.Site != item.Value ||
		root.Call != nil || len(root.ArrayIndices) != 0 || root.Qualifier != (syntax.Atom{}) || root.Member != (syntax.Atom{}) {
		return false
	}
	formal := proc.Parameters[0]
	if formal.PassingMode != syntax.ByVal || !strings.EqualFold(formal.Passing.Text, "ByVal") ||
		formal.Optional.Text != "" || formal.ParamArray.Text != "" || !scalarDeclaration(formal) ||
		!strings.EqualFold(formal.Type.Text, "String") {
		return false
	}
	key := strings.ToLower(proc.Name.Text)
	defs := r.moduleNames.procedures[key]
	if len(defs) != 1 || defs[0].Name != proc.Name || defs[0].Type != proc.Type || defs[0].Span != proc.Span ||
		defs[0].Kind != syntax.Function || defs[0].Private != proc.Private || len(r.moduleNames.variables[key]) != 0 {
		return false
	}
	for _, name := range r.unknownModuleNames {
		if name.Span.Source() == proc.Span.Source() && strings.EqualFold(name.Text, proc.Name.Text) {
			return false
		}
	}
	return true
}

// Prove the existing single-concatenation shape independently of the chain.
func (r *Result) stringResultConcat(proc, item syntax.Item) (syntax.Item, bool) {
	if !r.stringResultAssignment(proc, item) {
		return syntax.Item{}, false
	}
	root, formal := item.Arithmetic, proc.Parameters[0]
	for _, e := range []*syntax.Expression{root.Left, root.Right} {
		if e == nil || e.Left != nil || e.Right != nil || e.Call != nil || len(e.ArrayIndices) != 0 ||
			e.Qualifier != (syntax.Atom{}) || e.Member != (syntax.Atom{}) || e.Operator != (syntax.Atom{}) ||
			(e.Kind != syntax.NameExpression && e.Kind != syntax.StringExpression) {
			return syntax.Item{}, false
		}
	}
	if isStringResultName(root.Left, proc.Name) == isStringResultName(root.Right, proc.Name) {
		return syntax.Item{}, false
	}
	// Check source identity and ordering without reparsing source text.
	src := proc.Span.Source()
	if !proc.Span.HasLocation() || item.Span.Source() != src {
		return syntax.Item{}, false
	}
	start, end := proc.Span.Bounds()
	stmt, stop := item.Span.Bounds()
	from, to := root.Site.Span.Bounds()
	left, _ := root.Left.Site.Span.Bounds()
	_, right := root.Right.Site.Span.Bounds()
	if start > stmt || stop > end || from != left || to != right || to > stop || root.Site.Span.Source() != src {
		return syntax.Item{}, false
	}
	for _, atom := range []syntax.Atom{proc.Name, formal.Passing, formal.Name, formal.Type, proc.Type, item.Name, root.Left.Site, root.Operator, root.Right.Site} {
		lo, hi := atom.Span.Bounds()
		if atom.Span.Source() != src || lo < start || hi <= lo || hi > end || src.Text()[lo:hi] != atom.Text {
			return syntax.Item{}, false
		}
		start = hi
	}
	_, headerEnd := proc.Type.Span.Bounds()
	target, _ := item.Name.Span.Bounds()
	if headerEnd > stmt || target < stmt || src.Text()[from:to] != root.Site.Text {
		return syntax.Item{}, false
	}
	other := root.Right
	if isStringResultName(other, proc.Name) {
		other = root.Left
	}
	if other.Kind == syntax.StringExpression {
		_, ok := decodeStringLiteral(other.Site.Text)
		return syntax.Item{}, ok
	}
	unique, ok := uniqueProcedureScalar(proc, item, other.Site.Text)
	if !ok {
		return syntax.Item{}, false
	}
	d, ok := bodyStringBinding(proc, item, other.Site.Text)
	return d, ok && d.Name == unique.Name && d.Type == unique.Type && scalarDeclaration(d) && d.Type.Span.Source() == src
}

func uniqueStringResultMember(module syntax.Module, proc syntax.Item) bool {
	count := 0
	for _, member := range module.Items {
		switch member.Kind {
		case syntax.Unknown:
			if retainedModuleDeclaration(member, module.Source) && strings.EqualFold(member.Name.Text, proc.Name.Text) {
				return false
			}
		case syntax.Function, syntax.Sub, syntax.ModuleVariable:
			if strings.EqualFold(member.Name.Text, proc.Name.Text) {
				count++
			}
		}
	}
	return count == 1
}

func (m *boundModule) validStringConcat(r *Result, module syntax.Module, proc, item syntax.Item, e *checkedExpression) bool {
	d, ok := r.stringResultConcat(proc, item)
	owner := boundID{proc.Name.Span, boundProcedureRole}
	if !ok || m.symbols[owner].private != proc.Private || e.left == nil || e.right == nil || !uniqueStringResultMember(module, proc) {
		return false
	}
	other := e.right
	if isStringResultName(item.Arithmetic.Right, proc.Name) {
		other = e.left
	}
	if other.declaration != d.Name || other.result != (boundID{}) {
		return false
	}
	if d.Name == (syntax.Atom{}) {
		return other.kind == syntax.StringExpression
	}
	role := boundLocalRole
	if d.Name == proc.Parameters[0].Name {
		role = boundParameterRole
	}
	id := boundID{d.Name.Span, role}
	s, found := m.symbols[id]
	return found && boundStorage(m.symbols, d.Name) == id && s.id == id && s.owner == owner &&
		s.name == d.Name && s.typ == d.Type && s.kind == d.Kind && s.passingMode == d.PassingMode &&
		s.passing == d.Passing && !s.dynamicArray && len(s.arrayDimensions) == 0 && s.arrayBounds.Text == "" && s.paramArray.Text == ""
}
