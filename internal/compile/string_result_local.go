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
	direct, ordinal := false, 0
	for i, stmt := range proc.Body {
		if stmt.Span == item.Span {
			if direct || !reflect.DeepEqual(stmt, item) {
				return p, false
			}
			direct, p.sourceIndex, p.index = true, i, ordinal
		}
		if stmt.Kind != syntax.Local {
			ordinal++
		}
	}
	local, ok := chainPeer(proc, item, item.Name.Text)
	if !direct || !ok || local.id.role != boundLocalRole {
		return p, false
	}
	p.procedure, p.statement, p.target, p.private = proc.Span, item.Span, item.Name, proc.Private
	p.result = longLocalDeclaration{boundID{proc.Name.Span, boundResultRole}, proc.Name, proc.Type, syntax.Atom{}}
	p.formal = longLocalDeclaration{boundID{f.Name.Span, boundParameterRole}, f.Name, f.Type, f.Passing}
	p.local = local
	return p, true
}

func (r *Result) stringLocalSource(proc, item syntax.Item) (stringLocalEvidence, bool) {
	dest, ok := r.stringLocalDestinationSource(proc, item)
	p := stringLocalEvidence{stringLocalDestination: dest}
	if !ok {
		return p, false
	}
	root := item.Arithmetic
	src := proc.Span.Source()
	_, afterTarget := item.Name.Span.Bounds()
	_, stop := item.Span.Bounds()
	reads := 0
	for i, e := range []*syntax.Expression{root.Left, root.Right, root} {
		n := &p.nodes[i]
		n.kind, n.site, n.operator = e.Kind, e.Site, e.Operator
		if i == 2 {
			continue
		}
		if !plainChainNode(e) || e.Left != nil || e.Right != nil || e.Operator != (syntax.Atom{}) ||
			!longLocalToken(src, e.Site, afterTarget, stop) {
			return p, false
		}
		switch {
		case isStringResultName(e, proc.Name):
			reads++
			n.decl = p.result
		case e.Kind == syntax.StringExpression:
			if _, ok := decodeStringLiteral(e.Site.Text); !ok {
				return p, false
			}
		case e.Kind == syntax.NameExpression:
			d, ok := chainPeer(proc, item, e.Site.Text)
			if !ok {
				return p, false
			}
			n.decl = d
		default:
			return p, false
		}
	}
	return p, reads == 1
}

// Build a fresh checked tree from the fixed three source nodes. This is also
// the independent expected shape at the actual preparation boundary.
func (p stringLocalEvidence) assignment() ValueAssignment {
	var facts [3]*checkedExpression
	for i, n := range p.nodes {
		f := &checkedExpression{kind: n.kind, site: n.site, operator: n.operator, typ: "String", declaration: n.decl.name}
		if n.decl.id.role == boundResultRole {
			f.result = n.decl.id
		}
		facts[i] = f
	}
	facts[2].left, facts[2].right = facts[0], facts[1]
	return ValueAssignment{Span: p.statement, Target: p.target, Declaration: p.local.name, TargetType: p.local.typ,
		Value: p.nodes[2].site, SourceType: "String", expression: facts[2]}
}

func retainStringLocals(dst *boundSourceEvidence) {
	for _, proc := range dst.module.Items {
		for _, item := range proc.Body {
			p, ok := dst.checks.stringLocalSource(proc, item)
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
				if dst.stringLocals == nil {
					dst.stringLocals = make(map[source.Span]stringLocalEvidence)
				}
				dst.stringLocals[p.statement] = p
			}
		}
	}
}

func (m *boundModule) bindStringLocal(proc, item syntax.Item, a *ValueAssignment) *boundAssignment {
	if m.original == nil || m.original.module.Source != m.source || proc.Span.Source() != m.source {
		return nil
	}
	p, ok := m.original.checks.stringLocalSource(proc, item)
	retained, exists := m.original.stringLocals[item.Span]
	if !ok || !exists || p != retained || !uniqueStringResultMember(m.original.module, proc) ||
		a == nil || !reflect.DeepEqual(*a, p.assignment()) {
		return nil
	}
	owner := boundID{proc.Name.Span, boundProcedureRole}
	originalSymbols := boundSymbols(m.original.module)
	for _, d := range []longLocalDeclaration{p.result, p.formal, p.local, p.nodes[0].decl, p.nodes[1].decl} {
		if d.id == (boundID{}) {
			continue
		}
		if !d.matches(m, owner, false) || !reflect.DeepEqual(m.symbols[d.id], originalSymbols[d.id]) {
			return nil
		}
		if d.id.role != boundResultRole && boundStorage(m.symbols, d.name) != d.id {
			return nil
		}
	}
	header := p.result
	header.id = owner
	if !header.matches(m, owner, p.private) || !reflect.DeepEqual(m.symbols[owner], originalSymbols[owner]) {
		return nil
	}
	value, ok := makeBoundOperand(a.expression, m.symbols, resultContext{proc.Name, item.Arithmetic, stringResultRoot})
	if !ok {
		return nil
	}
	return &boundAssignment{target: boundLocation{id: p.local.id, site: p.target, typ: "String"},
		value: value, association: a, conversion: letConversion{"String", "String"}}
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
func (m *boundModule) validateStringResultLocalProofBijection(proc *boundProcedure, wraps map[int]*boundAssignment) error {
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
	expectedOps := make(map[source.Span]*boundAssignment)
	chainIndex, operationIndex := 0, 0
	for sourceIndex, item := range raw.Body {
		if item.Kind == syntax.Local {
			continue
		}
		index := operationIndex
		operationIndex++
		copyProof, isCopy := m.original.checks.stringResultCopySource(*raw, item)
		localProof, isLocal := m.original.checks.stringLocalSource(*raw, item)
		wrapProof, isWrap := m.original.checks.stringResultWrapSource(*raw, item)
		_, isChain := m.original.checks.stringChainSource(*raw, item)
		proofCount := 0
		for _, present := range [4]bool{isCopy, isLocal, isWrap, isChain} {
			if present {
				proofCount++
			}
		}
		if proofCount == 0 {
			continue
		}
		if proofCount != 1 || expectedOps[item.Span] != nil || !uniqueStringResultMember(m.original.module, *raw) {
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
			expected = m.bindStringResultCopy(*raw, item, checked)
			copyProofs[item.Span] = copyProof
		case isLocal:
			retained, exists := m.original.stringLocals[item.Span]
			if !exists || retained != localProof || localProof.procedure != proc.span || localProof.sourceIndex != sourceIndex ||
				localProof.index != index || localProof.result.id != proc.result ||
				len(proc.parameters) != 1 || localProof.formal.id != proc.parameters[0] {
				return fail(item.Span)
			}
			expected = m.bindStringLocal(*raw, item, checked)
			localProofs[item.Span] = localProof
		case isWrap:
			retained, exists := m.original.stringResultWraps[item.Span]
			if !exists || retained != wrapProof || wrapProof.procedure != proc.span || wrapProof.owner != proc.id ||
				wrapProof.sourceIndex != sourceIndex || wrapProof.index != index || wrapProof.result.id != proc.result ||
				len(proc.parameters) != 1 || wrapProof.formal.id != proc.parameters[0] {
				return fail(item.Span)
			}
			expected = m.bindStringResultWrap(*raw, item, checked)
			wrapProofs[item.Span] = wrapProof
		case isChain:
			var proof stringChainEvidence
			expected, proof = m.bindStringChain(&m.original.checks, m.original.module, *raw, item, checked, index)
			if chainIndex >= len(proc.stringChains) || proc.stringChains[chainIndex] != proof || !proof.uniqueNames(m, proc.id) {
				return fail(item.Span)
			}
			chainIndex++
		}
		if expected == nil {
			return fail(item.Span)
		}
		if index >= len(proc.operations) {
			return fail(item.Span)
		}
		op := proc.operations[index]
		if op.span != item.Span || boundOperationPayloadCount(op) != 1 ||
			op.assignment == nil || !reflect.DeepEqual(op.assignment, expected) {
			return fail(item.Span)
		}
		expectedOps[item.Span] = expected
		if isWrap && wraps != nil {
			wraps[index] = expected
		}
	}
	if chainIndex != len(proc.stringChains) {
		return fail(proc.stringChains[chainIndex].span)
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
			if !wrapKey && member != raw {
				// The source also determines whether an unreachable owner
				// is missing its own wrapper record entirely.
				if _, eligible := m.original.checks.stringResultWrapSource(*member, item); eligible &&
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
			proof, exists = m.original.checks.stringLocalSource(*origin.procedure, origin.item)
			exists = exists && uniqueStringResultMember(m.original.module, *origin.procedure)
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
			proof, exists = m.original.checks.stringResultWrapSource(*origin.procedure, origin.item)
			exists = exists && uniqueStringResultMember(m.original.module, *origin.procedure)
		}
		fact := checkedStringAssignment(&m.original.checks, span)
		if !exists || proof != retained || fact == nil || !reflect.DeepEqual(*fact, proof.assignment()) {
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
				if !direct || !exists || seen[op.span] != 0 ||
					index >= len(proc.operations) || !reflect.DeepEqual(op.assignment, expected) {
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
	for span := range expectedOps {
		if seen[span] != 1 {
			return fail(span)
		}
	}
	return nil
}
