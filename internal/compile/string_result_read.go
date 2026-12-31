package compile

import (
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
	stringConcatSites  map[boundID][]stringResultConcatSite
	stringLocals       map[source.Span]stringLocalEvidence
	stringResultWraps  map[source.Span]stringResultWrapEvidence
	trimActuals        map[source.Span]trimActualEvidence
	trimActualOrder    map[boundID][]source.Span
	trimChecks         map[source.Span]trimActualChecks
	trimCheckedOrder   map[boundID][]source.Span
	trimCheckedResidue map[boundID][]trimCheckedResidue
	trimFormals        map[boundID]syntax.Item

	doubleIfCondition       *checkedCondition
	doubleIfAssignments     []ValueAssignment // Exact live associations in Then/Else order.
	doubleResultAssignments []ValueAssignment // Exact live associations in source order.
	doubleLocalAssignments  []ValueAssignment // Straight-line local stores without result reads.
}

func retainBoundSourceEvidence(module syntax.Module, r *Result) *boundSourceEvidence {
	if r.runtimeVariantSubtotal {
		checks := *r
		checks.ir = nil
		return &boundSourceEvidence{module: module, checks: checks}
	}
	module.NamedStringCandidates = slices.Clone(module.NamedStringCandidates)
	// K and P resolve owners and declarations from this original inventory.
	// Keep their signatures, bodies and scope evidence independently owned.
	module.Items = slices.Clone(module.Items)
	retainDeclaredBody := r.declaredString != nil && (r.declaredString.twoStrings || r.declaredString.selectionSite.HasLocation())
	for i := range module.Items {
		proc := &module.Items[i]
		if stringResultCopySignature(*proc) || publicStringCopyProfile(*proc) ||
			retainDeclaredBody && proc.Span == r.declaredString.procedure {
			proc.Parameters = cloneLongLocalItems(proc.Parameters)
			proc.Body = cloneLongLocalItems(proc.Body)
		}
	}
	proof := &boundSourceEvidence{module: module, stringConcatSites: r.stringResultConcatSites, checks: Result{
		sourceModule:        module,
		stringLocalSites:    cloneStringLocalDirectSites(r.stringLocalSites),
		declaredString:      r.declaredString,
		moduleNames:         r.moduleNames,
		unknownModuleNames:  slices.Clone(r.unknownModuleNames),
		runtimeVariantSlice: r.runtimeVariantSlice,
		ValueAssignments:    slices.Clone(r.ValueAssignments),
		Assignments:         slices.Clone(r.Assignments),

		runtimeVariantArrayEntry: r.runtimeVariantArrayEntry,
	}}
	proof.checks.moduleNames.literalCandidates = slices.Clone(r.moduleNames.literalCandidates)
	proof.checks.moduleNames.stringTokens = slices.Clone(r.moduleNames.stringTokens)
	retainMixedNamedChecks(&proof.checks, r)
	retainFormalSelectorSource(proof, r)
	retainPublicStringCopies(proof)
	retainStringResultCopies(proof)
	retainStringLocalAssignments(proof)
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
		if retainDeclaredBody {
			a.expression = freezeResultArithmeticExpression(a.expression)
		} else if a.longResultCopy || !a.FunctionResult && a.SourceType == "Long" && checkedContainsLongResult(a.expression) {
			a.expression = cloneLongLocalCheckedOperand(a.expression)
		} else if a.FunctionResult && strings.EqualFold(a.TargetType.Text, "String") && a.expression != nil {
			// The finite contract has at most two binary levels. Retain all five
			// nodes independently of the association consumed by Bound.
			a.expression = cloneStringResultFact(a.expression, 2)
		} else if _, ok := proof.stringLocals[a.Span]; ok {
			a.expression = cloneStringResultFact(a.expression, 1)
		} else if _, ok := proof.stringResultWraps[a.Span]; ok {
			a.expression = cloneStringResultFact(a.expression, 2)
		} else if read := a.expression; !a.FunctionResult && a.SourceType == "String" &&
			read != nil && read.kind == syntax.NameExpression {
			// The reverse inventory also examines bare reads without a copy record.
			a.expression = cloneStringResultFact(read, 0)
		}
	}
	// Long result arithmetic has its own detached checked inventory. Use it
	// here as well so the general checked copy cannot keep a second live alias.
	for _, facts := range r.resultArithmeticChecked {
		for _, checked := range facts {
			if checked.index >= 0 && checked.index < len(proof.checks.ValueAssignments) &&
				proof.checks.ValueAssignments[checked.index].Span == checked.fact.Span {
				fact := checked.fact
				fact.expression = freezeResultArithmeticExpression(fact.expression)
				proof.checks.ValueAssignments[checked.index] = fact
			}
		}
	}
	return proof
}

// The checker and the assembler capture these source coordinates separately.
// The source ordinal excludes Local declarations but is not an operation index.
type stringResultConcatSite struct {
	statement source.Span
	position  directStatementPosition
	path      []resultArithmeticBranch
}

type stringResultConcatReceipt struct {
	stringResultConcatSite
	owner      boundID
	operation  int
	assignment *boundAssignment
}

func (r *Result) rememberStringResultConcat(proc, item syntax.Item, position directStatementPosition, path []resultArithmeticBranch) {
	if r.stringResultConcatSites == nil {
		r.stringResultConcatSites = make(map[boundID][]stringResultConcatSite)
	}
	owner := boundID{proc.Name.Span, boundProcedureRole}
	// These source records are complete before assembly and read-only thereafter.
	r.stringResultConcatSites[owner] = append(r.stringResultConcatSites[owner],
		stringResultConcatSite{item.Span, position, slices.Clone(path)})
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
	return m.validateStringResultReads(p, nil)
}

// Record the RHS only after its existing evidence has established that the
// entire assignment belongs to this String result path.
func (m *boundModule) validateStringResultReads(p *boundProcedure, approved map[source.Span]*boundAssignment) error {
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
		if symbol.owner == p.id && !sameBoundSymbol(m.symbols[id], symbol) {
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
	consumed := make(map[source.Span]bool)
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
			if copy, ok := m.original.stringResultCopies[item.Span]; ok && copy.owner == p.id {
				// The complete K source/checked/Bound bijection was reconstructed
				// above; its direct assignment is not a concat or local-chain case.
				if approved != nil {
					approved[op.span] = op.assignment
				}
				continue
			}
			if !mayReadStringResult(item.Arithmetic, nil, proc.Name) {
				if a := op.assignment; a != nil && a.association != nil &&
					mayReadStringResult(nil, a.association.expression, proc.Name) {
					return fail(item.Span)
				}
				continue
			}
			checked := checkedStringAssignment(&m.original.checks, item.Span)
			if checked == nil || consumed[item.Span] || op.assignment == nil {
				return fail(item.Span)
			}
			consumed[item.Span] = true
			if !checked.FunctionResult {
				decision := m.original.checks.stringLocalAssignmentSource(*proc, item)
				if decision.kind != stringLocalProven || !m.retainsStringLocalProof(decision.proof) ||
					!m.matchesStringConcatAssignment(p, proc, decision.proof, checked, op.assignment) {
					return fail(item.Span)
				}
				if approved != nil {
					approved[op.span] = op.assignment
				}
				continue
			}
			if possibleStringChain(item.Arithmetic, checked.expression, proc.Name) {
				// Reconstruct from independent source and checked snapshots at
				// this exact source-body position, not from an optional marker.
				proof, ok := m.original.checks.stringChainProof(*proc, item)
				if !ok || !m.matchesStringConcatAssignment(p, proc, proof, checked, op.assignment) {
					return fail(item.Span)
				}
				if approved != nil {
					approved[op.span] = op.assignment
				}
				continue
			}
			proof, ok := m.original.checks.stringResultConcat(*proc, item)
			if !ok || !m.matchesStringConcatAssignment(p, proc, proof, checked, op.assignment) {
				return fail(item.Span)
			}
			if approved != nil {
				approved[op.span] = op.assignment
			}
		}
		if index != len(ops) {
			return fail(ops[index].span)
		}
		return nil
	}
	if err := walk(proc.Body, p.operations); err != nil {
		return err
	}
	for i := range m.original.checks.ValueAssignments {
		a := &m.original.checks.ValueAssignments[i]
		if a.FunctionResult && a.Declaration == proc.Name && mayReadStringResult(nil, a.expression, proc.Name) && !consumed[a.Span] {
			return fail(a.Span)
		}
	}
	return nil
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

func stringResultConcatDestination(proc, item syntax.Item) stringLocalDestination {
	formal := proc.Parameters[0]
	return stringLocalDestination{
		procedure: proc.Span, statement: item.Span, target: item.Name, private: proc.Private,
		result: longLocalDeclaration{boundID{proc.Name.Span, boundResultRole}, proc.Name, proc.Type, syntax.Atom{}},
		formal: longLocalDeclaration{boundID{formal.Name.Span, boundParameterRole}, formal.Name, formal.Type, formal.Passing},
	}
}

// Unlike a two-operator result chain, the single concatenation can occur
// inside a structured body. Its header and statement tokens still have to
// match the original source in their declared order.
func (r *Result) stringResultConcat(proc, item syntax.Item) (stringConcatProof, bool) {
	var empty stringConcatProof
	if !r.stringResultAssignment(proc, item) {
		return empty, false
	}
	src := proc.Span.Source()
	if !proc.Span.HasLocation() || item.Span.Source() != src {
		return empty, false
	}
	start, end := proc.Span.Bounds()
	stmt, stop := item.Span.Bounds()
	_, headerEnd := proc.Type.Span.Bounds()
	target, afterTarget := item.Name.Span.Bounds()
	if start > stmt || stop > end || headerEnd > stmt || target < stmt ||
		!longLocalToken(src, item.Name, stmt, stop) || !longLocalToken(src, item.Value, afterTarget, stop) {
		return empty, false
	}
	formal := proc.Parameters[0]
	for _, atom := range []syntax.Atom{proc.Name, formal.Passing, formal.Name, formal.Type, proc.Type} {
		if !longLocalToken(src, atom, start, target) {
			return empty, false
		}
		_, start = atom.Span.Bounds()
	}
	dest := stringResultConcatDestination(proc, item)
	return proveStringConcat(proc, item, dest, dest.result, stringResultSingleConcat)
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

func (m *boundModule) bindStringResultConcat(owner *boundProcedure, proc *syntax.Item, item syntax.Item, actual *ValueAssignment) *boundAssignment {
	original, stmt := m.originalStringConcatSite(owner, item, true)
	if stmt == nil {
		return nil
	}
	if _, ok := m.original.checks.stringResultConcat(*proc, item); !ok {
		return nil
	}
	proof, ok := m.original.checks.stringResultConcat(*original, *stmt)
	if !ok {
		return nil
	}
	return m.bindStringConcatAssignment(owner, proc, item, proof, actual)
}
