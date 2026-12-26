package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type stringLocalShape uint8

const (
	stringLocalSingleConcat stringLocalShape = iota + 1
	stringLocalFixedWrap
)

type stringLocalDecisionKind uint8

const (
	stringLocalUnrelated stringLocalDecisionKind = iota
	stringLocalUnproven
	stringLocalProven
)

type stringLocalLeafRole uint8

const (
	stringLocalLiteral stringLocalLeafRole = iota + 1
	stringLocalResult
	stringLocalFormal
	stringLocalPeer
)

type stringLocalTypedNode struct {
	kind           syntax.ExpressionKind
	site, operator syntax.Atom
	typ            string
	role           stringLocalLeafRole
	declaration    longLocalDeclaration
	left, right    int8
}

// This value owns its node records. Its indexes are postorder and its root
// and child links describe the original source tree without sharing pointers.
type stringLocalAssignmentProof struct {
	destination stringLocalDestination
	shape       stringLocalShape
	grammar     string
	count       uint8
	root        uint8
	nodes       [5]stringLocalTypedNode
}

type stringLocalAssignmentDecision struct {
	kind   stringLocalDecisionKind
	shape  stringLocalShape
	proof  stringLocalAssignmentProof
	span   source.Span
	reason string
}

type stringLocalDirectSite struct {
	procedure   source.Span
	statement   syntax.Item
	sourceIndex int
	opIndex     int
}

// Build ownership for every direct body statement before asking whether any
// statement matches a local-concatenation policy. The statement span remains
// the key so repeated or cross-owner spans stay ambiguous instead of being
// hidden by an owner-prefixed key.
func stringLocalDirectSites(module syntax.Module) map[source.Span][]stringLocalDirectSite {
	sites := make(map[source.Span][]stringLocalDirectSite)
	for _, proc := range module.Items {
		opIndex := 0
		for sourceIndex, item := range proc.Body {
			sites[item.Span] = append(sites[item.Span], stringLocalDirectSite{
				procedure: proc.Span, statement: item, sourceIndex: sourceIndex, opIndex: opIndex,
			})
			if item.Kind != syntax.Local {
				opIndex++
			}
		}
	}
	return sites
}

func cloneStringLocalDirectSites(src map[source.Span][]stringLocalDirectSite) map[source.Span][]stringLocalDirectSite {
	if src == nil {
		return nil
	}
	clone := make(map[source.Span][]stringLocalDirectSite, len(src))
	for span, sites := range src {
		clone[span] = append([]stringLocalDirectSite(nil), sites...)
	}
	return clone
}

func (r *Result) directStringLocalSite(proc, item syntax.Item) (stringLocalDirectSite, bool) {
	if proc.Span.Source() != item.Span.Source() {
		return stringLocalDirectSite{}, false
	}
	sites := r.stringLocalSites[item.Span]
	if len(sites) != 1 {
		return stringLocalDirectSite{}, false
	}
	site := sites[0]
	if site.procedure != proc.Span || site.statement.Span != item.Span || !reflect.DeepEqual(site.statement, item) {
		return stringLocalDirectSite{}, false
	}
	return site, true
}

func (r *Result) resolveStringLocalUse(proc, item syntax.Item, atom syntax.Atom) (stringLocalTypedNode, bool) {
	node := stringLocalTypedNode{kind: syntax.NameExpression, site: atom, typ: "String", left: -1, right: -1}
	switch {
	case strings.EqualFold(atom.Text, proc.Name.Text):
		begin, end := proc.Span.Bounds()
		if !resultLocationKnown(proc) || !longLocalToken(proc.Span.Source(), atom, begin, end) {
			return stringLocalTypedNode{}, false
		}
		node.role = stringLocalResult
		node.declaration = longLocalDeclaration{
			id: boundID{proc.Name.Span, boundResultRole}, name: proc.Name, typ: proc.Type,
		}
		return node, true
	case syntax.IsPlainIdentifier(atom.Text):
		declaration, ok := chainPeer(proc, item, atom.Text)
		if !ok || declaration.id.role != boundParameterRole && declaration.id.role != boundLocalRole ||
			!strings.EqualFold(declaration.typ.Text, "String") || declaration.typ.Span.Source() != atom.Span.Source() {
			return stringLocalTypedNode{}, false
		}
		node.declaration = declaration
		if declaration.id.role == boundParameterRole {
			node.role = stringLocalFormal
		} else {
			node.role = stringLocalPeer
		}
		return node, true
	case atom.Text != "":
		if _, ok := decodeStringLiteral(atom.Text); ok {
			node.kind = syntax.StringExpression
			node.role = stringLocalLiteral
			return node, true
		}
	}
	return stringLocalTypedNode{}, false
}

func (r *Result) stringLocalAssignmentSource(proc, item syntax.Item) stringLocalAssignmentDecision {
	destination, ok := r.stringLocalDestinationSource(proc, item)
	if !ok {
		return stringLocalAssignmentDecision{kind: stringLocalUnrelated}
	}
	root := item.Arithmetic
	shape := stringLocalShape(0)
	if root != nil && root.Left != nil && root.Right != nil && root.Kind == syntax.BinaryExpression && root.Operator.Text == "&" {
		switch {
		case root.Left.Kind == syntax.BinaryExpression:
			shape = stringLocalFixedWrap
		case root.Right.Kind != syntax.BinaryExpression:
			shape = stringLocalSingleConcat
		}
	}
	if shape == 0 {
		return stringLocalAssignmentDecision{kind: stringLocalUnproven, span: item.Span,
			reason: "direct String local assignment has a result-bearing concatenation candidate with an unsupported tree shape"}
	}
	if proof, proven := r.proveStringLocalAssignment(proc, item, destination, shape); proven {
		return stringLocalAssignmentDecision{kind: stringLocalProven, shape: shape, proof: proof, span: item.Span}
	}
	return stringLocalAssignmentDecision{kind: stringLocalUnproven, span: item.Span, reason: "direct String local assignment does not match either retained concatenation form"}
}

func stringLocalEvidenceFromProof(proof stringLocalAssignmentProof) stringLocalEvidence {
	return stringLocalEvidence{stringLocalDestination: proof.destination, nodes: stringLocalNodes3(proof)}
}

func stringLocalWrapEvidenceFromProof(proof stringLocalAssignmentProof) stringResultWrapEvidence {
	return stringResultWrapEvidence{
		stringLocalDestination: proof.destination,
		owner:                  boundID{proof.destination.result.name.Span, boundProcedureRole},
		grammar:                proof.grammar,
		nodes:                  stringLocalNodes5(proof),
	}
}

// Retain the existing comparable three- and five-node records as adapters, but
// classify and prove each direct assignment through one source-derived path.
func retainStringLocalAssignments(dst *boundSourceEvidence) {
	for _, proc := range dst.module.Items {
		for _, item := range proc.Body {
			decision := dst.checks.stringLocalAssignmentSource(proc, item)
			if decision.kind != stringLocalProven || !uniqueStringResultMember(dst.module, proc) {
				continue
			}
			fact := checkedStringAssignment(&dst.checks, item.Span)
			if fact == nil || !reflect.DeepEqual(*fact, decision.proof.assignment()) {
				continue
			}
			switch decision.shape {
			case stringLocalSingleConcat:
				if dst.stringLocals == nil {
					dst.stringLocals = make(map[source.Span]stringLocalEvidence)
				}
				dst.stringLocals[item.Span] = stringLocalEvidenceFromProof(decision.proof)
			case stringLocalFixedWrap:
				if dst.stringResultWraps == nil {
					dst.stringResultWraps = make(map[source.Span]stringResultWrapEvidence)
				}
				dst.stringResultWraps[item.Span] = stringLocalWrapEvidenceFromProof(decision.proof)
			}
		}
	}
}

func (m *boundModule) bindStringLocalAssignment(proc, item syntax.Item, actual *ValueAssignment) *boundAssignment {
	if m.original == nil || m.original.module.Source != m.source || proc.Span.Source() != m.source || item.Span.Source() != m.source {
		return nil
	}
	decision := m.original.checks.stringLocalAssignmentSource(proc, item)
	if decision.kind != stringLocalProven || actual == nil || !reflect.DeepEqual(*actual, decision.proof.assignment()) ||
		!uniqueStringResultMember(m.original.module, proc) {
		return nil
	}
	switch decision.shape {
	case stringLocalSingleConcat:
		retained, exists := m.original.stringLocals[item.Span]
		if !exists || retained != stringLocalEvidenceFromProof(decision.proof) {
			return nil
		}
	case stringLocalFixedWrap:
		retained, exists := m.original.stringResultWraps[item.Span]
		if !exists || retained != stringLocalWrapEvidenceFromProof(decision.proof) {
			return nil
		}
	default:
		return nil
	}
	retainedFact := checkedStringAssignment(&m.original.checks, item.Span)
	if retainedFact == nil || !reflect.DeepEqual(*retainedFact, decision.proof.assignment()) {
		return nil
	}

	proof := decision.proof
	owner := boundID{proof.destination.result.name.Span, boundProcedureRole}
	originalSymbols := boundSymbols(m.original.module)
	header := proof.destination.result
	header.id = owner
	if !header.matches(m, owner, proof.destination.private) || !reflect.DeepEqual(m.symbols[owner], originalSymbols[owner]) {
		return nil
	}
	decls := []longLocalDeclaration{proof.destination.result, proof.destination.formal, proof.destination.local}
	for i := uint8(0); i < proof.count; i++ {
		declaration := proof.nodes[i].declaration
		if declaration.id != (boundID{}) {
			decls = append(decls, declaration)
		}
	}
	seen := make(map[boundID]bool, len(decls))
	for _, declaration := range decls {
		if declaration.id == (boundID{}) || seen[declaration.id] {
			continue
		}
		seen[declaration.id] = true
		if !declaration.matches(m, owner, false) || !reflect.DeepEqual(m.symbols[declaration.id], originalSymbols[declaration.id]) {
			return nil
		}
		if declaration.id.role != boundResultRole && boundStorage(m.symbols, declaration.name) != declaration.id {
			return nil
		}
	}
	if decision.shape == stringLocalFixedWrap {
		for id, symbol := range m.symbols {
			if symbol.owner != owner || (id.role != boundLocalRole && id.role != boundParameterRole && id.role != boundResultRole) {
				continue
			}
			for _, declaration := range decls {
				if id != declaration.id && strings.EqualFold(symbol.name.Text, declaration.name.Text) {
					return nil
				}
			}
		}
	}
	context := stringResultRoot
	if decision.shape == stringLocalFixedWrap {
		context = stringChainRoot
	}
	value, ok := makeBoundOperand(actual.expression, m.symbols, resultContext{proc.Name, item.Arithmetic, context})
	if !ok {
		return nil
	}
	return &boundAssignment{target: boundLocation{id: proof.destination.local.id, site: proof.destination.target, typ: "String"},
		value: value, association: actual, conversion: letConversion{"String", "String"}}
}

func (r *Result) proveStringLocalAssignment(proc, item syntax.Item, destination stringLocalDestination, shape stringLocalShape) (stringLocalAssignmentProof, bool) {
	p := stringLocalAssignmentProof{destination: destination, shape: shape, grammar: item.Grammar}
	root := item.Arithmetic
	if root == nil || root.Site.Span.Source() != proc.Span.Source() || !chainBinary(proc.Span.Source(), root) {
		return p, false
	}
	if shape == stringLocalSingleConcat {
		if root.Left == nil || root.Right == nil || root.Left.Kind == syntax.BinaryExpression || root.Right.Kind == syntax.BinaryExpression {
			return p, false
		}
	} else if shape == stringLocalFixedWrap {
		if (item.Grammar != "assignment_statement" && item.Grammar != "let_statement") ||
			root.Left == nil || root.Left.Kind != syntax.BinaryExpression || root.Right == nil || root.Right.Kind == syntax.BinaryExpression {
			return p, false
		}
		formal, ok := copyUniqueDeclaration(proc, proc.Parameters[0].Name.Text)
		if !ok || !reflect.DeepEqual(formal, proc.Parameters[0]) {
			return p, false
		}
	} else {
		return p, false
	}
	start, stop := item.Value.Span.Bounds()
	if shape == stringLocalSingleConcat {
		_, start = item.Name.Span.Bounds()
		_, stop = item.Span.Bounds()
	}
	var visit func(*syntax.Expression) (uint8, bool)
	visit = func(expr *syntax.Expression) (uint8, bool) {
		if expr == nil || !plainChainNode(expr) || !longLocalToken(proc.Span.Source(), expr.Site, start, stop) {
			return 0, false
		}
		if expr.Kind == syntax.BinaryExpression {
			if !chainBinary(proc.Span.Source(), expr) || p.count > 3 {
				return 0, false
			}
			left, ok := visit(expr.Left)
			if !ok {
				return 0, false
			}
			right, ok := visit(expr.Right)
			if !ok || p.count >= uint8(len(p.nodes)) {
				return 0, false
			}
			index := p.count
			p.nodes[index] = stringLocalTypedNode{kind: expr.Kind, site: expr.Site, operator: expr.Operator,
				typ: "String", left: int8(left), right: int8(right)}
			p.count++
			return index, true
		}
		if expr.Left != nil || expr.Right != nil || expr.Operator != (syntax.Atom{}) || p.count >= uint8(len(p.nodes)) {
			return 0, false
		}
		leaf, ok := r.resolveStringLocalUse(proc, item, expr.Site)
		if !ok {
			return 0, false
		}
		index := p.count
		p.nodes[index] = leaf
		p.count++
		return index, true
	}
	rootIndex, ok := visit(root)
	if !ok {
		return p, false
	}
	p.root = rootIndex
	if shape == stringLocalSingleConcat {
		if p.count != 3 || rootIndex != 2 || p.nodes[2].left != 0 || p.nodes[2].right != 1 ||
			p.nodes[0].role == stringLocalResult == (p.nodes[1].role == stringLocalResult) ||
			p.nodes[0].kind == syntax.BinaryExpression || p.nodes[1].kind == syntax.BinaryExpression {
			return p, false
		}
	} else if shape == stringLocalFixedWrap {
		if p.count != 5 || rootIndex != 4 || p.nodes[4].left != 2 || p.nodes[4].right != 3 ||
			p.nodes[2].kind != syntax.BinaryExpression || p.nodes[2].left != 0 || p.nodes[2].right != 1 ||
			p.nodes[0].role != stringLocalLiteral || p.nodes[1].role != stringLocalResult || p.nodes[3].role != stringLocalLiteral {
			return p, false
		}
	}
	return p, true
}

func (p stringLocalAssignmentProof) assignment() ValueAssignment {
	if p.count == 0 || p.root >= p.count {
		return ValueAssignment{}
	}
	var facts [5]*checkedExpression
	for i := uint8(0); i < p.count; i++ {
		node := p.nodes[i]
		fact := &checkedExpression{kind: node.kind, site: node.site, operator: node.operator, typ: node.typ}
		if node.role == stringLocalResult {
			fact.declaration = node.declaration.name
			fact.result = node.declaration.id
		} else if node.role == stringLocalFormal || node.role == stringLocalPeer {
			fact.declaration = node.declaration.name
		}
		if node.left >= 0 {
			if uint8(node.left) >= i {
				return ValueAssignment{}
			}
			fact.left = facts[node.left]
		}
		if node.right >= 0 {
			if uint8(node.right) >= i {
				return ValueAssignment{}
			}
			fact.right = facts[node.right]
		}
		facts[i] = fact
	}
	return ValueAssignment{Span: p.destination.statement, Target: p.destination.target,
		Declaration: p.destination.local.name, TargetType: p.destination.local.typ,
		Value: p.nodes[p.root].site, SourceType: "String", expression: facts[p.root]}
}

func stringLocalNodes3(p stringLocalAssignmentProof) [3]stringChainNode {
	var nodes [3]stringChainNode
	if p.count != 3 {
		return nodes
	}
	for i := range nodes {
		node := p.nodes[i]
		nodes[i] = stringChainNode{kind: node.kind, site: node.site, operator: node.operator, decl: node.declaration}
	}
	return nodes
}

func stringLocalNodes5(p stringLocalAssignmentProof) [5]stringChainNode {
	var nodes [5]stringChainNode
	if p.count != 5 {
		return nodes
	}
	for i := range nodes {
		node := p.nodes[i]
		nodes[i] = stringChainNode{kind: node.kind, site: node.site, operator: node.operator, decl: node.declaration}
	}
	return nodes
}

func stringLocalProofFromNodes(destination stringLocalDestination, shape stringLocalShape, grammar string, nodes []stringChainNode) stringLocalAssignmentProof {
	var p stringLocalAssignmentProof
	p.destination, p.shape, p.grammar, p.count = destination, shape, grammar, uint8(len(nodes))
	if len(nodes) != 3 && len(nodes) != 5 {
		p.count = 0
		return p
	}
	for i, node := range nodes {
		role := stringLocalLeafRole(0)
		if node.kind == syntax.StringExpression {
			role = stringLocalLiteral
		} else if node.kind == syntax.NameExpression {
			switch node.decl.id.role {
			case boundResultRole:
				role = stringLocalResult
			case boundParameterRole:
				role = stringLocalFormal
			case boundLocalRole:
				role = stringLocalPeer
			}
		}
		p.nodes[i] = stringLocalTypedNode{kind: node.kind, site: node.site, operator: node.operator,
			typ: "String", role: role, declaration: node.decl, left: -1, right: -1}
	}
	if shape == stringLocalSingleConcat && len(nodes) == 3 {
		p.root = 2
		p.nodes[2].left, p.nodes[2].right = 0, 1
	} else if shape == stringLocalFixedWrap && len(nodes) == 5 {
		p.root = 4
		p.nodes[2].left, p.nodes[2].right = 0, 1
		p.nodes[4].left, p.nodes[4].right = 2, 3
	} else {
		p.count = 0
	}
	return p
}
