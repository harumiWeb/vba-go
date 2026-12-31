package compile

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// The declaration index describes a single closed namespace. The syntax and
// statement order remain in the module's existing source evidence.
type declaredStringScope struct {
	owner          boundID
	procedure      source.Span
	firstStatement int
	names          map[string]longLocalDeclaration
	extensionSite  source.Span
	lowercaseSite  source.Span
	selectionSite  source.Span
	runtime        bool
	twoStrings     bool
}

func completeDeclaredStringSource(module syntax.Module) bool {
	return module.TokenInventoryComplete && len(module.Recovery) == 0 && len(module.MissingLetExpressions) == 0
}

func declaredStringProcedure(module syntax.Module, runtime bool) (*syntax.Item, bool) {
	items := module.Items
	explicit := len(items) == 2 && items[0].Kind == syntax.Explicit
	if explicit {
		items = items[1:]
	}
	if len(items) != 1 || !completeDeclaredStringSource(module) {
		return nil, explicit
	}
	if !declaredStringSignature(&items[0], runtime) {
		return nil, explicit
	}
	return &items[0], explicit
}

func declaredStringSignature(proc *syntax.Item, runtime bool) bool {
	if proc.Kind != syntax.Function || proc.Private || !strings.EqualFold(proc.Type.Text, "String") ||
		(len(proc.Parameters) != 1 && !(runtime && len(proc.Parameters) == 2)) {
		return false
	}
	for _, formal := range proc.Parameters {
		if !requiredScalarByVal(formal) || !strings.EqualFold(formal.Type.Text, "String") {
			return false
		}
	}
	return true
}

func findDeclaredStringScope(module syntax.Module, sites map[source.Span][]stringLocalDirectSite, runtime bool) *declaredStringScope {
	proc, _ := declaredStringProcedure(module, runtime)
	if proc == nil {
		return nil
	}
	src := module.Source
	start, end := proc.Span.Bounds()
	nameStart, _ := proc.Name.Span.Bounds()
	if !longLocalToken(src, proc.Name, start, end) ||
		!strings.EqualFold(strings.Join(strings.Fields(src.Text()[start:nameStart]), " "), "Public Function") {
		return nil
	}
	p := &declaredStringScope{
		owner:      boundID{proc.Name.Span, boundProcedureRole},
		procedure:  proc.Span,
		names:      make(map[string]longLocalDeclaration),
		runtime:    runtime,
		twoStrings: len(proc.Parameters) == 2,
	}
	add := func(d syntax.Item, role boundRole) bool {
		key := strings.ToLower(d.Name.Text)
		lo, hi := d.Span.Bounds()
		_, afterName := d.Name.Span.Bounds()
		if d.Span.Source() != src || !scalarDeclaration(d) || !syntax.IsPlainIdentifier(d.Name.Text) ||
			!strings.EqualFold(d.Type.Text, "String") || !longLocalToken(src, d.Name, lo, hi) ||
			!longLocalToken(src, d.Type, afterName, hi) || p.names[key].id != (boundID{}) {
			return false
		}
		p.names[key] = longLocalDeclaration{boundID{d.Name.Span, role}, d.Name, d.Type, d.Passing}
		return true
	}
	_, afterProcName := proc.Name.Span.Bounds()
	headerTypeStart, previous := proc.Type.Span.Bounds()
	if proc.Span.Source() != src || !add(*proc, boundResultRole) {
		return nil
	}
	nextFormal := afterProcName
	for i, formal := range proc.Parameters {
		formalStart, formalEnd := formal.Span.Bounds()
		formalNameStart, _ := formal.Name.Span.Bounds()
		if formalStart < nextFormal || formalEnd > headerTypeStart ||
			!longLocalToken(src, formal.Passing, formalStart, formalNameStart) ||
			!add(formal, boundParameterRole) {
			return nil
		}
		if p.twoStrings {
			separator := "("
			if i == 1 {
				separator = ","
			}
			_, typeEnd := formal.Type.Span.Bounds()
			if strings.TrimSpace(src.Text()[nextFormal:formalStart]) != separator || typeEnd != formalEnd {
				return nil
			}
		}
		nextFormal = formalEnd
	}
	if p.twoStrings {
		afterParameters := strings.TrimSpace(src.Text()[nextFormal:headerTypeStart])
		afterParen, closed := strings.CutPrefix(afterParameters, ")")
		if !closed || !strings.EqualFold(strings.TrimSpace(afterParen), "As") {
			return nil
		}
	}
	for i, stmt := range proc.Body {
		lo, hi := stmt.Span.Bounds()
		owners := sites[stmt.Span]
		if stmt.Span.Source() != src || lo < previous || hi <= lo || hi > end || len(owners) != 1 ||
			owners[0].procedure != proc.Span || owners[0].sourceIndex != i {
			return nil
		}
		previous = hi
		if stmt.Kind == syntax.Local {
			if i != p.firstStatement || stmt.Grammar != "variable_declaration" || !add(stmt, boundLocalRole) {
				return nil
			}
			p.firstStatement++
			continue
		}
		if !directScalarAssignment(stmt) {
			return nil
		}
	}
	return p
}

func directScalarAssignment(stmt syntax.Item) bool {
	return (stmt.Grammar == "assignment_statement" || stmt.Grammar == "let_statement") &&
		(stmt.Kind == syntax.Assignment || stmt.Kind == syntax.ArithmeticAssignment || stmt.Kind == syntax.ValueAssignment) &&
		syntax.IsPlainIdentifier(stmt.Name.Text) && stmt.Qualifier == (syntax.Atom{}) && stmt.Member == (syntax.Atom{}) &&
		len(stmt.Indices) == 0 && !stmt.ArrayAccessSpan.HasLocation() && len(stmt.Body) == 0 && len(stmt.Alternative) == 0
}

func (p *declaredStringScope) isStringPair(owner boundID) bool {
	return p != nil && p.twoStrings && p.owner == owner
}

func (p *declaredStringScope) shadows(name string) bool {
	key := strings.ToLower(name)
	return p.names[key].id != (boundID{}) || p.names[strings.TrimSuffix(key, "$")].id != (boundID{})
}

func (p *declaredStringScope) destination(use syntax.Atom) typedResultDestination {
	return typedResultDestination{p.owner, p.names[strings.ToLower(use.Text)], use}
}

func groupedStringLiteral(raw *syntax.Expression) bool {
	if raw == nil || raw.Kind != syntax.GroupExpression {
		return false
	}
	src := raw.Site.Span.Source()
	lo, hi := raw.Site.Span.Bounds()
	for raw != nil && raw.Kind == syntax.GroupExpression {
		if !longLocalToken(src, raw.Site, lo, hi) {
			return false
		}
		lo, hi = raw.Site.Span.Bounds()
		lo++
		hi--
		raw = raw.Left
	}
	return raw != nil && raw.Kind == syntax.StringExpression && longLocalToken(src, raw.Site, lo, hi)
}

// collectDeclarations and checkWithBindings keep the directive section
// open across module variables. Check the normalized directive against the
// declaration index without imposing the single-procedure closure shape.
func matchesExplicitDirective(module syntax.Module, explicit bool) bool {
	for i := range module.Items {
		item := &module.Items[i]
		if item.Kind == syntax.ModuleVariable {
			continue
		}
		if item.Kind == syntax.Explicit {
			return explicit && item.Span.Source() == module.Source
		}
		break
	}
	return !explicit
}

// Only (nil, true) establishes that no declaration proof is needed. Use the
// original declaration inventory to distinguish other explicit profiles from
// a lost procedure or an incomplete token inventory in a possible closure.
func requiredDeclaredStringScope(module syntax.Module, checked *Result) (*declaredStringScope, bool) {
	src, names := module.Source, checked.moduleNames
	if !src.IsValid() || !names.complete {
		return nil, false
	}
	// Other explicit profiles have their own source and coverage checks.
	explicit := names.explicit
	if !matchesExplicitDirective(module, explicit) || !matchesExplicitDirective(checked.sourceModule, explicit) {
		return nil, false
	}
	var original *syntax.Item
	if len(names.procedures) == 1 && len(names.variables) == 0 {
		for _, entries := range names.procedures {
			if len(entries) != 1 {
				return nil, false
			}
			original = &entries[0]
		}
	}
	if original == nil || !declaredStringSignature(original, checked.runtimeVariantSlice) {
		return nil, explicit && (len(module.Items) != 2 || !declaredStringSignature(&module.Items[1], checked.runtimeVariantSlice))
	}
	if original.Span.Source() != src || original.Name.Span.Source() != src {
		return nil, false
	}
	owner := boundID{original.Name.Span, boundProcedureRole}
	extension := declaredStringExtensions(src, original)
	if extension.lowercase.HasLocation() && !checked.runtimeVariantSlice {
		return nil, false
	}
	required := len(original.Parameters) == 2 || !explicit || extension.first.HasLocation()
	for _, inventory := range []syntax.Module{module, checked.sourceModule} {
		if inventory.Source != src || !completeDeclaredStringSource(inventory) ||
			!slices.Equal(inventory.StringDateTokens, names.stringTokens) || len(inventory.Items) == 0 {
			return nil, false
		}
		proc, _ := originalProcedureAt(inventory, owner)
		if proc == nil || proc.Span != original.Span || proc.Name != original.Name || !declaredStringSignature(proc, checked.runtimeVariantSlice) {
			return nil, false
		}
		// Leave unrelated legacy expressions to their own operation checks.
		if required {
			if len(inventory.Items) != len(module.Items) || !reflect.DeepEqual(proc, original) {
				return nil, false
			}
		} else if declaredStringExtensions(src, proc).first.HasLocation() {
			return nil, false
		}
	}
	if !required {
		return nil, true
	}
	p := findDeclaredStringScope(module, stringLocalDirectSites(module), checked.runtimeVariantSlice)
	if p != nil {
		p.extensionSite = extension.first
		p.lowercaseSite = extension.lowercase
		if p.runtime {
			p.selectionSite = extension.selection
		}
	}
	return p, p != nil
}

type stringExtensionSites struct {
	first, lowercase, selection source.Span
}

func (sites *stringExtensionSites) note(span source.Span, id intrinsic.ID) {
	if !sites.first.HasLocation() {
		sites.first = span
	}
	if id == intrinsic.LCaseString && !sites.lowercase.HasLocation() {
		sites.lowercase = span
	}
}

func declaredStringExtensions(src source.Snapshot, proc *syntax.Item) stringExtensionSites {
	var sites stringExtensionSites
	for _, stmt := range proc.Body {
		lo, hi := stmt.Value.Span.Bounds()
		switch stmt.Kind {
		case syntax.ArithmeticAssignment:
			if stmt.Arithmetic != nil && stmt.Arithmetic.Site == stmt.Value && groupedStringLiteral(stmt.Arithmetic) {
				sites.note(stmt.Value.Span, intrinsic.Invalid)
			} else {
				sites.visit(src, stmt.Arithmetic, lo, hi, false)
			}
		case syntax.ValueAssignment:
			rhs := syntax.Expression{Kind: syntax.FunctionCallExpression, Site: stmt.Value, Call: stmt.Expression}
			sites.visit(src, &rhs, lo, hi, false)
		}
	}
	return sites
}

// Use original tokens and walk in source order, independently of checked IDs.
// The outer intrinsic can establish the first extension before its actuals.
func (sites *stringExtensionSites) visit(src source.Snapshot, raw *syntax.Expression, lo, hi int, withinCase bool) {
	if raw == nil || !longLocalToken(src, raw.Site, lo, hi) {
		return
	}
	start, end := raw.Site.Span.Bounds()
	switch raw.Kind {
	case syntax.GroupExpression:
		sites.visit(src, raw.Left, start+1, end-1, withinCase)
	case syntax.BinaryExpression:
		opStart, opEnd := raw.Operator.Span.Bounds()
		if longLocalToken(src, raw.Operator, start, end) {
			sites.visit(src, raw.Left, start, opStart, withinCase)
			sites.visit(src, raw.Right, opEnd, end, withinCase)
		}
	case syntax.FunctionCallExpression:
		call := raw.Call
		if call == nil || call.Kind != syntax.SimpleValueCall || call.Span != raw.Site.Span ||
			!longLocalToken(src, call.Name, start, end) {
			return
		}
		def, ok := lookupDeclaredStringIntrinsic(call.Name.Text, true)
		if !ok {
			return
		}
		caseCall := isASCIICaseIntrinsic(def.ID)
		if caseCall {
			sites.note(call.Span, def.ID)
		}
		if !withinCase && !sites.selection.HasLocation() && isDeclaredStringSelection(def.ID) &&
			len(call.Arguments) == 2 && directDeclaredStringActual(call.Arguments[0]) {
			sites.selection = call.Span
		}
		_, nameEnd := call.Name.Span.Bounds()
		for _, arg := range call.Arguments {
			if !longLocalToken(src, arg.Value, nameEnd+1, end-1) {
				continue
			}
			child := arg.Expression
			if child == nil {
				child = arg.Group
			}
			if child == nil || child.Site != arg.Value {
				continue
			}
			lo, hi := arg.Value.Span.Bounds()
			if def.ID == intrinsic.TrimString && groupedStringLiteral(child) {
				sites.note(arg.Value.Span, intrinsic.Invalid)
			}
			sites.visit(src, child, lo, hi, withinCase || caseCall)
		}
	}
}

func (p *declaredStringScope) matchesScope(checked *declaredStringScope) bool {
	if p == nil || checked == nil {
		return p == checked
	}
	return p.owner == checked.owner && p.procedure == checked.procedure && p.firstStatement == checked.firstStatement &&
		p.extensionSite == checked.extensionSite && p.lowercaseSite == checked.lowercaseSite &&
		p.selectionSite == checked.selectionSite && p.runtime == checked.runtime &&
		p.twoStrings == checked.twoStrings && maps.Equal(p.names, checked.names)
}

func (r *Result) noteDeclaredStringExpression(proc syntax.Item, span source.Span) bool {
	p := r.declaredString
	if p == nil || p.procedure != proc.Span {
		return false
	}
	if !p.extensionSite.HasLocation() {
		p.extensionSite = span
	}
	return true
}

// Discharge implicit mode only after every normalized statement has a checked
// String assignment with independently verified declarations and operands.
func (r *Result) finishDeclaredStringScope(explicit bool) bool {
	p := r.declaredString
	r.declaredString = nil
	if p == nil || explicit && !p.twoStrings && !p.extensionSite.HasLocation() || len(r.Gaps) != 0 || len(r.Violations) != 0 {
		return false
	}
	proc := &r.sourceModule.Items[len(r.sourceModule.Items)-1]
	if p.runtime {
		key := strings.ToLower(proc.Name.Text)
		originals := r.moduleNames.procedures[key]
		if len(originals) == 1 {
			sites := declaredStringExtensions(r.sourceModule.Source, &originals[0])
			p.lowercaseSite = sites.lowercase
			p.selectionSite = sites.selection
			if (p.lowercaseSite.HasLocation() || p.selectionSite.HasLocation() || p.twoStrings) && p.extensionSite != sites.first {
				r.gap("compile.string-scope-unverified", sites.first, "The checked String extension does not match its first source occurrence")
				return false
			}
		}
	}
	if !p.matchesCheckedBody(proc, r) {
		if p.extensionSite.HasLocation() || p.twoStrings {
			site := p.extensionSite
			if !site.HasLocation() {
				site = proc.Span
			}
			if p.lowercaseSite.HasLocation() {
				for _, stmt := range proc.Body[p.firstStatement:] {
					lo, hi := stmt.Span.Bounds()
					start, end := site.Bounds()
					if lo <= start && end <= hi {
						site = stmt.Span
						break
					}
				}
			}
			r.gap("compile.string-scope-unverified", site, "The expression requires fully declared String assignments and supported String operands")
		}
		return false
	}
	r.declaredString = p
	return !explicit
}

func (p *declaredStringScope) matchesCheckedBody(proc *syntax.Item, r *Result) bool {
	body := proc.Body[p.firstStatement:]
	if len(r.ValueAssignments) != len(body) || len(r.Assignments) != 0 || len(r.Calls) != 0 {
		return false
	}
	proof := declaredStringBody{p, make(map[boundID]bool)}
	for i, stmt := range body {
		if !proof.matchesAssignment(stmt, &r.ValueAssignments[i], nil) {
			return false
		}
		proof.recordStore(stmt.Name)
	}
	return true
}

type declaredStringBody struct {
	*declaredStringScope
	stored map[boundID]bool
}

func (p declaredStringBody) recordStore(target syntax.Atom) {
	if dst := p.destination(target).declaration.id; dst.role == boundLocalRole {
		p.stored[dst] = true
	}
}

// Match the checked association against raw source even when Bound has not
// been built. At preparation the same contract also checks the actual value,
// operation and Let edge, without constructing a second tree.
func (p declaredStringBody) matchesAssignment(stmt syntax.Item, a *ValueAssignment, bound *boundAssignment) bool {
	if a == nil || !directScalarAssignment(stmt) || a.Span != stmt.Span || a.Value != stmt.Value || a.Target != stmt.Name ||
		a.SourceType != "String" || a.Call != nil || a.arrayTarget != nil || a.longLiteral != nil || a.longResultCopy {
		return false
	}
	dst := p.destination(stmt.Name).declaration
	lo, hi := stmt.Span.Bounds()
	_, afterTarget := stmt.Name.Span.Bounds()
	if (dst.id.role != boundLocalRole && dst.id.role != boundResultRole) ||
		a.FunctionResult != (dst.id.role == boundResultRole) || a.Declaration != dst.name || a.TargetType != dst.typ ||
		!longLocalToken(p.procedure.Source(), stmt.Name, lo, hi) || !longLocalToken(p.procedure.Source(), stmt.Value, afterTarget, hi) {
		return false
	}
	var v *boundValue
	if bound != nil {
		if bound.integer != nil || bound.target != (boundLocation{id: dst.id, site: stmt.Name, typ: "String"}) ||
			bound.conversion != (letConversion{"String", "String"}) {
			return false
		}
		v = &bound.value
	}
	valueStart, valueEnd := stmt.Value.Span.Bounds()
	if p.lowercaseSite.HasLocation() || p.twoStrings {
		text := p.procedure.Source().Text()
		targetStart, _ := stmt.Name.Span.Bounds()
		prefix := strings.Trim(text[lo:targetStart], " \t")
		if strings.Trim(text[afterTarget:valueStart], " \t") != "=" || valueEnd != hi ||
			stmt.Grammar == "let_statement" && !strings.EqualFold(prefix, "Let") ||
			stmt.Grammar == "assignment_statement" && prefix != "" ||
			!matchesLowercaseAssignmentPayload(stmt) {
			return false
		}
	}
	switch stmt.Kind {
	case syntax.Assignment:
		if a.expression != nil || stmt.Arithmetic != nil || stmt.Expression != nil {
			return false
		}
		read := declaredRead{use: stmt.Value, owner: p.owner, typ: "String"}
		if stmt.LiteralKind == syntax.StringExpression {
			if _, ok := decodeStringLiteral(stmt.Value.Text); !ok {
				return false
			}
		} else {
			read.declaration = p.names[strings.ToLower(stmt.Value.Text)]
			if stmt.LiteralKind != 0 || !p.allowsRead(read.declaration) {
				return false
			}
		}
		return a.SourceDeclaration == read.declaration.name && (v == nil || read.matchesBoundLeaf(*v))
	case syntax.ArithmeticAssignment:
		return stmt.Arithmetic != nil && stmt.Arithmetic.Site == stmt.Value && a.SourceDeclaration == (syntax.Atom{}) &&
			p.matchesExpression(stmt.Arithmetic, a.expression, v, valueStart, valueEnd, outsideStringCase, false)
	case syntax.ValueAssignment:
		rhs := syntax.Expression{Kind: syntax.FunctionCallExpression, Site: stmt.Value, Call: stmt.Expression}
		return a.SourceDeclaration == (syntax.Atom{}) && p.matchesExpression(&rhs, a.expression, v, valueStart, valueEnd, outsideStringCase, false)
	}
	return false
}

func matchesLowercaseAssignmentPayload(stmt syntax.Item) bool {
	payload := syntax.Item{
		Kind: stmt.Kind, Span: stmt.Span, Name: stmt.Name, Value: stmt.Value, Grammar: stmt.Grammar,
	}
	switch stmt.Kind {
	case syntax.Assignment:
		payload.LiteralKind = stmt.LiteralKind
	case syntax.ArithmeticAssignment:
		payload.Arithmetic = stmt.Arithmetic
	case syntax.ValueAssignment:
		payload.Expression = stmt.Expression
	}
	return reflect.DeepEqual(stmt, payload)
}

func (p declaredStringBody) allowsRead(d longLocalDeclaration) bool {
	return ordinaryStringRead(d) && (!p.twoStrings || d.id.role != boundLocalRole || p.stored[d.id])
}

func ordinaryStringRead(d longLocalDeclaration) bool {
	return d.id.role == boundLocalRole || d.id.role == boundParameterRole
}

// Each operand owns all of its portion of the expression apart from
// the padding between the original tokens.
func declaredStringOperandFills(src source.Snapshot, raw *syntax.Expression, lo, hi int) bool {
	if raw == nil || !longLocalToken(src, raw.Site, lo, hi) {
		return false
	}
	start, end := raw.Site.Span.Bounds()
	text := src.Text()
	return strings.Trim(text[lo:start], " \t") == "" && strings.Trim(text[end:hi], " \t") == ""
}

type stringCaseContext uint8

const (
	outsideStringCase stringCaseContext = iota
	unverifiedStringCaseArgument
	verifiedStringCaseArgument
)

func isDeclaredStringSelection(id intrinsic.ID) bool {
	return id == intrinsic.LeftString || id == intrinsic.RightString
}

func directDeclaredStringActual(arg syntax.Argument) bool {
	return arg.Expression == nil && arg.Group == nil && syntax.IsPlainIdentifier(arg.Value.Text)
}

func (p declaredStringBody) matchesExpression(raw *syntax.Expression, checked *checkedExpression, value *boundValue, lo, hi int, caseContext stringCaseContext, withinSubstring bool) bool {
	if raw == nil || checked == nil || checked.kind != raw.Kind || checked.site != raw.Site || checked.operator != raw.Operator ||
		checked.typ != "String" || checked.result != (boundID{}) || checked.stringComparison != "" || checked.operandType != "" ||
		checked.call != nil || checked.array != nil || checked.arrayBound != nil || checked.operand != nil ||
		!longLocalToken(p.procedure.Source(), raw.Site, lo, hi) ||
		value != nil && (value.site != raw.Site || value.typ != "String") {
		return false
	}
	// Strip only the payload selected by this raw node. Other payloads must
	// be absent, including conversions from a different operator profile.
	head := *checked
	leaf := declaredRead{use: raw.Site, owner: p.owner, typ: "String"}
	var bound boundValue
	if value != nil {
		bound = *value
	}
	start, end := raw.Site.Span.Bounds()
	strictSource := withinSubstring || p.lowercaseSite.HasLocation() || p.twoStrings
	if strictSource && (raw.Qualifier != (syntax.Atom{}) || raw.Member != (syntax.Atom{}) ||
		raw.Kind != syntax.FunctionCallExpression && (raw.Call != nil || raw.ArrayIndices != nil)) {
		return false
	}
	switch raw.Kind {
	case syntax.StringExpression:
		if strictSource && (raw.Left != nil || raw.Right != nil || raw.Operator != (syntax.Atom{})) {
			return false
		}
		if _, ok := decodeStringLiteral(raw.Site.Text); !ok {
			return false
		}
	case syntax.NameExpression:
		if strictSource && (raw.Left != nil || raw.Right != nil || raw.Operator != (syntax.Atom{})) {
			return false
		}
		leaf.declaration = p.names[strings.ToLower(raw.Site.Text)]
		if !p.allowsRead(leaf.declaration) || head.declaration != leaf.declaration.name {
			return false
		}
		head.declaration = syntax.Atom{}
	case syntax.GroupExpression:
		if !strings.HasPrefix(raw.Site.Text, "(") || !strings.HasSuffix(raw.Site.Text, ")") ||
			!declaredStringOperandFills(p.procedure.Source(), raw.Left, start+1, end-1) ||
			strictSource && (raw.Right != nil || raw.Operator != (syntax.Atom{})) {
			return false
		}
		if value != nil && bound.group == nil ||
			!p.matchesExpression(raw.Left, head.left, bound.group, start+1, end-1, caseContext, withinSubstring) {
			return false
		}
		head.left, bound.group = nil, nil
	case syntax.BinaryExpression:
		opStart, opEnd := raw.Operator.Span.Bounds()
		src := p.procedure.Source()
		if raw.Operator.Text != "&" || !longLocalToken(src, raw.Operator, start, end) ||
			!declaredStringOperandFills(src, raw.Left, start, opStart) ||
			!declaredStringOperandFills(src, raw.Right, opEnd, end) {
			return false
		}
		var left, right *boundValue
		if value != nil {
			b := bound.binary
			identity := letConversion{"String", "String"}
			if b == nil || b.operator != raw.Operator || b.stringComparison != "" ||
				b.leftConversion != identity || b.rightConversion != identity {
				return false
			}
			left, right = &b.left, &b.right
		}
		if !p.matchesExpression(raw.Left, head.left, left, start, opStart, caseContext, withinSubstring) || !p.matchesExpression(raw.Right, head.right, right, opEnd, end, caseContext, withinSubstring) {
			return false
		}
		head.left, head.right, bound.binary = nil, nil, nil
	case syntax.FunctionCallExpression:
		call := raw.Call
		if call == nil || call.Kind != syntax.SimpleValueCall || call.Span != raw.Site.Span ||
			!call.ArgumentsKnown || p.shadows(call.Name.Text) ||
			!longLocalToken(p.procedure.Source(), call.Name, start, end) {
			return false
		}
		def, ok := lookupDeclaredStringIntrinsic(call.Name.Text, p.runtime)
		if !ok || head.intrinsic != def.ID {
			return false
		}
		caseCall := isASCIICaseIntrinsic(def.ID)
		directSelection := p.selectionSite.HasLocation() && caseContext == outsideStringCase && isDeclaredStringSelection(def.ID)
		substringCall := p.runtime && (caseContext == verifiedStringCaseArgument && isDeclaredStringSelection(def.ID) || directSelection)
		arity := 1
		if substringCall {
			arity = 2
		} else if def.ID != intrinsic.TrimString && !caseCall {
			return false
		}
		if len(call.Arguments) != arity || len(head.arguments) != arity {
			return false
		}
		var operands []boundValue
		if value != nil {
			if bound.intrinsic != def.ID || len(bound.arguments) != arity {
				return false
			}
			operands = bound.arguments
		}
		arg := call.Arguments[0]
		if arg.Label != (syntax.Atom{}) || arg.Omitted != (syntax.Atom{}) {
			return false
		}
		child := expressionForStringCallArgument(arg)
		if directSelection {
			decl := p.names[strings.ToLower(arg.Value.Text)]
			if !directDeclaredStringActual(arg) ||
				decl.id.role != boundParameterRole && !(decl.id.role == boundLocalRole && p.stored[decl.id]) {
				return false
			}
		}
		_, nameEnd := call.Name.Span.Bounds()
		// A verified ASCII case call opens the runtime extension for its String argument.
		// The context is passed to its child, never to a sibling or another assignment.
		verifiedArguments := p.runtime && (caseContext == verifiedStringCaseArgument || caseCall || strictSource || directSelection) &&
			p.matchesStringCallSource(raw, directSelection)
		if (substringCall || strictSource || def.ID == intrinsic.LCaseString) && !verifiedArguments {
			return false
		}
		if substringCall && !matchesDeclaredStringLength(call.Arguments[1], head.arguments[1], declaredStringOperand(operands, 1)) {
			return false
		}
		childCase := caseContext
		if caseCall || caseContext != outsideStringCase {
			childCase = unverifiedStringCaseArgument
			if verifiedArguments && (caseCall || caseContext == verifiedStringCaseArgument) {
				childCase = verifiedStringCaseArgument
			}
		}
		if child.Site != arg.Value || !p.matchesExpression(child, head.arguments[0], declaredStringOperand(operands, 0),
			nameEnd+1, end-1, childCase, substringCall || withinSubstring) {
			return false
		}
		head.intrinsic, head.arguments = intrinsic.Invalid, nil
		bound.intrinsic, bound.arguments = intrinsic.Invalid, nil
	default:
		return false
	}
	return head.declaration == (syntax.Atom{}) && head.left == nil && head.right == nil &&
		head.intrinsic == intrinsic.Invalid && head.arguments == nil && (value == nil || leaf.matchesBoundLeaf(bound))
}

// Verify real delimiters and distinct positional argument sites before walking
// the operands. The normal parser shares the Expression and Group pointers
// for a parenthesized actual.
func (p *declaredStringScope) matchesStringCallSource(raw *syntax.Expression, directSelection bool) bool {
	call := raw.Call
	strict := directSelection || p.lowercaseSite.HasLocation() || p.twoStrings
	if raw.Operator != (syntax.Atom{}) || raw.Qualifier != (syntax.Atom{}) || raw.Member != (syntax.Atom{}) ||
		raw.Left != nil || raw.Right != nil ||
		raw.ArrayIndices != nil && len(raw.ArrayIndices) != len(call.Arguments) ||
		call.Qualifier != (syntax.Atom{}) || call.Member != (syntax.Atom{}) {
		return false
	}
	if strict && !reflect.DeepEqual(*call, syntax.Item{
		Kind: syntax.SimpleValueCall, Span: call.Span, Name: call.Name, Arguments: call.Arguments, ArgumentsKnown: true,
	}) {
		return false
	}
	src := p.procedure.Source()
	nameStart, nameEnd := call.Name.Span.Bounds()
	start, end := call.Span.Bounds()
	if nameStart != start || nameEnd >= end-1 || src.Text()[end-1] != ')' {
		return false
	}
	suffix := src.Text()[nameEnd : end-1]
	afterName := strings.TrimLeft(suffix, " \t")
	if len(afterName) == 0 || afterName[0] != '(' {
		return false
	}
	previous := nameEnd + len(suffix) - len(afterName) + 1
	for i, arg := range call.Arguments {
		if arg.Label != (syntax.Atom{}) || arg.Omitted != (syntax.Atom{}) ||
			!longLocalToken(src, arg.Value, previous, end-1) {
			return false
		}
		// The parser can also retain a subscript candidate for the same
		// occurrence. It cannot supply or replace a call argument.
		if raw.ArrayIndices != nil && (raw.ArrayIndices[i] == nil || raw.ArrayIndices[i].Site != arg.Value ||
			strict && !reflect.DeepEqual(raw.ArrayIndices[i], expressionForStringCallArgument(arg))) {
			return false
		}
		start, stop := arg.Value.Span.Bounds()
		separator := ""
		if i > 0 {
			separator = ","
		}
		if strings.Trim(src.Text()[previous:start], " \t") != separator {
			return false
		}
		if arg.Group != nil && (arg.Group != arg.Expression || arg.Group.Kind != syntax.GroupExpression) ||
			arg.Expression != nil && (arg.Expression.Site != arg.Value ||
				arg.Group == nil && arg.Expression.Kind != syntax.FunctionCallExpression && arg.Expression.Kind != syntax.BinaryExpression) {
			return false
		}
		previous = stop
	}
	return strings.Trim(src.Text()[previous:end-1], " \t") == ""
}

func declaredStringOperand(operands []boundValue, i int) *boundValue {
	if operands == nil {
		return nil
	}
	return &operands[i]
}

func matchesDeclaredStringLength(arg syntax.Argument, checked *checkedExpression, value *boundValue) bool {
	if arg.Expression != nil || arg.Group != nil || checked == nil ||
		checked.kind != syntax.NumberExpression || checked.site != arg.Value || checked.typ != "Integer" ||
		checked.operator != (syntax.Atom{}) || checked.declaration != (syntax.Atom{}) || checked.result != (boundID{}) ||
		checked.stringComparison != "" || checked.operandType != "" || checked.left != nil || checked.right != nil ||
		checked.operand != nil || checked.call != nil || checked.intrinsic != intrinsic.Invalid || checked.arguments != nil ||
		checked.array != nil || checked.arrayBound != nil {
		return false
	}
	_, ok := smallInteger(arg.Value.Text)
	leaf := declaredRead{use: arg.Value, typ: "Integer"}
	return ok && (value == nil || leaf.matchesBoundLeaf(*value))
}

func (m *boundModule) validateDeclaredStringOperations(proc *boundProcedure) error {
	if m.original == nil || m.original.module.Source != m.source {
		return unsupported("declared String source inventory is unavailable", proc.span)
	}
	originalModule := m.original.module
	original, duplicate := originalProcedureAt(originalModule, proc.id)
	if original == nil || duplicate != nil || original.Span != proc.span {
		return unsupported("procedure does not match the source inventory", proc.span)
	}
	checked := &m.original.checks
	p, known := requiredDeclaredStringScope(originalModule, checked)
	if !known {
		return unsupported("cannot determine the declared String obligation from source", proc.span)
	}
	if !p.matchesScope(checked.declaredString) || p == nil && m.declaredString != (boundID{}) {
		return unsupported("declared String source proof is missing or inconsistent", proc.span)
	}
	if p == nil {
		return nil
	}
	if proc.id != p.owner || proc.span != p.procedure || m.declaredString != p.owner {
		return unsupported("declared String procedure does not match its source", p.procedure)
	}
	d := p.names[strings.ToLower(original.Name.Text)]
	if proc.result != d.id || len(proc.parameters) != len(original.Parameters) {
		return unsupported("declared String signature does not match its source", p.procedure)
	}
	for i, formal := range original.Parameters {
		if proc.parameters[i] != p.names[strings.ToLower(formal.Name.Text)].id {
			return unsupported("declared String formal does not match its position in source", formal.Name.Span)
		}
	}
	if err := p.validateStorage(m.symbols, d); err != nil {
		return err
	}
	body := original.Body[p.firstStatement:]
	if len(body) != len(proc.operations) ||
		(p.twoStrings || p.selectionSite.HasLocation()) && len(checked.ValueAssignments) != len(body) {
		return unsupported("declared String operations do not cover the source body", p.procedure)
	}
	proof := declaredStringBody{p, make(map[boundID]bool)}
	for i, stmt := range body {
		op := proc.operations[i]
		a := op.assignment
		if a == nil || op != (boundOperation{span: stmt.Span, assignment: a}) ||
			!proof.matchesAssignment(stmt, a.association, a) ||
			(p.twoStrings || p.selectionSite.HasLocation()) && !reflect.DeepEqual(a.association, &checked.ValueAssignments[i]) {
			return unsupported("declared String assignment does not match its source", stmt.Span)
		}
		proof.recordStore(stmt.Name)
	}
	return nil
}

// Compare the live storage catalog to declarations proved in the original source.
func (p *declaredStringScope) validateStorage(symbols map[boundID]boundSymbol, result longLocalDeclaration) error {
	d := result
	d.id = p.owner
	if !d.matchesSymbol(symbols, p.owner, false) {
		return unsupported("declared String procedure symbol does not match its source", d.name.Span)
	}
	for id, symbol := range symbols {
		if symbol.owner == p.owner && (id.role == boundLocalRole || id.role == boundParameterRole || id.role == boundResultRole) &&
			p.names[strings.ToLower(symbol.name.Text)].id != id {
			return unsupported("unexpected declared String storage", symbol.name.Span)
		}
	}
	for _, decl := range p.names {
		if !decl.matchesSymbol(symbols, p.owner, false) {
			return unsupported("declared String storage does not match its source", decl.name.Span)
		}
	}
	return nil
}
