package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Value-only source evidence for one result read into a different String local.
// Neither the checked expression nor the mutable Bound association owns it.
type stringLocalEvidence struct {
	procedure, statement  source.Span
	target                syntax.Atom
	private               bool
	sourceIndex, index    int
	result, formal, local longLocalDeclaration
	nodes                 [3]stringChainNode // left, right, root, in source order
}

func (r *Result) stringLocalSource(proc, item syntax.Item) (stringLocalEvidence, bool) {
	var p stringLocalEvidence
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
	return m.validateStringResultLocalProofBijection(proc)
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

// Reconstruct K and the older result-to-local concatenation independently from
// source, then consume every retained record and every result-local operation
// exactly once. This runs before both the visited shortcut and slot allocation.
func (m *boundModule) validateStringResultLocalProofBijection(proc *boundProcedure) error {
	fail := func(site source.Span) error {
		return unsupported("String result-local evidence is not a source/checked/Bound bijection", site)
	}
	if m.original == nil || m.original.module.Source != m.source {
		if m.original != nil && (len(m.original.stringResultCopies) != 0 || len(m.original.stringLocals) != 0) {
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
	expectedOps := make(map[source.Span]*boundAssignment)
	operationIndex := 0
	for sourceIndex, item := range raw.Body {
		if item.Kind == syntax.Local {
			continue
		}
		index := operationIndex
		operationIndex++
		copyProof, isCopy := m.original.checks.stringResultCopySource(*raw, item)
		localProof, isLocal := m.original.checks.stringLocalSource(*raw, item)
		if isCopy && isLocal {
			return fail(item.Span)
		}
		if !isCopy && !isLocal {
			continue
		}

		var expected *boundAssignment
		if isCopy {
			if copyProof.owner != proc.id || copyProof.procedure != proc.span ||
				copyProof.sourceIndex != sourceIndex || copyProof.operationIndex != index ||
				copyProof.result != proc.result || len(proc.parameters) != 1 ||
				copyProof.formal != proc.parameters[0] || !uniqueStringResultMember(m.original.module, *raw) {
				return fail(item.Span)
			}
			if _, duplicate := copyProofs[copyProof.statement]; duplicate {
				return fail(copyProof.statement)
			}
			retained, exists := m.original.stringResultCopies[copyProof.statement]
			if !exists || !reflect.DeepEqual(retained, copyProof) {
				return fail(copyProof.statement)
			}
			var checked *ValueAssignment
			for i := range m.original.checks.ValueAssignments {
				candidate := &m.original.checks.ValueAssignments[i]
				if candidate.Span == copyProof.statement {
					if checked != nil {
						return fail(copyProof.statement)
					}
					checked = candidate
				}
			}
			if checked == nil || !reflect.DeepEqual(*checked, copyProof.assignment()) {
				return fail(copyProof.statement)
			}
			expected = m.bindStringResultCopy(*raw, item, checked)
			if expected == nil {
				return fail(copyProof.statement)
			}
			copyProofs[copyProof.statement] = copyProof
		} else {
			if localProof.procedure != proc.span || localProof.sourceIndex != sourceIndex ||
				localProof.index != index || localProof.result.id != proc.result ||
				len(proc.parameters) != 1 || localProof.formal.id != proc.parameters[0] ||
				!uniqueStringResultMember(m.original.module, *raw) {
				return fail(item.Span)
			}
			if _, duplicate := localProofs[localProof.statement]; duplicate {
				return fail(localProof.statement)
			}
			retained, exists := m.original.stringLocals[localProof.statement]
			if !exists || !reflect.DeepEqual(retained, localProof) {
				return fail(localProof.statement)
			}
			var checked *ValueAssignment
			for i := range m.original.checks.ValueAssignments {
				candidate := &m.original.checks.ValueAssignments[i]
				if candidate.Span == localProof.statement {
					if checked != nil {
						return fail(localProof.statement)
					}
					checked = candidate
				}
			}
			if checked == nil || !reflect.DeepEqual(*checked, localProof.assignment()) {
				return fail(localProof.statement)
			}
			expected = m.bindStringLocal(*raw, item, checked)
			if expected == nil {
				return fail(localProof.statement)
			}
			localProofs[localProof.statement] = localProof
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
	}

	// Resolve retained keys against the original direct bodies before using any
	// owner or declaration in a record. A nil procedure marks an ambiguous key.
	type sourceStatement struct {
		procedure *syntax.Item
		item      syntax.Item
	}
	origins := make(map[source.Span]sourceStatement)
	if len(m.original.stringResultCopies) != 0 || len(m.original.stringLocals) != 0 {
		for i := range m.original.module.Items {
			member := &m.original.module.Items[i]
			for _, item := range member.Body {
				_, copyKey := m.original.stringResultCopies[item.Span]
				_, localKey := m.original.stringLocals[item.Span]
				if !copyKey && !localKey {
					continue
				}
				if _, exists := origins[item.Span]; exists {
					origins[item.Span] = sourceStatement{}
				} else {
					origins[item.Span] = sourceStatement{member, item}
				}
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

	seen := make(map[source.Span]int)
	header := raw.Name
	var walk func([]boundOperation, bool) error
	walk = func(ops []boundOperation, direct bool) error {
		for index, op := range ops {
			if stringResultLocalOperation(op, header) {
				expected, exists := expectedOps[op.span]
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
