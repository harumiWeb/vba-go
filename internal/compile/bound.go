package compile

import (
	"maps"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// All types here are private implementation details. This is a Go-owned view of
// the existing checked facts, not a new resolver, public format or executable IR.
type boundRole uint8

const (
	boundProcedureRole boundRole = iota + 1
	boundLocalRole
	boundParameterRole
	boundResultRole
	boundLabelRole
	boundModuleVariableRole
)

// IDs are only meaningful in these source snapshots. Role separates a Function
// declaration from its implicit result location, which share a source token.
type boundID struct {
	declaration source.Span
	role        boundRole
}

type boundSymbol struct {
	id                      boundID
	name, typ               syntax.Atom
	owner                   boundID
	kind                    syntax.Kind
	passingMode             syntax.PassingMode
	passing                 syntax.Atom
	optional                syntax.Atom
	defaultValue            syntax.Atom
	paramArray, arrayBounds syntax.Atom
	private                 bool
	arrayDimensions         []syntax.ArrayBound
	dynamicArray            bool
}

// The inventory preserves normalized declarations, including those with pending
// checks. Only operations below carry checked binding facts. Diagnostics/holes
// prevent the declaration inventory from masquerading as a verified program.
type boundModule struct {
	source          source.Snapshot
	original        *boundSourceEvidence // Independent source and checked witnesses for actual preparation.
	symbols         map[boundID]boundSymbol
	procedures      []boundProcedure
	coverage        boundCoverage // Static binding/type/shape coverage only; never implies executable support.
	execution       boundExecutionSupport
	byrefArguments  []boundByRefArgument        // Static locations, never runtime aliases or proof of executable support.
	mixedSites      map[source.Span]source.Span // Named statement to original RHS, independently of procedure proofs.
	mixedCalls      map[source.Span]*Call
	selectorOrigins map[boundID]map[source.Span]selectorFormal
	selectorCalls   []selectorCall
	declaredString  boundID // Set when execution requires the declared String source proof.

	doubleIfSnapshot source.Snapshot
	doubleIfSite     source.Span // Admission site for the closed runtime branch profile.

	// Only owners of selected copies have entries in these inventories.
	basicCopySource   map[boundID]*basicCopySource
	basicCopyChecked  map[boundID][]int
	basicCopyReceipts map[boundID][]basicCopyReceipt
	resultArithmetic  resultArithmeticEvidence
}

// Execution support is tracked separately from static coverage. A complete
// bound module does not imply that each operation has lowering/runtime support.
type boundExecutionSupport struct {
	state       boundExecutionState
	span        source.Span
	unavailable []source.Span // Statically complete operations without a lowering/runtime implementation.
}

type boundExecutionState uint8

const (
	boundExecutionNotImplemented boundExecutionState = iota + 1
)

type boundProcedure struct {
	id            boundID
	span          source.Span
	execution     boundExecutionSupport
	parameters    []boundID // Declaration order, independently of actual argument order.
	result        boundID
	operations    []boundOperation // Selected source order; declarations are in symbols.
	cases         []caseEvidence   // Independent witnesses for direct Select operations.
	longLocals    []longLocalEvidence
	stringChains  []stringChainEvidence
	stringConcats []stringResultConcatReceipt
	mixedNamed    []mixedProof
	trimActuals   []trimActualReceipt
}

type boundCoverage struct {
	gaps       []diagnostic.Diagnostic
	violations []Violation
	holes      []source.Span // Module items/statements without complete supported facts.
}

// complete concerns only coverage of this limited internal representation. Even
// true is not a public compile verdict, reference evidence or execution support.
func (c boundCoverage) complete() bool {
	return len(c.gaps) == 0 && len(c.violations) == 0 && len(c.holes) == 0
}

type boundProject struct {
	modules  []*boundModule
	coverage boundCoverage // Project gaps remain separate from module-local coverage.
}

func (p *boundProject) complete() bool {
	if !p.coverage.complete() {
		return false
	}
	for _, m := range p.modules {
		if !m.coverage.complete() {
			return false
		}
	}
	return true
}

// A parameter location identifies a declaration, never an allocated cell.
// Its boundSymbol retains ByRef mode; caller ownership/aliasing stays pending.
type boundLocation struct {
	id    boundID
	site  syntax.Atom
	typ   string
	array *boundArrayElement
}

type boundArrayElement struct {
	index        boundValue
	lower, upper int32
	span         source.Span
	dynamic      bool
	variant      bool
	external     bool
}

// boundByRefArgument links a direct Long local use to a required Long formal.
// Locations identify declarations, not allocated cells or a runtime alias plan.
// It supports only a static call node; it does not authorize executable lowering.
type boundByRefArgument struct {
	call              source.Span
	association       argumentAssociation
	actual, parameter boundLocation
	passingMode       syntax.PassingMode
}

// Leaf values retain their spelling/span, checked source type and optional
// declaration. Arithmetic/comparison/group nodes preserve structure and conversion edges;
// none of these nodes evaluates a guest value.
type boundValue struct {
	site              syntax.Atom
	typ               string
	declaration       boundID
	call              *boundCall
	binary            *boundBinary
	group             *boundValue
	unary             *boundValue
	unarySpan         source.Span
	array             *boundArrayElement
	intrinsic         intrinsic.ID
	arguments         []boundValue
	arrayBound        bool
	arrayBoundUpper   bool
	arrayBoundVariant bool
}

// Conversion edges record static Let compatibility, not evaluated guest values.
type letConversion struct{ from, to string }

type boundBinary struct {
	operator                        syntax.Atom
	stringComparison                string
	left, right                     boundValue
	leftConversion, rightConversion letConversion
}

type boundAssignment struct {
	target      boundLocation
	value       boundValue
	integer     *Assignment      // Reuse the original checked Integer value.
	association *ValueAssignment // Reuse Function/result/Long association evidence.
	conversion  letConversion
}

type boundArgument struct {
	fact        Argument
	value       boundValue
	parameter   boundLocation
	formalIndex uint32
	passingMode syntax.PassingMode
}

type boundCall struct {
	fact       *Call
	target     boundID
	result     boundID           // Zero for Sub; present even when a Function value is discarded.
	arguments  []boundArgument   // Actual source order; formalIndex links each value to its parameter.
	omitted    []omittedArgument // Declared defaults, separately in formal order; not actual values.
	paramArray *boundParamArray  // Partial static association only; never an initialized array.
}

type boundParamArray struct {
	parameter boundID
	elements  []boundArgument // Suffix source order; each parameter target is a Variant element.
}

type boundOperation struct {
	span       source.Span
	assignment *boundAssignment
	call       *boundCall
	jump       *Jump
	target     boundID // Label target for a jump, declaration ID for a label marker.
	label      *syntax.Atom
	branch     *boundIf
	loop       *boundFor
	doWhile    *boundDoWhile
	exit       *boundExit
	redim      *boundRedim
}

type boundRedim struct {
	target       boundID
	lower, upper int32
	preserve     bool
}

// A branch is structural even when its condition/body has holes. It is not
// executable control flow; child operations never join the parent's sequence.
type boundIf struct {
	condition         boundValue
	contextType       string
	conversion        *letConversion
	then, otherwise   []boundOperation
	elseSite, endSite syntax.Atom
}

type boundDoWhile struct {
	condition   boundValue
	contextType string
	conversion  *letConversion
	body        []boundOperation
	until       bool
}

func boundSymbols(module syntax.Module) map[boundID]boundSymbol {
	symbols := make(map[boundID]boundSymbol)
	visitBoundDeclarations(module, func(symbol boundSymbol) {
		symbol.arrayDimensions = slices.Clone(symbol.arrayDimensions)
		symbols[symbol.id] = symbol
	})
	return symbols
}

// Emit normalized declaration values. Each inventory owns any array bounds
// that it retains from the declaration.
func visitBoundDeclarations(module syntax.Module, visit func(boundSymbol)) {
	for _, proc := range module.Items {
		if proc.Kind == syntax.ModuleVariable {
			id := boundID{proc.Name.Span, boundModuleVariableRole}
			visit(boundSymbol{id: id, name: proc.Name, typ: proc.Type, kind: proc.Kind})
			continue
		}
		if proc.Kind != syntax.Sub && proc.Kind != syntax.Function {
			continue
		}
		owner := boundID{proc.Name.Span, boundProcedureRole}
		visit(boundSymbol{id: owner, name: proc.Name, typ: proc.Type, owner: owner, kind: proc.Kind, private: proc.Private})
		if proc.Kind == syntax.Function {
			id := boundID{proc.Name.Span, boundResultRole}
			visit(boundSymbol{id: id, name: proc.Name, typ: proc.Type, owner: owner, kind: proc.Kind})
		}
		for _, parameter := range proc.Parameters {
			id := boundID{parameter.Name.Span, boundParameterRole}
			visit(boundSymbol{id: id, name: parameter.Name, typ: parameter.Type, owner: owner, kind: parameter.Kind,
				passingMode: parameter.PassingMode, passing: parameter.Passing, optional: parameter.Optional,
				defaultValue: parameter.Value, paramArray: parameter.ParamArray, arrayBounds: parameter.ArrayBounds})
		}
		for _, item := range proc.Body {
			switch item.Kind {
			case syntax.Local:
				id := boundID{item.Name.Span, boundLocalRole}
				visit(boundSymbol{id: id, name: item.Name, typ: item.Type, owner: owner, kind: item.Kind,
					arrayDimensions: item.ArrayDimensions, dynamicArray: item.DynamicArrayDeclaration})
			case syntax.Label:
				id := boundID{item.Name.Span, boundLabelRole}
				visit(boundSymbol{id: id, name: item.Name, owner: owner, kind: item.Kind})
			}
		}
	}
}

// No name lookup occurs here: every association is keyed by the exact declaration
// span selected by the binder. A missing ID leaves a hole, never a fake target.
func boundStorage(symbols map[boundID]boundSymbol, declaration syntax.Atom) boundID {
	for _, role := range []boundRole{boundLocalRole, boundParameterRole, boundModuleVariableRole} {
		id := boundID{declaration.Span, role}
		if symbol, ok := symbols[id]; ok && symbol.paramArray.Text == "" {
			return id
		}
	}
	return boundID{}
}

func makeBoundCall(fact *Call, symbols map[boundID]boundSymbol, preserveStaticByRef bool) *boundCall {
	// Named mixed calls need their independently witnessed enclosing assignment.
	if fact == nil || markedMixedFact(fact) || trimExpressionCall(fact) {
		return nil
	}
	return assembleBoundCall(fact, symbols, preserveStaticByRef)
}

func assembleBoundCall(fact *Call, symbols map[boundID]boundSymbol, preserveStaticByRef bool) *boundCall {
	if !fact.ArgumentsChecked && fact.paramArray == nil && !(preserveStaticByRef && fact.byrefStaticComplete) {
		return nil
	}
	c := &boundCall{fact: fact, target: boundID{fact.Declaration.Span, boundProcedureRole}}
	if _, ok := symbols[c.target]; !ok {
		return nil
	}
	if fact.ProcedureKind == syntax.Function {
		c.result = boundID{fact.Declaration.Span, boundResultRole}
	}
	if preserveStaticByRef && fact.byrefStaticComplete && !fact.ArgumentsChecked {
		// Preserve complete direct ByRef associations in actual source order.
		// These are declaration identities, not executable aliases or storage.
		c.omitted = slices.Clone(fact.omitted)
		for _, association := range fact.associations {
			formalIndex := slices.IndexFunc(fact.parameters, func(parameter syntax.Item) bool { return parameter.Name.Span == association.parameter.Name.Span })
			if formalIndex < 0 {
				return nil
			}
			var evidence *byrefLocalArgument
			for i := range fact.byrefLocals {
				candidate := &fact.byrefLocals[i]
				if candidate.binding != nil && candidate.binding.association.actual.Value.Span == association.actual.Value.Span && candidate.binding.association.parameter.Name.Span == association.parameter.Name.Span {
					evidence = candidate
					break
				}
			}
			if evidence == nil || evidence.binding == nil {
				return nil
			}
			value := boundValue{site: association.actual.Value, typ: "Long", declaration: evidence.binding.actual.id}
			if evidence.arrayElement != nil {
				index, ok := makeBoundExpression(evidence.arrayElement.index, symbols)
				if !ok {
					return nil
				}
				value.array = &boundArrayElement{index: index, lower: evidence.arrayElement.lower, upper: evidence.arrayElement.upper, span: evidence.arrayElement.span, dynamic: evidence.arrayElement.dynamic, variant: evidence.arrayElement.variant}
			}
			c.arguments = append(c.arguments, boundArgument{
				fact:      Argument{Label: association.actual.Label, Expression: association.actual.Value, Parameter: association.parameter.Name, Declaration: evidence.binding.actual.site, SourceType: evidence.binding.actual.typ},
				value:     value,
				parameter: evidence.binding.parameter, formalIndex: uint32(formalIndex), passingMode: evidence.binding.passingMode,
			})
		}
		return c
	}
	if facts := fact.paramArray; facts != nil {
		parameter := boundID{facts.parameter.Name.Span, boundParameterRole}
		if _, ok := symbols[parameter]; !ok {
			return nil
		}
		c.paramArray = &boundParamArray{parameter: parameter}
		bind := func(argument Argument, typ string) (boundArgument, bool) {
			parameter := boundID{argument.Parameter.Span, boundParameterRole}
			if _, ok := symbols[parameter]; !ok {
				return boundArgument{}, false
			}
			value := boundValue{site: argument.Expression, typ: argument.SourceType}
			if argument.Declaration.Span.HasLocation() {
				value.declaration = boundStorage(symbols, argument.Declaration)
				if value.declaration == (boundID{}) {
					return boundArgument{}, false
				}
			}
			return boundArgument{fact: argument, value: value, parameter: boundLocation{id: parameter, site: argument.Parameter, typ: typ}, passingMode: symbols[parameter].passingMode}, true
		}
		for _, argument := range facts.fixed {
			b, ok := bind(argument, "Long")
			if !ok {
				return nil
			}
			c.arguments = append(c.arguments, b)
		}
		for _, argument := range facts.elements {
			b, ok := bind(argument, "Variant")
			if !ok {
				return nil
			}
			c.paramArray.elements = append(c.paramArray.elements, b)
		}
		return c
	}
	for _, omitted := range fact.omitted {
		parameter := boundID{omitted.parameter.Name.Span, boundParameterRole}
		if _, ok := symbols[parameter]; !ok {
			return nil
		}
	}
	c.omitted = slices.Clone(fact.omitted)
	for _, argument := range fact.Arguments {
		parameter := boundID{argument.Parameter.Span, boundParameterRole}
		if _, ok := symbols[parameter]; !ok {
			return nil
		}
		formalIndex := -1
		for index, formal := range fact.parameters {
			if formal.Name.Span == argument.Parameter.Span {
				formalIndex = index
				break
			}
		}
		if formalIndex < 0 {
			return nil
		}
		value := boundValue{site: argument.Expression, typ: argument.SourceType}
		if argument.expression != nil {
			var ok bool
			value, ok = makeBoundExpression(argument.expression, symbols)
			if !ok {
				return nil
			}
		}
		if argument.Declaration.Span.HasLocation() {
			value.declaration = boundStorage(symbols, argument.Declaration)
			if value.declaration == (boundID{}) {
				return nil
			}
		}
		c.arguments = append(c.arguments, boundArgument{fact: argument, value: value, parameter: boundLocation{id: parameter, site: argument.Parameter, typ: executionTypeName(symbols[parameter].typ.Text)}, formalIndex: uint32(formalIndex), passingMode: symbols[parameter].passingMode})
	}
	return c
}

func buildBoundProject(modules []syntax.Module, result *ProjectResult) *boundProject {
	p := &boundProject{coverage: boundCoverage{gaps: slices.Clone(result.Gaps), violations: slices.Clone(result.Violations)}}
	symbols := map[boundID]boundSymbol{}
	for _, module := range modules {
		maps.Copy(symbols, boundSymbols(module))
	}
	for i, module := range modules {
		r := &result.Modules[i].Result
		r.ir = buildBoundModule(module, r, symbols, modules...)
		p.modules = append(p.modules, r.ir)
	}
	return p
}

// The project symbol table can contain several modules. Use the procedure
// currently being assembled and its original statement as independent
// witnesses, even if the target and operand agree on a foreign declaration.
func (m *boundModule) resultContext(proc, item *syntax.Item, a *ValueAssignment) (resultContext, bool) {
	mode := resultAssignmentRoot
	if strings.EqualFold(proc.Type.Text, "String") && mayReadStringResult(item.Arithmetic, a.expression, proc.Name) {
		mode = stringResultRoot
		if !a.FunctionResult || item.Kind != syntax.ArithmeticAssignment || a.Span != item.Span ||
			a.SourceType != "String" || a.SourceDeclaration != (syntax.Atom{}) || a.Call != nil || a.longLiteral != nil {
			return resultContext{}, false
		}
	} else if !a.FunctionResult || item.Kind != syntax.ArithmeticAssignment || !strings.EqualFold(proc.Type.Text, "Long") {
		return resultContext{}, true
	}
	if proc.Kind != syntax.Function || proc.Span.Source() != m.source || proc.Name.Span.Source() != m.source || proc.Type.Span.Source() != m.source ||
		item.Span.Source() != m.source || item.Name.Span.Source() != m.source || item.Value.Span.Source() != m.source ||
		item.Qualifier.Span.HasLocation() || len(item.Indices) != 0 || a.arrayTarget != nil ||
		a.Declaration != proc.Name || a.TargetType != proc.Type || a.Target != item.Name || a.Value != item.Value ||
		!strings.EqualFold(item.Name.Text, proc.Name.Text) || a.expression == nil || a.SourceType != a.expression.typ {
		return resultContext{}, false
	}
	owner := boundID{proc.Name.Span, boundProcedureRole}
	for _, id := range []boundID{owner, {proc.Name.Span, boundResultRole}} {
		s, ok := m.symbols[id]
		if !ok || s.id != id || s.owner != owner || s.kind != syntax.Function || s.name != proc.Name ||
			s.typ != proc.Type || s.dynamicArray || len(s.arrayDimensions) != 0 || s.arrayBounds.Text != "" || s.paramArray.Text != "" {
			return resultContext{}, false
		}
	}
	return resultContext{header: proc.Name, raw: item.Arithmetic, mode: mode}, true
}

func buildBoundModule(module syntax.Module, r *Result, symbols map[boundID]boundSymbol, project ...syntax.Module) *boundModule {
	if guarded := guardDoubleIfAssembly(module, r, symbols); guarded != nil {
		return guarded
	}
	if guarded := guardDeclaredStringAssembly(module, r, symbols); guarded != nil {
		return guarded
	}
	variantEntry := variantArrayDeclaration(module)
	subtotalEntry := variantSubtotalDeclaration(module)
	// Identify the entry from source before retaining evidence or walking any
	// checked expressions. Neither side can unilaterally authorize assembly.
	if (variantEntry != nil) != r.runtimeVariantArrayEntry ||
		variantEntry != nil && !matchesVariantArrayFacts(variantEntry, r, nil, nil) ||
		(subtotalEntry != nil) != r.runtimeVariantSubtotal ||
		subtotalEntry != nil && !matchesSubtotalChecks(module, r, symbols) {
		var span source.Span
		if variantEntry != nil {
			span = variantEntry.Span
		} else if subtotalEntry != nil {
			span = subtotalEntry.Span
		}
		return incompleteBoundAt(module.Source, r, span)
	}
	m := assembleNonDoubleIfModule(module, r, symbols, subtotalEntry, project...)
	if variantEntry != nil && (len(m.procedures) != 1 || !validAssembledVariantEntry(m)) {
		m.coverage.holes = append(m.coverage.holes, variantEntry.Span)
	}
	return m
}

func guardDeclaredStringAssembly(module syntax.Module, r *Result, symbols map[boundID]boundSymbol) *boundModule {
	// Incomplete checking already prevents preparation. For complete
	// checks, establish the source obligation before walking checked operands.
	if len(r.Gaps) == 0 && len(r.Violations) == 0 {
		scope, known := requiredDeclaredStringScope(module, r)
		if !known || !scope.matchesScope(r.declaredString) {
			span := source.Span{}
			if scope != nil {
				span = scope.procedure
			}
			return incompleteBoundAt(module.Source, r, span)
		}
		if scope != nil {
			proc, _ := declaredStringProcedure(module, r.runtimeVariantSlice)
			if !scope.matchesCheckedBody(proc, r) ||
				(scope.twoStrings || scope.lowercaseSite.HasLocation() || scope.selectionSite.HasLocation()) && scope.validateStorage(symbols, scope.names[strings.ToLower(proc.Name.Text)]) != nil {
				return incompleteBoundAt(module.Source, r, scope.procedure)
			}
		}
	}
	return nil
}

func incompleteBoundAt(src source.Snapshot, r *Result, span source.Span) *boundModule {
	return &boundModule{source: src, coverage: boundCoverage{
		gaps: slices.Clone(r.Gaps), violations: slices.Clone(r.Violations), holes: []source.Span{span},
	}}
}

// verifiedSubtotal is the exact item checked by buildBoundModule in this call.
func assembleBoundModule(module syntax.Module, r *Result, symbols map[boundID]boundSymbol, verifiedSubtotal *syntax.Item, project ...syntax.Module) *boundModule {
	if guarded := guardDoubleIfAssembly(module, r, symbols); guarded != nil {
		return guarded
	}
	if guarded := guardDeclaredStringAssembly(module, r, symbols); guarded != nil {
		return guarded
	}
	return assembleNonDoubleIfModule(module, r, symbols, verifiedSubtotal, project...)
}

func assembleNonDoubleIfModule(module syntax.Module, r *Result, symbols map[boundID]boundSymbol, verifiedSubtotal *syntax.Item, project ...syntax.Module) *boundModule {
	// A damaged syntax inventory and a missing marker can both conceal a
	// subtotal from declaration recognition. Stop before retaining evidence
	// or descending into any checked operand.
	for i := range module.Items {
		proc := &module.Items[i]
		if proc != verifiedSubtotal && mixedVariantFormals(*proc) {
			return incompleteBoundAt(module.Source, r, proc.Span)
		}
	}
	m := &boundModule{
		source:    module.Source,
		original:  retainBoundSourceEvidence(module, r),
		symbols:   symbols,
		coverage:  boundCoverage{gaps: slices.Clone(r.Gaps), violations: slices.Clone(r.Violations)},
		execution: boundExecutionSupport{state: boundExecutionNotImplemented},

		basicCopySource:  r.basicCopySource,
		basicCopyChecked: r.basicCopyChecked,
	}
	if r.declaredString != nil {
		m.declaredString = r.declaredString.owner
	}
	for _, call := range r.Calls {
		if call.byrefStaticComplete {
			m.execution.unavailable = append(m.execution.unavailable, call.Span)
		}
		for _, local := range call.byrefLocals {
			if binding := local.binding; binding != nil {
				// Project assembly supplies the target module's parameter symbols.
				// Preserve exact binder IDs; never reconstruct by name here.
				_, actualKnown := symbols[binding.actual.id]
				_, parameterKnown := symbols[binding.parameter.id]
				if actualKnown && parameterKnown {
					m.byrefArguments = append(m.byrefArguments, *binding)
				}
			}
		}
	}
	// Facts are complete before taking their addresses; no subsequent appends are
	// made to these slices. Index only by source identity, never spelling.
	operations := map[source.Span]boundOperation{}
	for i := range r.Assignments {
		a := &r.Assignments[i]
		target := boundStorage(symbols, a.Declaration)
		if target != (boundID{}) {
			operations[a.Span] = boundOperation{span: a.Span, assignment: &boundAssignment{target: boundLocation{id: target, site: a.Target, typ: "Long"}, value: boundValue{site: a.Literal, typ: "Integer"}, integer: a}}
		}
	}
	// Bind value assignments during assembly, where the owning procedure
	// and the normalized RHS are known independently of the checked facts.
	values := make(map[source.Span]*ValueAssignment, len(r.ValueAssignments))
	basicCopies := indexBasicCopies(r)
	resultArithmetic := m.resultArithmetic.index(r)
	m.resultArithmetic.retainDeclarations(module, project)
	for i := range r.ValueAssignments {
		fact := &r.ValueAssignments[i]
		values[fact.Span] = fact
		if site := basicCopies[fact.Span]; site != nil {
			site.facts++
		}
		if site := resultArithmetic[fact.Span]; site != nil {
			site.facts++
			site.actualIndex = i
		}
	}
	doubleEntry, doubleLocals := m.verifiedDoubleBody(module, r)
	if doubleEntry != nil && doubleLocals.locals != 0 {
		m.original.doubleLocalAssignments = r.ValueAssignments
		retainDoubleAssignments(m.original)
	}
	// The second result marks a successful single String result concat.
	bindValue := func(owner *boundProcedure, proc, item *syntax.Item, a *ValueAssignment, arithmetic *resultArithmeticSource) (*boundAssignment, bool) {
		if hasDoubleFormals(*proc) && proc != verifiedSubtotal {
			if doubleEntry == nil || doubleEntry.Span != proc.Span {
				return nil, false
			}
			value, ok := makeBoundOperand(a.expression, symbols, resultContext{doubleEntry: &doubleLocals})
			if !ok {
				return nil, false
			}
			return doubleLocals.bindAssignment(m, *item, a, value), false
		}
		if m.original != nil {
			if _, ok := m.original.stringResultCopies[item.Span]; ok {
				return m.bindStringResultCopy(*proc, *item, a), false
			}
		}
		if !m.original.checks.declaredString.isStringPair(owner.id) && !proc.Private && !a.FunctionResult &&
			a.arrayTarget == nil && basicLocalType(a.TargetType.Text) == "String" &&
			a.SourceType == "String" && a.SourceDeclaration.Span.HasLocation() &&
			publicStringFormalName(*proc, item.Value.Text) {
			return m.bindPublicStringCopy(owner, *proc, *item, a), false
		}
		ctx, valid := m.resultContext(proc, item, a)
		if !valid {
			return nil, false
		}
		if ctx.mode == stringResultRoot {
			assignment := m.bindStringResultConcat(owner, proc, *item, a)
			return assignment, assignment != nil
		}
		if arithmetic != nil {
			if ctx.mode != resultAssignmentRoot {
				return nil, false
			}
			ctx.raw, ctx.longResult = arithmetic.expression, arithmetic
		}
		target := boundStorage(symbols, a.Declaration)
		if a.FunctionResult {
			target = boundID{a.Declaration.Span, boundResultRole}
		}
		value := boundValue{site: a.Value, typ: a.SourceType}
		if a.expression != nil {
			var ok bool
			value, ok = makeBoundOperand(a.expression, symbols, ctx)
			if !ok {
				return nil, false
			}
		} else if a.Call != nil {
			value.call = makeBoundCall(a.Call, symbols, false)
			if value.call == nil {
				return nil, false
			}
		} else if a.SourceDeclaration.Span.HasLocation() {
			value.declaration = boundStorage(symbols, a.SourceDeclaration)
			if value.declaration == (boundID{}) {
				return nil, false
			}
		}
		if arithmetic != nil && a.SourceType == "Long" {
			return arithmetic.destination().bindLet(m, a, value), false
		}
		if scope := m.original.checks.declaredString; scope != nil && scope.owner == owner.id {
			return scope.destination(item.Name).bindLet(m, a, value), false
		}
		var arrayTarget *boundArrayElement
		if a.arrayTarget != nil {
			index, ok := makeBoundExpression(a.arrayTarget.index, symbols)
			if !ok {
				return nil, false
			}
			arrayTarget = &boundArrayElement{index: index, lower: a.arrayTarget.lower, upper: a.arrayTarget.upper, span: a.arrayTarget.span, dynamic: a.arrayTarget.dynamic, variant: a.arrayTarget.variant}
		}
		if _, ok := symbols[target]; ok {
			targetType := "Long"
			if typ := basicLocalType(a.TargetType.Text); typ != "" {
				targetType = typ
			} else if strings.EqualFold(a.TargetType.Text, "Variant") {
				targetType = "Variant"
			} else if r.runtimeVariantSlice && strings.EqualFold(a.TargetType.Text, "Double") {
				targetType = "Double"
			}
			return &boundAssignment{target: boundLocation{id: target, site: a.Target, typ: targetType, array: arrayTarget}, value: value, association: a, conversion: letConversion{a.SourceType, targetType}}, false
		}
		return nil, false
	}
	for _, redim := range r.dynamicRedims {
		id := boundStorage(symbols, redim.name)
		if id != (boundID{}) {
			operations[redim.span] = boundOperation{span: redim.span, redim: &boundRedim{target: id, lower: redim.lower, upper: redim.upper, preserve: redim.preserve}}
		}
	}
	for i := range r.Calls {
		c := &r.Calls[i]
		if call := makeBoundCall(c, symbols, true); call != nil {
			operations[c.Span] = boundOperation{span: c.Span, call: call}
		}
	}
	for i := range r.Jumps {
		j := &r.Jumps[i]
		operations[j.Span] = boundOperation{span: j.Span, jump: j, target: boundID{j.Declaration.Span, boundLabelRole}}
	}
	for _, exit := range r.exits {
		if exit.kind == syntax.ExitFor {
			operations[exit.span] = boundOperation{span: exit.span, exit: &boundExit{kind: exit.kind, loop: exit.loop}}
			continue
		}
		if exit.kind == syntax.ExitDo {
			operations[exit.span] = boundOperation{span: exit.span, exit: &boundExit{kind: exit.kind, doLoop: exit.doLoop}}
			continue
		}
		id := boundID{exit.procedure.Span, boundProcedureRole}
		if _, ok := symbols[id]; ok {
			operations[exit.span] = boundOperation{span: exit.span, exit: &boundExit{procedure: id, kind: exit.kind}}
		}
	}
	labels := map[source.Span]*syntax.Atom{}
	for i := range r.labels {
		labels[r.labels[i].Span] = &r.labels[i]
	}
	conditions := map[source.Span]checkedCondition{}
	for _, c := range r.conditions {
		conditions[c.span] = c
	}
	loops := map[source.Span]checkedFor{}
	for _, c := range r.loops {
		loops[c.span] = c
	}
	var cases []caseEvidence
	var longLocals []longLocalEvidence
	// A failed source inventory supplies no Long origins. The existing
	// assembly path records a coverage hole for a read without a witness.
	longOrigins, _ := m.longLocalOrigins()
	var stringChains []stringChainEvidence
	var mixedNamed []mixedProof
	var mixedDeclarations moduleDeclarations
	m.indexSelectorOrigins(r)
	m.indexMixedCalls(r)
	var unbound map[source.Span]mixedOrigin
	if len(r.mixedNamed) != 0 {
		unbound = make(map[source.Span]mixedOrigin, len(r.mixedNamed))
		for site, origin := range r.mixedNamed {
			unbound[site] = origin
		}
		mixedDeclarations = collectDeclarations(projectModule{attributesKnownEmpty: r.moduleNames.complete}, module)
	}
	var assemble func(*boundProcedure, *syntax.Item, []syntax.Item, syntax.Kind, []resultArithmeticBranch, []boundOperation, int) []boundOperation
	staticOnlyByRefCalls := make(map[source.Span]bool)
	for _, call := range r.Calls {
		if call.byrefStaticComplete {
			staticOnlyByRefCalls[call.Span] = true
		}
	}
	assembleCaseBranch := func(owner *boundProcedure, proc *syntax.Item, items []syntax.Item, before, after source.Span, original []caseStatement, rhs map[source.Span][]caseOperand, path []resultArithmeticBranch) []boundOperation {
		sites, ok := caseStatements(items, before, after)
		if !ok {
			return nil
		}
		var out []boundOperation
		for i, site := range sites {
			// Only an independently witnessed statement in this branch may
			// reach the shared indexes, even if the parent Case was rejected.
			if i >= len(original) || site != original[i] {
				continue
			}
			if !m.caseOperandsMatch(r, *proc, items[i], values[site.span], rhs[site.span]) {
				m.coverage.holes = append(m.coverage.holes, site.span)
				continue
			}
			// This is already the actual branch slice. A selected assignment
			// receipts its position after the preceding Case statements.
			out = assemble(owner, proc, items[i:i+1], syntax.SingleCase, path, out, i)
		}
		return out
	}
	assemble = func(owner *boundProcedure, proc *syntax.Item, items []syntax.Item, parent syntax.Kind, path []resultArithmeticBranch, out []boundOperation, start int) []boundOperation {
		ordinal := start // Case's one-item slices contain assignments only.
		for index, item := range items {
			position := directStatementPosition{index + start, ordinal}
			arithmetic := resultArithmetic[item.Span]
			if item.Kind != syntax.Local {
				ordinal++
			}
			if site := basicCopies[item.Span]; site != nil {
				var assignment *boundAssignment
				if !site.visited {
					assignment = m.bindBasicCopy(owner, proc, item, parent, position, site, values[item.Span])
				}
				site.visited = true
				if arithmetic != nil {
					arithmetic.visited = true
					assignment = nil
				}
				if assignment == nil {
					m.coverage.holes = append(m.coverage.holes, item.Span)
				} else {
					if m.basicCopyReceipts == nil {
						m.basicCopyReceipts = make(map[boundID][]basicCopyReceipt)
					}
					m.basicCopyReceipts[owner.id] = append(m.basicCopyReceipts[owner.id], basicCopyReceipt{site.witness, len(out)})
					out = append(out, boundOperation{span: item.Span, assignment: assignment})
				}
				continue
			}
			if parent != syntax.Unknown && !syntax.StructuredBodyStatement(item, parent) {
				m.coverage.holes = append(m.coverage.holes, item.Span)
				continue
			}
			if item.Kind == syntax.ForNext {
				b := makeBoundFor(item, loops[item.Span], symbols, &m.coverage)
				b.body = assemble(owner, proc, item.Body, syntax.ForNext, arithmeticChild(path, item, false), nil, 0)
				out = append(out, boundOperation{span: item.Span, loop: b})
			} else if item.Kind == syntax.DoWhile || item.Kind == syntax.DoUntil {
				b := &boundDoWhile{contextType: "Boolean", until: item.Kind == syntax.DoUntil}
				if c, ok := conditions[item.Span]; ok {
					b.condition = boundValue{site: c.value.site, typ: c.value.typ}
					b.conversion = c.conversion
					if c.value.left != nil || c.value.operand != nil || c.value.intrinsic != intrinsic.Invalid {
						value, complete := makeBoundExpression(&c.value, symbols)
						if complete {
							b.condition = value
						} else {
							b.conversion = nil
						}
					} else if c.value.declaration.Span.HasLocation() {
						b.condition.declaration = boundStorage(symbols, c.value.declaration)
						if b.condition.declaration == (boundID{}) {
							b.conversion = nil
						}
					}
				}
				if b.conversion == nil {
					m.coverage.holes = append(m.coverage.holes, item.Condition.Site.Span)
				}
				b.body = assemble(owner, proc, item.Body, syntax.DoWhile, arithmeticChild(path, item, false), nil, 0)
				out = append(out, boundOperation{span: item.Span, doWhile: b})
			} else if item.Kind == syntax.SingleCase {
				b := &boundIf{contextType: "Boolean", elseSite: item.Else, endSite: item.End}
				c := conditions[item.Span]
				if f, ok := r.selectorOrigins[item.Span]; ok && !f.resultAssignments(item, values) {
					c.conversion = nil
				}
				if proof, ok := m.bindCase(*proc, item, c, b); ok {
					proof.index = len(out)
					cases = append(cases, proof)
				} else {
					m.coverage.holes = append(m.coverage.holes, item.Span)
				}
				original := c.singleCase
				if original == nil {
					original = r.uncheckedCaseBodies[item.Span]
				}
				if original.ownsCase(*proc, item) {
					b.then = assembleCaseBranch(owner, proc, item.Body, original.clause.Header.Span, original.otherwise.Span, original.yes, original.rhs, arithmeticChild(path, item, false))
					b.otherwise = assembleCaseBranch(owner, proc, item.Alternative, original.otherwise.Span, original.end.Span, original.no, original.rhs, arithmeticChild(path, item, true))
				}
				out = append(out, boundOperation{span: item.Span, branch: b})
			} else if item.Kind == syntax.BlockIf {
				b := &boundIf{contextType: "Boolean", elseSite: item.Else, endSite: item.End}
				if c, ok := conditions[item.Span]; ok {
					b.condition = boundValue{site: c.value.site, typ: c.value.typ}
					b.conversion = c.conversion
					if c.value.left != nil || c.value.operand != nil || c.value.intrinsic != intrinsic.Invalid || c.value.call != nil {
						value, complete := makeBoundExpression(&c.value, symbols)
						if complete && (c.value.call == nil || supportedPrivateBooleanIfCall(value.call, symbols)) {
							b.condition = value
						} else {
							b.conversion = nil
						}
					} else if c.value.declaration.Span.HasLocation() {
						b.condition.declaration = boundStorage(symbols, c.value.declaration)
						if b.condition.declaration == (boundID{}) {
							b.conversion = nil
						}
					}
				}
				if b.conversion == nil {
					m.coverage.holes = append(m.coverage.holes, item.Condition.Site.Span)
				}
				b.then, b.otherwise = assemble(owner, proc, item.Body, syntax.BlockIf, arithmeticChild(path, item, false), nil, 0), assemble(owner, proc, item.Alternative, syntax.BlockIf, arithmeticChild(path, item, true), nil, 0)
				out = append(out, boundOperation{span: item.Span, branch: b})
			} else if item.Kind == syntax.Local {
				continue
			} else if label, ok := labels[item.Name.Span]; item.Kind == syntax.Label && ok {
				out = append(out, boundOperation{span: item.Span, label: label, target: boundID{label.Span, boundLabelRole}})
			} else if a := values[item.Span]; a != nil {
				var assignment *boundAssignment
				var stringConcat, trimActual bool
				var selected *resultArithmeticSource
				if origin, ok := unbound[item.Span]; ok {
					delete(unbound, item.Span)
					if parent == syntax.Unknown {
						var proof mixedProof
						assignment, proof = m.bindMixedNamed(r, mixedDeclarations, *proc, item, a, origin, len(out))
						if assignment != nil {
							mixedNamed = append(mixedNamed, proof)
						}
					}
				} else if _, duplicate := r.mixedNamed[item.Span]; duplicate || m.mixedAssignmentMarked(item.Span, item.Value.Span, a) || rawMixedNamed(r.moduleNames, item) {
					// Missing named evidence must not become ordinary positional storage.
					assignment = nil
				} else if rawLongExpression(r.moduleNames, item) || trimExpressionCall(a.Call) || a.expression != nil && trimExpressionCall(a.expression.call) {
					if parent == syntax.Unknown && item.Expression != nil {
						assignment = m.bindTrimActual(*proc, item, a)
						trimActual = true
					}
				} else if proc.Kind == syntax.Function && strings.EqualFold(proc.Type.Text, "String") && !a.FunctionResult &&
					mayReadStringResult(item.Arithmetic, a.expression, proc.Name) {
					if parent == syntax.Unknown {
						assignment = m.bindStringResultCopy(*proc, item, a)
						if assignment == nil {
							assignment = m.bindStringLocalAssignment(owner, proc, item, a)
						}
					}
				} else if strings.EqualFold(proc.Type.Text, "String") && possibleStringChain(item.Arithmetic, a.expression, proc.Name) {
					if parent == syntax.Unknown {
						var proof stringChainEvidence
						assignment, proof = m.bindStringChain(owner, proc, item, a, len(out))
						if assignment != nil {
							stringChains = append(stringChains, proof)
						}
					}
				} else if a.longResultCopy || proc.Kind == syntax.Function && strings.EqualFold(proc.Type.Text, "Long") &&
					(!a.FunctionResult || !strings.EqualFold(item.Name.Text, proc.Name.Text)) &&
					(longLocalReadSite(*proc, item) || checkedLongResult(a.expression, proc.Name)) {
					if parent == syntax.Unknown {
						var proof longLocalEvidence
						assignment, proof = m.bindLongLocal(longOrigins, owner, proc, item, a, len(out))
						if assignment != nil {
							longLocals = append(longLocals, proof)
						}
					}
				} else if arithmetic != nil || resultArithmeticTarget(*proc, item) {
					if arithmetic.matches(m, owner, proc, &item, position, path, a) {
						selected = arithmetic.source
						assignment, _ = bindValue(owner, proc, &item, a, selected)
					}
				} else {
					assignment, stringConcat = bindValue(owner, proc, &item, a, nil)
				}
				if arithmetic != nil {
					if assignment != nil && selected != nil {
						m.resultArithmetic.record(owner.id, arithmetic, len(out), path, a)
					} else {
						arithmetic.visited = true
						assignment = nil
					}
				}
				if assignment != nil {
					if stringConcat {
						owner.stringConcats = append(owner.stringConcats, stringResultConcatReceipt{
							stringResultConcatSite: stringResultConcatSite{item.Span, position, slices.Clone(path)},
							owner:                  owner.id, operation: len(out), assignment: assignment,
						})
					}
					out = append(out, boundOperation{span: item.Span, assignment: assignment})
					if trimActual {
						owner.trimActuals = append(owner.trimActuals, trimActualReceipt{owner.id, item.Span, len(out) - 1})
					}
				} else {
					m.coverage.holes = append(m.coverage.holes, item.Span)
				}
			} else if arithmetic != nil {
				arithmetic.visited = true
				m.coverage.holes = append(m.coverage.holes, item.Span)
			} else if op, ok := operations[item.Span]; ok && (item.Kind != syntax.ValueAssignment || op.assignment != nil) {
				out = append(out, op)
			} else if staticOnlyByRefCalls[item.Span] {
				// Incompatible direct locations retain the historical static-only
				// treatment; only fully bound Long locations become call operations.
			} else {
				m.coverage.holes = append(m.coverage.holes, item.Span)
			}
		}
		return out
	}
	for i := range module.Items {
		proc := &module.Items[i]
		if proc.Kind != syntax.Sub && proc.Kind != syntax.Function {
			if proc.Kind != syntax.Explicit && proc.Kind != syntax.ModuleVariable {
				m.coverage.holes = append(m.coverage.holes, proc.Span)
			}
			continue
		}
		p := boundProcedure{
			id:        boundID{proc.Name.Span, boundProcedureRole},
			span:      proc.Span,
			execution: boundExecutionSupport{state: boundExecutionNotImplemented, span: proc.Span},
		}
		if proc.Kind == syntax.Function {
			p.result = boundID{proc.Name.Span, boundResultRole}
		}
		for _, parameter := range proc.Parameters {
			p.parameters = append(p.parameters, boundID{parameter.Name.Span, boundParameterRole})
		}
		longLocals = nil
		stringChains = nil
		mixedNamed = nil
		cases = nil
		p.operations = assemble(&p, proc, proc.Body, syntax.Unknown, nil, nil, 0)
		p.longLocals = longLocals
		p.stringChains = stringChains
		p.mixedNamed = mixedNamed
		p.cases = cases
		if m.coverage.complete() && len(m.selectorOrigins) != 0 {
			if site := m.forbiddenSelectorCall(&p); site.HasLocation() {
				m.coverage.holes = append(m.coverage.holes, site)
			} else if site := m.invalidSelectorOrigin(&p); site.HasLocation() {
				m.coverage.holes = append(m.coverage.holes, site)
			}
		}
		m.procedures = append(m.procedures, p)
	}
	if len(unbound) != 0 && m.coverage.complete() {
		m.coverage.holes = append(m.coverage.holes, firstMixedStatement(unbound))
	}
	if m.coverage.complete() {
		if span, ok := firstUnvisitedBasicCopy(basicCopies); ok {
			m.coverage.holes = append(m.coverage.holes, span)
		}
	}
	if m.coverage.complete() {
		if span, ok := firstUnvisitedResultArithmetic(resultArithmetic); ok {
			m.coverage.holes = append(m.coverage.holes, span)
		}
	}
	return m
}

func validAssembledVariantEntry(m *boundModule) bool {
	ok, err := m.validateVariantArrayEntry(&m.procedures[0], false)
	return ok && err == nil
}

func supportedPrivateBooleanIfCall(call *boundCall, symbols map[boundID]boundSymbol) bool {
	if call == nil || call.fact == nil || call.fact.ProcedureKind != syntax.Function || !call.fact.ArgumentsChecked || !strings.EqualFold(call.fact.ReturnType.Text, "Boolean") || len(call.fact.parameters) != 1 || len(call.arguments) != 1 || len(call.fact.Arguments) != 1 || len(call.fact.associations) != 1 {
		return false
	}
	target, ok := symbols[call.target]
	if !ok || !target.private || target.kind != syntax.Function || call.result == (boundID{}) {
		return false
	}
	formal := call.fact.parameters[0]
	argument := call.arguments[0]
	formalType := strings.ToLower(formal.Type.Text)
	return (formalType == "long" || formalType == "string") && formal.PassingMode == syntax.ByVal && formal.Optional.Text == "" && formal.ParamArray.Text == "" && formal.ArrayBounds.Text == "" && argument.parameter.id == (boundID{formal.Name.Span, boundParameterRole}) && strings.EqualFold(argument.parameter.typ, formal.Type.Text) && argument.passingMode == syntax.ByVal && argument.fact.Label.Text == "" && argument.fact.Expression.Text != "" && strings.EqualFold(argument.value.typ, formal.Type.Text) && argument.formalIndex == 0 && call.fact.Arguments[0].Label.Text == "" && strings.EqualFold(call.fact.Arguments[0].SourceType, formal.Type.Text) && call.fact.associations[0].parameter.Name.Span == formal.Name.Span
}
