package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// The declaration and body-position evidence is common to the two finite local
// concatenation shapes. Their expression proofs are kept separately.
type stringLocalDestination struct {
	procedure, statement  source.Span
	target                syntax.Atom
	private               bool
	sourceIndex, index    int
	result, formal, local longLocalDeclaration
}

type stringLocalEvidence struct {
	stringLocalDestination
	nodes [3]stringChainNode // left, right, root, in source order
}

func (r *Result) stringLocalDestinationSource(proc, item syntax.Item) (stringLocalDestination, bool) {
	var p stringLocalDestination
	site, direct := r.directStringLocalSite(proc, item)
	if !direct {
		return p, false
	}
	root := item.Arithmetic
	if proc.Kind != syntax.Function || !scalarDeclaration(proc) || !resultLocationKnown(proc) ||
		!strings.EqualFold(proc.Type.Text, "String") || len(proc.Parameters) != 1 ||
		!requiredScalarByVal(proc.Parameters[0]) || !strings.EqualFold(proc.Parameters[0].Type.Text, "String") ||
		item.Kind != syntax.ArithmeticAssignment || !plainLongLocalTarget(item) ||
		strings.EqualFold(item.Name.Text, proc.Name.Text) || root == nil || root.Site != item.Value ||
		item.Condition != nil || item.Case != nil || item.For != nil || len(item.Arguments) != 0 {
		return p, false
	}
	key := strings.ToLower(proc.Name.Text)
	defs := r.moduleNames.procedures[key]
	if len(defs) != 1 || defs[0].Name != proc.Name || defs[0].Type != proc.Type || defs[0].Span != proc.Span ||
		defs[0].Kind != proc.Kind || defs[0].Private != proc.Private || len(r.moduleNames.variables[key]) != 0 {
		return p, false
	}
	for _, name := range r.unknownModuleNames {
		if strings.EqualFold(name.Text, proc.Name.Text) {
			return p, false
		}
	}
	src := proc.Span.Source()
	f := proc.Parameters[0]
	begin, end := proc.Span.Bounds()
	start, stop := item.Span.Bounds()
	from, to := f.Span.Bounds()
	_, afterTarget := item.Name.Span.Bounds()
	if !proc.Span.HasLocation() || item.Span.Source() != src || stop > end || f.Span.Source() != src ||
		!longLocalToken(src, proc.Name, begin, from) || !longLocalToken(src, proc.Type, to, start) ||
		!longLocalToken(src, item.Name, start, stop) || !longLocalToken(src, item.Value, afterTarget, stop) ||
		!chainBinary(src, root) {
		return p, false
	}
	for _, atom := range []syntax.Atom{f.Passing, f.Name, f.Type} {
		if !longLocalToken(src, atom, from, to) {
			return p, false
		}
		_, from = atom.Span.Bounds()
	}
	formal, ok := copyUniqueDeclaration(proc, f.Name.Text)
	if !ok || formal.Name != f.Name || formal.Type != f.Type || formal.Passing != f.Passing {
		return p, false
	}
	local, ok := resolveStringConcatPeer(proc, item, item.Name.Text, true)
	if !ok || local.id.role != boundLocalRole {
		return p, false
	}
	p.procedure, p.statement, p.target, p.private = proc.Span, item.Span, item.Name, proc.Private
	p.sourceIndex, p.index = site.sourceIndex, site.opIndex
	p.result = longLocalDeclaration{boundID{proc.Name.Span, boundResultRole}, proc.Name, proc.Type, syntax.Atom{}}
	p.formal = longLocalDeclaration{boundID{f.Name.Span, boundParameterRole}, f.Name, f.Type, f.Passing}
	p.local = local
	return p, true
}

func (r *Result) stringLocalSource(proc, item syntax.Item) (stringLocalEvidence, bool) {
	decision := r.stringLocalAssignmentSource(proc, item)
	if decision.kind != stringLocalProven || decision.shape != stringLocalSingleConcat {
		return stringLocalEvidence{}, false
	}
	return stringLocalEvidenceFromProof(decision.proof), true
}

// Build a fresh checked tree from the fixed three source nodes. This is also
// the independent expected shape at the actual preparation boundary.
func (p stringLocalEvidence) assignment() ValueAssignment {
	return stringLocalProofFromNodes(p.stringLocalDestination, stringLocalSingleConcat, "", p.nodes[:]).assignment()
}

// Check every source-derived K/local-concat record against one direct source
// statement and one actual operation. Neither retained map is an allow marker.
func (m *boundModule) validateStringLocalPreparation(proc *boundProcedure) error {
	return m.validateStringResultLocalProofBijection(proc, nil)
}

func stringResultLocalOperation(op boundOperation, header syntax.Atom) bool {
	a := op.assignment
	return a != nil && a.target.id.role == boundLocalRole && a.target.typ == "String" &&
		(boundLongResult(&a.value) || a.association != nil && mayReadStringResult(nil, a.association.expression, header))
}

func boundOperationPayloadCount(op boundOperation) int {
	n := 0
	for _, present := range []bool{
		op.assignment != nil, op.call != nil, op.jump != nil, op.label != nil,
		op.branch != nil, op.loop != nil, op.doWhile != nil, op.exit != nil, op.redim != nil,
	} {
		if present {
			n++
		}
	}
	return n
}

// Classify the four direct String result forms from source before consuming
// their checked facts, retained records and operations. The optional wraps
// output carries only assignments fully verified for the chain validator.
func (m *boundModule) validateStringResultLocalProofBijection(proc *boundProcedure, wraps map[int]source.Span) error {
	return m.validateStringResultLocalReads(proc, wraps, nil)
}

func (m *boundModule) validateStringResultLocalReads(proc *boundProcedure, wraps map[int]source.Span, approved map[source.Span]*boundAssignment) error {
	fail := func(site source.Span) error {
		return unsupported("String result-local evidence is not a source/checked/Bound bijection", site)
	}
	if m.original == nil || m.original.module.Source != m.source {
		if m.original != nil && (len(m.original.stringResultCopies) != 0 || len(m.original.stringLocals) != 0 || len(m.original.stringResultWraps) != 0) {
			return fail(proc.span)
		}
		header := m.symbols[proc.id].name
		var walk func([]boundOperation) error
		walk = func(ops []boundOperation) error {
			for _, op := range ops {
				if stringResultLocalOperation(op, header) {
					return fail(op.span)
				}
				if op.branch != nil {
					if err := walk(op.branch.then); err != nil {
						return err
					}
					if err := walk(op.branch.otherwise); err != nil {
						return err
					}
				}
				if op.loop != nil {
					if err := walk(op.loop.body); err != nil {
						return err
					}
				}
				if op.doWhile != nil {
					if err := walk(op.doWhile.body); err != nil {
						return err
					}
				}
			}
			return nil
		}
		return walk(proc.operations)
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

	copyProofs := make(map[source.Span]stringResultCopyEvidence)
	localProofs := make(map[source.Span]stringLocalEvidence)
	wrapProofs := make(map[source.Span]stringResultWrapEvidence)
	expectedOps := make(map[source.Span]int)
	chainIndex, operationIndex := 0, 0
	for sourceIndex, item := range raw.Body {
		if item.Kind == syntax.Local {
			continue
		}
		index := operationIndex
		operationIndex++
		copyProof, isCopy := m.original.checks.stringResultCopySource(*raw, item)
		localDecision := m.original.checks.stringLocalAssignmentSource(*raw, item)
		isLocal := localDecision.kind == stringLocalProven && localDecision.shape == stringLocalSingleConcat
		isWrap := localDecision.kind == stringLocalProven && localDecision.shape == stringLocalFixedWrap
		localProof := stringLocalEvidenceFromProof(localDecision.proof)
		wrapProof := stringLocalWrapEvidenceFromProof(localDecision.proof)
		chainProof, isChain := m.original.checks.stringChainProof(*raw, item)
		proofCount := 0
		for _, present := range [4]bool{isCopy, isLocal, isWrap, isChain} {
			if present {
				proofCount++
			}
		}
		if proofCount == 0 {
			continue
		}
		if _, duplicate := expectedOps[item.Span]; proofCount != 1 || duplicate || !uniqueStringResultMember(m.original.module, *raw) {
			return fail(item.Span)
		}
		checked := checkedStringAssignment(&m.original.checks, item.Span)
		if checked == nil {
			return fail(item.Span)
		}

		var expected *boundAssignment
		switch {
		case isCopy:
			retained, exists := m.original.stringResultCopies[item.Span]
			if !exists || retained != copyProof || copyProof.owner != proc.id || copyProof.procedure != proc.span ||
				copyProof.sourceIndex != sourceIndex || copyProof.operationIndex != index ||
				copyProof.result != proc.result || len(proc.parameters) != 1 || copyProof.formal != proc.parameters[0] {
				return fail(item.Span)
			}
			projected := copyProof.assignment()
			if !copyProof.matchesAssignment(checked) {
				return fail(item.Span)
			}
			expected = m.bindStringResultCopy(*raw, item, &projected)
		case isLocal:
			retained, exists := m.original.stringLocals[item.Span]
			if !exists || retained != localProof || localProof.procedure != proc.span || localProof.sourceIndex != sourceIndex ||
				localProof.index != index || localProof.result.id != proc.result ||
				len(proc.parameters) != 1 || localProof.formal.id != proc.parameters[0] {
				return fail(item.Span)
			}
			localProofs[item.Span] = localProof
		case isWrap:
			retained, exists := m.original.stringResultWraps[item.Span]
			if !exists || retained != wrapProof || wrapProof.procedure != proc.span || wrapProof.owner != proc.id ||
				wrapProof.sourceIndex != sourceIndex || wrapProof.index != index || wrapProof.result.id != proc.result ||
				len(proc.parameters) != 1 || wrapProof.formal.id != proc.parameters[0] {
				return fail(item.Span)
			}
			wrapProofs[item.Span] = wrapProof
		case isChain:
			proof := stringChainEvidenceFromProof(chainProof)
			proof.index = index
			if chainIndex >= len(proc.stringChains) || proc.stringChains[chainIndex] != proof || !proof.uniqueNames(m, proc.id) {
				return fail(item.Span)
			}
			chainIndex++
		}
		if index >= len(proc.operations) {
			return fail(item.Span)
		}
		op := proc.operations[index]
		if op.span != item.Span || boundOperationPayloadCount(op) != 1 || op.assignment == nil {
			return fail(item.Span)
		}
		if isCopy {
			if expected == nil || !reflect.DeepEqual(op.assignment, expected) ||
				!copyProof.matchesAssignment(op.assignment.association) ||
				!copyProof.read().matchesBoundLeaf(op.assignment.value) || op.assignment.target != expected.target {
				return fail(item.Span)
			}
			copyProofs[item.Span] = copyProof
		} else {
			proof := localDecision.proof
			if isChain {
				proof = chainProof
			}
			if !m.matchesStringConcatAssignment(proc, raw, proof, checked, op.assignment) {
				return fail(item.Span)
			}
		}
		expectedOps[item.Span] = index
		if isWrap && wraps != nil {
			wraps[index] = item.Span
		}
	}
	if chainIndex != len(proc.stringChains) {
		return fail(proc.stringChains[chainIndex].span)
	}

	// Inventory the reached owner's checked copies without using source keys,
	// retained copy keys or the operation walk to decide what to inspect.
	for i := range m.original.checks.ValueAssignments {
		fact := &m.original.checks.ValueAssignments[i]
		if !stringResultCopyFactInOwner(fact, *raw) {
			continue
		}
		proof, ok := copyProofs[fact.Span]
		if !ok || !proof.matchesAssignment(fact) {
			return fail(fact.Span)
		}
	}

	// Resolve retained keys against the original direct bodies before using any
	// owner or declaration in a record. A nil procedure marks an ambiguous key.
	type sourceStatement struct {
		procedure *syntax.Item
		item      syntax.Item
	}
	origins := make(map[source.Span]sourceStatement)
	for i := range m.original.module.Items {
		member := &m.original.module.Items[i]
		for _, item := range member.Body {
			_, copyKey := m.original.stringResultCopies[item.Span]
			_, localKey := m.original.stringLocals[item.Span]
			_, wrapKey := m.original.stringResultWraps[item.Span]
			decision := m.original.checks.stringLocalAssignmentSource(*member, item)
			if !wrapKey && member != raw {
				// The source also determines whether an unreachable owner
				// is missing its own wrapper record entirely.
				if decision.kind == stringLocalProven && decision.shape == stringLocalFixedWrap &&
					uniqueStringResultMember(m.original.module, *member) {
					return fail(item.Span)
				}
			}
			if !copyKey && !localKey && !wrapKey {
				continue
			}
			if _, exists := origins[item.Span]; exists {
				origins[item.Span] = sourceStatement{}
			} else {
				origins[item.Span] = sourceStatement{member, item}
			}
		}
	}

	for span, retained := range m.original.stringResultCopies {
		origin := origins[span]
		if !span.HasLocation() || span.Source() != m.source || origin.procedure == nil {
			return fail(span)
		}
		if _, alsoConcat := m.original.stringLocals[span]; alsoConcat {
			return fail(span)
		}
		proof, exists := copyProofs[span]
		if origin.procedure != raw {
			proof, exists = m.original.checks.stringResultCopySource(*origin.procedure, origin.item)
			exists = exists && uniqueStringResultMember(m.original.module, *origin.procedure)
		}
		if !exists || proof != retained {
			return fail(span)
		}
	}
	for span, retained := range m.original.stringLocals {
		origin := origins[span]
		if !span.HasLocation() || span.Source() != m.source || origin.procedure == nil {
			return fail(span)
		}
		proof, exists := localProofs[span]
		if origin.procedure != raw {
			decision := m.original.checks.stringLocalAssignmentSource(*origin.procedure, origin.item)
			exists = decision.kind == stringLocalProven && decision.shape == stringLocalSingleConcat &&
				uniqueStringResultMember(m.original.module, *origin.procedure)
			if exists {
				proof = stringLocalEvidenceFromProof(decision.proof)
			}
		}
		if !exists || proof != retained {
			return fail(span)
		}
	}

	wrapOrigins := make(map[source.Span]source.Span)
	for span, retained := range m.original.stringResultWraps {
		origin := origins[span]
		if !span.HasLocation() || span.Source() != m.source || origin.procedure == nil {
			return fail(span)
		}
		if _, exists := m.original.stringResultCopies[span]; exists {
			return fail(span)
		}
		if _, exists := m.original.stringLocals[span]; exists {
			return fail(span)
		}
		proof, exists := wrapProofs[span]
		if origin.procedure != raw {
			decision := m.original.checks.stringLocalAssignmentSource(*origin.procedure, origin.item)
			exists = decision.kind == stringLocalProven && decision.shape == stringLocalFixedWrap &&
				uniqueStringResultMember(m.original.module, *origin.procedure)
			if exists {
				proof = stringLocalWrapEvidenceFromProof(decision.proof)
			}
		}
		fact := checkedStringAssignment(&m.original.checks, span)
		tree := stringLocalProofFromNodes(proof.stringLocalDestination, stringLocalFixedWrap, proof.grammar, proof.nodes[:])
		if !exists || proof != retained || !tree.matchesFact(fact) {
			return fail(span)
		}
		wrapOrigins[span], wrapOrigins[proof.nodes[4].site.Span] = span, span
	}

	seen := make(map[source.Span]int)
	header := raw.Name
	var walk func([]boundOperation, bool) error
	walk = func(ops []boundOperation, direct bool) error {
		for index, op := range ops {
			expected, exists := expectedOps[op.span]
			_, hasWrapOrigin := stringChainOrigin(&op, wrapOrigins)
			if exists || hasWrapOrigin || stringResultLocalOperation(op, header) {
				if !direct || !exists || seen[op.span] != 0 || index != expected ||
					op.assignment == nil || op.assignment.association == nil || op.assignment.association.Span != op.span {
					return fail(op.span)
				}
				seen[op.span]++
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
	for span, index := range expectedOps {
		if seen[span] != 1 {
			return fail(span)
		}
		if approved != nil {
			approved[span] = proc.operations[index].assignment
		}
	}
	return nil
}
