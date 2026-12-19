package compile

import (
	"reflect"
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
	formalIndex, operationIndex   int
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

func publicStringCopySource(proc, item syntax.Item) (publicStringCopyEvidence, bool) {
	var p publicStringCopyEvidence
	if !publicStringCopyProfile(proc) || item.Kind != syntax.Assignment || !syntax.IsPlainIdentifier(item.Name.Text) ||
		!syntax.IsPlainIdentifier(item.Value.Text) || item.LiteralKind != 0 || item.Expression != nil || item.Arithmetic != nil ||
		item.Comparison != nil || item.Qualifier != (syntax.Atom{}) || item.Member != (syntax.Atom{}) ||
		len(item.Indices) != 0 || item.ArrayAccessSpan.HasLocation() || len(item.Body) != 0 || len(item.Alternative) != 0 ||
		strings.EqualFold(item.Name.Text, proc.Name.Text) {
		return p, false
	}
	formalIndex := -1
	for i, formal := range proc.Parameters {
		if strings.EqualFold(formal.Name.Text, item.Value.Text) {
			if formalIndex != -1 || !requiredScalarByVal(formal) || !strings.EqualFold(formal.Type.Text, "String") {
				return p, false
			}
			formalIndex = i
		}
	}
	if formalIndex < 0 {
		return p, false
	}
	formal := proc.Parameters[formalIndex]
	src, start := proc.Span.Source(), 0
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
		return p, false
	}
	uniqueFormal, ok := copyUniqueDeclaration(proc, formal.Name.Text)
	if !ok || uniqueFormal.Name != formal.Name || uniqueFormal.Type != formal.Type || uniqueFormal.Passing != formal.Passing {
		return p, false
	}
	local, ok := copyUniqueDeclaration(proc, item.Name.Text)
	if !ok || !strings.EqualFold(local.Type.Text, "String") || local.PassingMode != syntax.UnknownPassingMode ||
		local.Passing != (syntax.Atom{}) || local.Optional != (syntax.Atom{}) || local.Value != (syntax.Atom{}) {
		return p, false
	}
	localStart, localEnd := local.Span.Bounds()
	_, localNameEnd := local.Name.Span.Bounds()
	if local.Span.Source() != src || localStart < headerEnd || localEnd > stmt ||
		!longLocalToken(src, local.Name, localStart, localEnd) || !longLocalToken(src, local.Type, localNameEnd, localEnd) {
		return p, false
	}
	direct, preceding := false, false
	for _, raw := range proc.Body {
		if raw.Kind == syntax.Local {
			if !direct && raw.Span == local.Span && raw.Name == local.Name && raw.Type == local.Type {
				preceding = true
			}
			continue
		}
		if raw.Span == item.Span {
			if direct || !reflect.DeepEqual(raw, item) {
				return p, false
			}
			direct, p.operationIndex = true, start
		}
		start++
	}
	if !direct || !preceding {
		return p, false
	}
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

func (r *Result) publicStringCopyAssignment(proc, item syntax.Item) (ValueAssignment, bool) {
	p, ok := publicStringCopySource(proc, item)
	if !ok {
		return ValueAssignment{}, false
	}
	defs := r.moduleNames.procedures[strings.ToLower(proc.Name.Text)]
	if len(defs) != 1 || defs[0].Name != proc.Name || defs[0].Span != proc.Span || defs[0].Private != proc.Private ||
		len(r.moduleNames.variables[strings.ToLower(proc.Name.Text)]) != 0 {
		return ValueAssignment{}, false
	}
	for _, name := range r.unknownModuleNames {
		if strings.EqualFold(name.Text, proc.Name.Text) {
			return ValueAssignment{}, false
		}
	}
	return p.assignment(), true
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
			count := 0
			for _, a := range dst.checks.ValueAssignments {
				if a.Span == item.Span && reflect.DeepEqual(a, p.assignment()) {
					count++
				}
			}
			if count == 1 {
				if dst.publicCopies == nil {
					dst.publicCopies = make(map[source.Span]publicStringCopyEvidence)
				}
				dst.publicCopies[p.statement] = p
			}
		}
	}
}

func (m *boundModule) bindPublicStringCopy(proc, item syntax.Item, a *ValueAssignment) *boundAssignment {
	p, ok := publicStringCopySource(proc, item)
	if !ok || m.original == nil || m.original.module.Source != m.source || proc.Span.Source() != m.source ||
		m.original.publicCopies[item.Span] != p || !reflect.DeepEqual(*a, p.assignment()) {
		return nil
	}
	originalSymbols := boundSymbols(m.original.module)
	for _, id := range []boundID{p.owner, {p.header.Span, boundResultRole}, p.parameter, p.destination} {
		symbol, exists := m.symbols[id]
		expected, known := originalSymbols[id]
		if !exists || !known || !reflect.DeepEqual(symbol, expected) {
			return nil
		}
	}
	return &boundAssignment{target: boundLocation{id: p.destination, site: p.target, typ: "String"},
		value: boundValue{site: p.value, typ: "String", declaration: p.parameter}, association: a, conversion: letConversion{"String", "String"}}
}

// Reconstruct each original direct-body position before actual lowering and
// slot allocation. No marker on a mutable assignment can waive this check.
func (m *boundModule) validatePublicStringCopyPreparation(proc *boundProcedure) error {
	fail := func(site source.Span) error {
		return unsupported("Public String copy lacks matching source, checked and Bound evidence", site)
	}
	var originals []publicStringCopyEvidence
	var raw *syntax.Item
	if m.original != nil {
		for i := range m.original.module.Items {
			p := &m.original.module.Items[i]
			if (boundID{p.Name.Span, boundProcedureRole}) == proc.id {
				if raw != nil {
					return fail(p.Span)
				}
				raw = p
			}
		}
		if raw != nil {
			for _, item := range raw.Body {
				if p, ok := publicStringCopySource(*raw, item); ok {
					originals = append(originals, p)
				}
			}
		}
	}
	if len(originals) != 0 {
		if m.original.module.Source != m.source {
			return fail(originals[0].statement)
		}
		if raw == nil || raw.Span != proc.span || len(raw.Parameters) != len(proc.parameters) ||
			proc.result != (boundID{raw.Name.Span, boundResultRole}) {
			return fail(originals[0].statement)
		}
		for i, formal := range raw.Parameters {
			if proc.parameters[i] != (boundID{formal.Name.Span, boundParameterRole}) {
				return fail(originals[0].statement)
			}
		}
		for _, p := range originals {
			matched := false
			for _, item := range raw.Body {
				if item.Span != p.statement {
					continue
				}
				proof, ok := publicStringCopySource(*raw, item)
				if matched || !ok || proof != p || p.operationIndex >= len(proc.operations) {
					return fail(p.statement)
				}
				a := p.assignment()
				expected := m.bindPublicStringCopy(*raw, item, &a)
				op := proc.operations[p.operationIndex]
				if expected == nil || op.span != p.statement || !reflect.DeepEqual(op.assignment, expected) ||
					op.call != nil || op.branch != nil || op.loop != nil || op.doWhile != nil || op.jump != nil ||
					op.label != nil || op.exit != nil || op.redim != nil {
					return fail(p.statement)
				}
				matched = true
			}
			if !matched {
				return fail(p.statement)
			}
		}
	}
	// Also reject an unwitnessed bare parameter->local String operation. Group
	// and concatenation controls keep their existing independent value trees.
	var walk func([]boundOperation, bool) error
	walk = func(ops []boundOperation, direct bool) error {
		for index, op := range ops {
			if a := op.assignment; a != nil && a.target.array == nil && !m.symbols[proc.id].private && a.target.id.role == boundLocalRole &&
				a.target.typ == "String" && a.value.declaration.role == boundParameterRole {
				if m.original == nil {
					return fail(op.span)
				}
				p, ok := m.original.publicCopies[op.span]
				if !ok || !direct || p.operationIndex != index || p.owner != proc.id || p.target != a.target.site || p.value != a.value.site {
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
	return walk(proc.operations, true)
}
