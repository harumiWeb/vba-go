package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type stringConcatShape uint8

const (
	stringLocalSingleConcat stringConcatShape = iota + 1
	stringLocalFixedWrap
	stringResultDoubleConcat
	stringResultSingleConcat
)

type stringLocalDecisionKind uint8

const (
	stringLocalUnrelated stringLocalDecisionKind = iota
	stringLocalUnproven
	stringLocalProven
)

type stringConcatRole uint8

const (
	stringConcatLiteral stringConcatRole = iota + 1
	stringConcatResult
	stringConcatFormal
	stringConcatLocal
)

type stringConcatNode struct {
	kind           syntax.ExpressionKind
	site, operator syntax.Atom
	typ            string
	role           stringConcatRole
	declaration    longLocalDeclaration
	left, right    int8
}

// This value owns its node records. Its indexes are postorder and its root
// and child links describe the original source tree without sharing pointers.
type stringConcatProof struct {
	destination stringLocalDestination
	writable    longLocalDeclaration
	shape       stringConcatShape
	grammar     string
	count       uint8
	root        uint8
	nodes       [5]stringConcatNode
}

type stringLocalAssignmentDecision struct {
	kind   stringLocalDecisionKind
	shape  stringConcatShape
	proof  stringConcatProof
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

func resolveStringConcatPeer(proc, item syntax.Item, name string, direct bool) (longLocalDeclaration, bool) {
	d, ok := uniqueProcedureScalar(proc, item, name)
	src := proc.Span.Source()
	if !ok || !strings.EqualFold(d.Type.Text, "String") || d.Span.Source() != src {
		return longLocalDeclaration{}, false
	}
	binding, ok := bodyStringBinding(proc, item, name)
	if !ok || binding.Name != d.Name || binding.Type != d.Type {
		return longLocalDeclaration{}, false
	}
	start, end := d.Span.Bounds()
	_, afterName := d.Name.Span.Bounds()
	if !longLocalToken(src, d.Name, start, end) || !longLocalToken(src, d.Type, afterName, end) {
		return longLocalDeclaration{}, false
	}
	role := boundLocalRole
	if d.Name == proc.Parameters[0].Name {
		role = boundParameterRole
	} else if direct {
		_, headerEnd := proc.Type.Span.Bounds()
		if start < headerEnd || d.PassingMode != syntax.UnknownPassingMode || d.Passing != (syntax.Atom{}) ||
			d.Optional != (syntax.Atom{}) || d.Value != (syntax.Atom{}) {
			return longLocalDeclaration{}, false
		}
		found := false
		for _, stmt := range proc.Body {
			if stmt.Span == item.Span {
				break
			}
			if stmt.Kind == syntax.Local && stmt.Span == d.Span && stmt.Name == d.Name && stmt.Type == d.Type {
				found = true
				break
			}
		}
		if !found {
			return longLocalDeclaration{}, false
		}
	}
	return longLocalDeclaration{boundID{d.Name.Span, role}, d.Name, d.Type, d.Passing}, true
}

func resolveStringConcatLeaf(proc, item syntax.Item, expr *syntax.Expression, direct bool) (stringConcatNode, bool) {
	node := stringConcatNode{kind: expr.Kind, site: expr.Site, typ: "String", left: -1, right: -1}
	switch expr.Kind {
	case syntax.StringExpression:
		if _, ok := decodeStringLiteral(expr.Site.Text); ok {
			node.role = stringConcatLiteral
			return node, true
		}
	case syntax.NameExpression:
		if !syntax.IsPlainIdentifier(expr.Site.Text) {
			break
		}
		if strings.EqualFold(expr.Site.Text, proc.Name.Text) {
			if !resultLocationKnown(proc) {
				break
			}
			node.role = stringConcatResult
			node.declaration = functionResultRead(expr.Site, proc.Name, proc.Type, "String").declaration
			return node, true
		}
		declaration, ok := resolveStringConcatPeer(proc, item, expr.Site.Text, direct)
		if !ok {
			break
		}
		node.declaration = declaration
		if declaration.id.role == boundParameterRole {
			node.role = stringConcatFormal
		} else {
			node.role = stringConcatLocal
		}
		return node, true
	}
	return stringConcatNode{}, false
}

func (r *Result) stringLocalAssignmentSource(proc, item syntax.Item) stringLocalAssignmentDecision {
	destination, ok := r.stringLocalDestinationSource(proc, item)
	if !ok {
		return stringLocalAssignmentDecision{kind: stringLocalUnrelated}
	}
	root := item.Arithmetic
	shape := stringConcatShape(0)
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

func stringLocalEvidenceFromProof(proof stringConcatProof) stringLocalEvidence {
	return stringLocalEvidence{stringLocalDestination: proof.destination, nodes: stringLocalNodes3(proof)}
}

func stringLocalWrapEvidenceFromProof(proof stringConcatProof) stringResultWrapEvidence {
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
			if !decision.proof.matchesFact(fact) {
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

// Find the frozen statement in its owning Function. Only the single result
// concatenation can pass a source recognizer in a child body.
func (m *boundModule) originalStringConcatSite(owner *boundProcedure, item syntax.Item, children bool) (*syntax.Item, *syntax.Item) {
	if m.original == nil || m.original.module.Source != m.source || item.Span.Source() != m.source {
		return nil, nil
	}
	proc, _ := originalProcedureAt(m.original.module, owner.id)
	if proc == nil {
		return nil, nil
	}
	var found *syntax.Item
	var walk func([]syntax.Item) bool
	walk = func(body []syntax.Item) bool {
		for i := range body {
			stmt := &body[i]
			if stmt.Span == item.Span {
				if found != nil || stmt.Kind != item.Kind || stmt.Name != item.Name || stmt.Value != item.Value || stmt.Grammar != item.Grammar {
					return false
				}
				found = stmt
			}
			if children && (!walk(stmt.Body) || !walk(stmt.Alternative)) {
				return false
			}
		}
		return true
	}
	if !walk(proc.Body) {
		return nil, nil
	}
	return proc, found
}

func (m *boundModule) retainsStringLocalProof(proof stringConcatProof) bool {
	switch proof.shape {
	case stringLocalSingleConcat:
		retained, exists := m.original.stringLocals[proof.destination.statement]
		return exists && retained == stringLocalEvidenceFromProof(proof)
	case stringLocalFixedWrap:
		retained, exists := m.original.stringResultWraps[proof.destination.statement]
		return exists && retained == stringLocalWrapEvidenceFromProof(proof)
	default:
		return false
	}
}

func (m *boundModule) bindStringLocalAssignment(owner *boundProcedure, proc *syntax.Item, item syntax.Item, actual *ValueAssignment) *boundAssignment {
	original, stmt := m.originalStringConcatSite(owner, item, false)
	if stmt == nil {
		return nil
	}
	// Check the live destination and signature before using the frozen proof.
	if live := m.original.checks.stringLocalAssignmentSource(*proc, item); live.kind != stringLocalProven {
		return nil
	}
	decision := m.original.checks.stringLocalAssignmentSource(*original, *stmt)
	if decision.kind != stringLocalProven || !m.retainsStringLocalProof(decision.proof) {
		return nil
	}
	return m.bindStringConcatAssignment(owner, proc, item, decision.proof, actual)
}

// Validate declarations even when no operand reads them. This check has no
// operand position or checked use and does not produce or authorize a read.
func (m *boundModule) validateStringConcatDeclarations(owner *boundProcedure, proc *syntax.Item, proof stringConcatProof) bool {
	ownerID := boundID{proof.destination.result.name.Span, boundProcedureRole}
	if owner.id != ownerID || owner.span != proof.destination.procedure || proc.Span != owner.span ||
		proc.Name != proof.destination.result.name || proc.Type != proof.destination.result.typ ||
		owner.result != proof.destination.result.id || !uniqueStringResultMember(m.original.module, *proc) {
		return false
	}
	originalSymbols := boundSymbols(m.original.module)
	header := proof.destination.result
	header.id = ownerID
	if !header.matches(m, ownerID, proof.destination.private) || !sameBoundSymbol(m.symbols[ownerID], originalSymbols[ownerID]) {
		return false
	}
	decls := []longLocalDeclaration{proof.destination.result, proof.destination.formal, proof.writable}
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
		if !sameBoundSymbol(m.symbols[declaration.id], originalSymbols[declaration.id]) {
			return false
		}
		if declaration.id.role == boundResultRole {
			if !declaration.matches(m, ownerID, false) {
				return false
			}
		} else if _, ok := matchDeclaredStorage(m.symbols, owner, proc, declaration.name, declaration, 0); !ok {
			return false
		}
	}
	if proof.shape == stringLocalFixedWrap {
		for id, symbol := range m.symbols {
			if symbol.owner != ownerID || (id.role != boundLocalRole && id.role != boundParameterRole && id.role != boundResultRole) {
				continue
			}
			for _, declaration := range decls {
				if id != declaration.id && strings.EqualFold(symbol.name.Text, declaration.name.Text) {
					return false
				}
			}
		}
	}
	return true
}

type stringConcatBinding struct {
	proof *stringConcatProof
	owner *boundProcedure
	proc  *syntax.Item
}

func (m *boundModule) bindStringConcatAssignment(owner *boundProcedure, proc *syntax.Item, item syntax.Item, proof stringConcatProof, actual *ValueAssignment) *boundAssignment {
	retained := checkedStringAssignment(&m.original.checks, item.Span)
	if proof.destination.statement != item.Span || !proof.matchesFact(actual) || !proof.matchesFact(retained) ||
		!m.validateStringConcatDeclarations(owner, proc, proof) {
		return nil
	}
	mode := stringResultRoot
	if proof.shape == stringLocalFixedWrap || proof.shape == stringResultDoubleConcat {
		mode = stringChainRoot
	}
	binding := stringConcatBinding{proof: &proof, owner: owner, proc: proc}
	value, ok := makeBoundOperand(actual.expression, m.symbols, resultContext{
		header: proc.Name, raw: item.Arithmetic, mode: mode, concat: &binding, position: proof.root,
	})
	if !ok {
		return nil
	}
	dst := typedResultDestination{owner.id, proof.writable, proof.destination.target}
	return dst.bindLet(m, actual, value)
}

func (n stringConcatNode) matchesChecked(e *checkedExpression) bool {
	result := boundID{}
	if n.role == stringConcatResult {
		result = n.declaration.id
	}
	return e != nil && e.kind == n.kind && e.site == n.site && e.operator == n.operator && e.typ == n.typ &&
		e.declaration == n.declaration.name && e.result == result &&
		e.stringComparison == "" && e.operandType == "" && e.operand == nil && e.call == nil &&
		e.intrinsic == intrinsic.Invalid && e.arguments == nil && e.array == nil && e.arrayBound == nil &&
		(e.left != nil) == (n.left >= 0) && (e.right != nil) == (n.right >= 0)
}

func (p *stringConcatProof) matchesCheckedTree(index uint8, e *checkedExpression) bool {
	n := p.nodes[index]
	return n.matchesChecked(e) && (n.left < 0 ||
		p.matchesCheckedTree(uint8(n.left), e.left) && p.matchesCheckedTree(uint8(n.right), e.right))
}

func (p *stringConcatProof) matchesFact(a *ValueAssignment) bool {
	if a == nil || p.count == 0 || !p.matchesCheckedTree(p.root, a.expression) {
		return false
	}
	head := *a
	head.expression = nil
	return head == p.assignmentHead()
}

func (p *stringConcatProof) matchesBoundTree(index uint8, value boundValue) bool {
	n := p.nodes[index]
	binary := value.binary
	value.binary = nil
	read := declaredRead{use: n.site, declaration: n.declaration, typ: n.typ}
	if !read.matchesBoundLeaf(value) {
		return false
	}
	if n.left < 0 {
		return binary == nil
	}
	identity := letConversion{"String", "String"}
	return binary != nil && binary.operator == n.operator && binary.stringComparison == "" &&
		binary.leftConversion == identity && binary.rightConversion == identity &&
		p.matchesBoundTree(uint8(n.left), binary.left) && p.matchesBoundTree(uint8(n.right), binary.right)
}

func (m *boundModule) matchesStringConcatAssignment(owner *boundProcedure, proc *syntax.Item, proof stringConcatProof, retained *ValueAssignment, actual *boundAssignment) bool {
	if actual == nil || actual.integer != nil || !proof.matchesFact(actual.association) ||
		!proof.matchesFact(retained) || !m.validateStringConcatDeclarations(owner, proc, proof) {
		return false
	}
	dst := typedResultDestination{owner.id, proof.writable, proof.destination.target}
	return dst.matchesLet(m, actual.association, "String") &&
		actual.target == (boundLocation{id: proof.writable.id, site: proof.destination.target, typ: "String"}) &&
		actual.conversion == (letConversion{"String", "String"}) && proof.matchesBoundTree(proof.root, actual.value)
}

func (r *Result) proveStringLocalAssignment(proc, item syntax.Item, destination stringLocalDestination, shape stringConcatShape) (stringConcatProof, bool) {
	if shape == stringLocalFixedWrap {
		if item.Grammar != "assignment_statement" && item.Grammar != "let_statement" {
			return stringConcatProof{}, false
		}
		formal, ok := copyUniqueDeclaration(proc, proc.Parameters[0].Name.Text)
		if !ok || !reflect.DeepEqual(formal, proc.Parameters[0]) {
			return stringConcatProof{}, false
		}
	}
	return proveStringConcat(proc, item, destination, destination.local, shape)
}

// Require the left-associated tree before descending. All leaves and operators
// are checked against the same original snapshot and the assignment bounds.
func proveStringConcat(proc, item syntax.Item, destination stringLocalDestination, writable longLocalDeclaration, shape stringConcatShape) (stringConcatProof, bool) {
	p := stringConcatProof{destination: destination, writable: writable, shape: shape, grammar: item.Grammar}
	start, stop := item.Value.Span.Bounds()
	if shape != stringLocalFixedWrap {
		_, start = item.Name.Span.Bounds()
		_, stop = item.Span.Bounds()
	}
	src := proc.Span.Source()
	leftDepth := 0
	if shape == stringLocalFixedWrap || shape == stringResultDoubleConcat {
		leftDepth = 1
	}
	reads := 0
	var visit func(*syntax.Expression, int) (uint8, bool)
	visit = func(expr *syntax.Expression, depth int) (uint8, bool) {
		if !plainChainNode(expr) || int(p.count) >= len(p.nodes) ||
			!longLocalToken(src, expr.Site, start, stop) {
			return 0, false
		}
		var node stringConcatNode
		if depth != 0 {
			if !chainBinary(src, expr) {
				return 0, false
			}
			left, ok := visit(expr.Left, depth-1)
			if !ok {
				return 0, false
			}
			right, ok := visit(expr.Right, 0)
			if !ok || int(p.count) >= len(p.nodes) {
				return 0, false
			}
			node = stringConcatNode{kind: expr.Kind, site: expr.Site, operator: expr.Operator,
				typ: "String", left: int8(left), right: int8(right)}
		} else {
			if expr.Left != nil || expr.Right != nil || expr.Operator != (syntax.Atom{}) {
				return 0, false
			}
			var ok bool
			node, ok = resolveStringConcatLeaf(proc, item, expr, shape != stringResultSingleConcat)
			if !ok {
				return 0, false
			}
			if node.role == stringConcatResult {
				reads++
			}
		}
		index := p.count
		p.nodes[index] = node
		p.count++
		return index, true
	}
	root, ok := visit(item.Arithmetic, leftDepth+1)
	if !ok || reads != 1 {
		return p, false
	}
	p.root = root
	if shape == stringLocalFixedWrap &&
		(p.nodes[0].role != stringConcatLiteral || p.nodes[1].role != stringConcatResult || p.nodes[3].role != stringConcatLiteral) {
		return p, false
	}
	return p, true
}

func (p stringConcatProof) assignment() ValueAssignment {
	if p.count == 0 || int(p.count) > len(p.nodes) || p.root >= p.count {
		return ValueAssignment{}
	}
	var facts [5]*checkedExpression
	for i := uint8(0); i < p.count; i++ {
		node := p.nodes[i]
		fact := &checkedExpression{kind: node.kind, site: node.site, operator: node.operator, typ: node.typ}
		if node.role == stringConcatResult {
			fact.declaration = node.declaration.name
			fact.result = node.declaration.id
		} else if node.role == stringConcatFormal || node.role == stringConcatLocal {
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
	a := p.assignmentHead()
	a.expression = facts[p.root]
	return a
}

func (p *stringConcatProof) assignmentHead() ValueAssignment {
	target := p.writable
	return ValueAssignment{Span: p.destination.statement, Target: p.destination.target,
		Declaration: target.name, TargetType: target.typ, FunctionResult: target.id.role == boundResultRole,
		Value: p.nodes[p.root].site, SourceType: "String"}
}

func stringLocalNodes3(p stringConcatProof) [3]stringChainNode {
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

func stringLocalNodes5(p stringConcatProof) [5]stringChainNode {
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

func stringLocalProofFromNodes(destination stringLocalDestination, shape stringConcatShape, grammar string, nodes []stringChainNode) stringConcatProof {
	var p stringConcatProof
	p.destination, p.writable, p.shape, p.grammar, p.count = destination, destination.local, shape, grammar, uint8(len(nodes))
	if len(nodes) != 3 && len(nodes) != 5 {
		p.count = 0
		return p
	}
	for i, node := range nodes {
		role := stringConcatRole(0)
		if node.kind == syntax.StringExpression {
			role = stringConcatLiteral
		} else if node.kind == syntax.NameExpression {
			switch node.decl.id.role {
			case boundResultRole:
				role = stringConcatResult
			case boundParameterRole:
				role = stringConcatFormal
			case boundLocalRole:
				role = stringConcatLocal
			}
		}
		p.nodes[i] = stringConcatNode{kind: node.kind, site: node.site, operator: node.operator,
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
