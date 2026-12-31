// Package compile implements limited internal, specification-based checks for
// standard modules and in-memory projects. It defines no public verdict/profile.
package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/parser"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Input is an abstract named standard-module body, not an exported .bas file.
// AttributesKnownEmpty asserts no additional attributes beyond the supplied
// logical module name; it is never inferred from absent data.
// Reference names/metadata are not supplied by this single-module input;
// every lookup that needs lower tiers remains incomplete.
type Input struct {
	ProjectName, ModuleName, Text string
	AttributesKnownEmpty          bool
}

// Violation records a proved rule breach and its two independently known sites.
// It does not imply that other checks have completed.
type Violation struct {
	Code     diagnostic.Code
	Span     source.Span
	Previous source.Span
}

// Assignment records a statically checked Integer value -> supported Long variable
// Let-coercion. It is evidence of binding, not bytecode or an execution result.
type Assignment struct {
	Span        source.Span
	Target      syntax.Atom
	Declaration syntax.Atom
	Literal     syntax.Atom
	Integer     int16
}

// Call records a resolved procedure target, independently of argument checks or
// value evaluation. ProcedureKind retains the Function/Sub classification.
// Declaration belongs to the target module's snapshot, independently of Span.
type Call struct {
	trimStatement       source.Span   // Finite positional Trim$ actual; direct assignment only.
	mixedStatement      source.Span   // Direct named String/Long assignment, also retained independently on Result.
	parameters          []syntax.Item // Resolved normalized signature, not checked argument values.
	associations        []argumentAssociation
	omitted             []omittedArgument    // Formal order; real explicit-omission sites, never fabricated values/spans.
	argumentsAssociated bool                 // Complete positional/named mapping only, before type/location checks.
	byrefStaticComplete bool                 // All actuals are statically classified direct locations; never a runtime alias plan.
	byrefLocals         []byrefLocalArgument // Static type/location evidence; never checked ByVal values.
	paramArray          *paramArrayArguments // Partial static facts, never ArgumentsChecked or runtime array storage.
	Span                source.Span
	Qualifier           syntax.Atom
	Member              syntax.Atom
	Declaration         syntax.Atom
	ArgumentsChecked    bool
	Arguments           []Argument
	ProcedureKind       syntax.Kind
	ReturnType          syntax.Atom
}

type argumentAssociation struct {
	actual    syntax.Argument
	parameter syntax.Item
}

// paramArrayArguments separates fixed actuals from the ordered variable suffix.
// Types describe static associations only; Variant boxing/reference binding is pending.
type paramArrayArguments struct {
	parameter       syntax.Item
	fixed, elements []Argument
}

// omittedArgument is static default provenance, never an evaluated actual value.
type omittedArgument struct {
	parameter  syntax.Item
	sourceType string
	site       syntax.Atom // Original comma for explicit omission; absent for an unspecified suffix.
}

// byrefLocalArgument retains the existing private inventory of static ByRef facts.
// Direct locals have type compatibility and optional declaration locations.
// Individually grouped values retain their syntax/type without an actual Location.
// It does not provide executable reference binding or a value.
type byrefLocalArgument struct {
	association       argumentAssociation
	declaration       syntax.Atom
	sourceType        string
	compatible        bool                // Exact declared-type match under the pin, not a product compatibility verdict.
	binding           *boundByRefArgument // Static declaration locations only, never an execution operation.
	group             *syntax.Expression  // Non-nil means value classification, not a direct variable reference.
	arrayElement      *checkedArrayElement
	temporaryRequired bool // Value-argument branch of 5.3.1.11; never an allocated/evaluated temporary.
}

// ValueAssignment records a checked static value association, without evaluating
// it. FunctionResult distinguishes the implicit result location from a Dim local.
// Declaration/SourceDeclaration/Call retain their original snapshot ownership.
type ValueAssignment struct {
	Span              source.Span
	Target            syntax.Atom
	Declaration       syntax.Atom
	TargetType        syntax.Atom
	Value             syntax.Atom
	SourceDeclaration syntax.Atom
	SourceType        string
	FunctionResult    bool
	Call              *Call
	expression        *checkedExpression
	longLiteral       *int32 // Exact source token value in the unambiguous decimal Long range; not evaluated code.
	arrayTarget       *checkedArrayElement
	longResultCopy    bool // Private source origin for the bare Long result copy.
}

// Argument records source type and association in source order. The exported
// Arguments slice contains checked ByVal Long facts; private ParamArray facts
// reuse this shape without claiming complete argument checks.
// Declaration is empty for literals, otherwise the local/parameter/module variable.
// These are static facts, not runtime values or an executable conversion plan.
type Argument struct {
	Label       syntax.Atom
	Expression  syntax.Atom
	Parameter   syntax.Atom
	Declaration syntax.Atom
	SourceType  string
	expression  *checkedExpression
}

// Jump records only a statically unique procedure-local label association.
// It is neither executable control flow nor evidence that execution is supported.
type Jump struct {
	Span                   source.Span
	Reference, Declaration syntax.Atom
}

// Result keeps independently proven violations separate from incomplete checks.
// No result here constitutes whole-language acceptance or reference evidence.
type Result struct {
	selectorOrigins         map[source.Span]selectorFormal
	ir                      *boundModule
	mixedNamed              map[source.Span]mixedOrigin
	sourceModule            syntax.Module // Immutable direct-body inventory for source-origin proofs.
	basicCopySource         map[boundID]*basicCopySource
	basicCopyChecked        map[boundID][]int // Indexes into ValueAssignments, recorded at emission.
	resultArithmeticSources map[boundID][]resultArithmeticSource
	resultArithmeticChecked map[boundID][]resultArithmeticChecked
	stringResultConcatSites map[boundID][]stringResultConcatSite
	stringLocalSites        map[source.Span][]stringLocalDirectSite
	declaredString          *declaredStringScope
	moduleNames             moduleDeclarations // Same-module namespace only; no lower-tier absence claim.
	unknownModuleNames      []syntax.Atom      // Collision evidence for String result reads.
	qualifiedLong           func(syntax.Item, syntax.Item, syntax.Atom, syntax.Atom) (syntax.Item, bool)
	typeBindings            []externalTypeBinding
	labels                  []syntax.Atom
	conditions              []checkedCondition
	doubleIfSite            source.Span
	doubleEntrySnapshot     source.Snapshot               // Fixed input of the runtime two-Double entry.
	uncheckedCaseBodies     map[source.Span]*caseEvidence // Branch source witnesses when the selector condition was rejected.
	loops                   []checkedFor
	dynamicRedims           []checkedRedim
	exits                   []checkedExit
	Jumps                   []Jump
	Assignments             []Assignment
	Calls                   []Call
	Violations              []Violation
	Gaps                    []diagnostic.Diagnostic
	ValueAssignments        []ValueAssignment
	runtimeVariantSlice     bool

	runtimeVariantArrayEntry bool
	runtimeVariantSubtotal   bool
}

// Check parses actual source, copies syntax, closes the CST, then checks only
// the stated slice. An error denotes processing failure, never VBA invalidity.
func Check(input Input) (Result, error) {
	snapshot, err := source.NewSnapshot(input.Text)
	if err != nil {
		return Result{}, err
	}
	return checkSource(input, snapshot, false)
}

func checkRuntime(input Input) (Result, error) {
	snapshot, err := source.NewSnapshot(input.Text)
	if err != nil {
		return Result{}, err
	}
	return checkSource(input, snapshot, true)
}

func checkSource(input Input, snapshot source.Snapshot, runtimeVariantSlice bool) (Result, error) {
	module, err := parseSourceInContext(snapshot, nil, runtimeVariantSlice)
	if err != nil {
		return Result{}, err
	}
	r := checkWithRuntime(input, module, runtimeVariantSlice)
	r.ir = buildBoundModule(r.sourceModule, &r, boundSymbols(r.sourceModule))
	return r, nil
}

func parseSource(snapshot source.Snapshot) (syntax.Module, error) {
	return parseSourceWithConditionalBooleans(snapshot, nil)
}

func parseSourceWithConditionalBooleans(snapshot source.Snapshot, constants map[string]bool) (syntax.Module, error) {
	return parseSourceInContext(snapshot, constants, false)
}

func parseSourceInContext(snapshot source.Snapshot, constants map[string]bool, runtime bool) (syntax.Module, error) {
	doc, err := parser.ParseStandardModuleSnapshot(snapshot)
	if err != nil {
		return syntax.Module{}, err
	}
	defer doc.Close()
	if runtime {
		return doc.RuntimeSyntax()
	}
	return doc.SyntaxWithProjectConditionalBooleans(constants)
}

func (r *Result) gap(code diagnostic.Code, span source.Span, message string) {
	// Compatibility path for unaudited sites; wording is not evidence of cause.
	r.gapWithReason(diagnostic.Unclassified, code, span, message)
}

func (r *Result) gapWithReason(reason diagnostic.Reason, code diagnostic.Code, span source.Span, message string) {
	r.Gaps = append(r.Gaps, diagnostic.Diagnostic{Code: code, Kind: diagnostic.Incomplete, Reason: reason, Span: span, Message: message})
}

func check(input Input, module syntax.Module) Result {
	return checkWithRuntime(input, module, false)
}

func checkWithRuntime(input Input, module syntax.Module, runtimeVariantSlice bool) Result {
	return checkWithBindings(input, module, nil, nil, nil, runtimeVariantSlice)
}

func checkWithCalls(input Input, module syntax.Module, bind func(*Result, syntax.Item, syntax.Item)) Result {
	return checkWithBindings(input, module, bind, nil, nil, false)
}

func checkWithBindings(input Input, module syntax.Module, bind func(*Result, syntax.Item, syntax.Item), bindType func(*Result, syntax.Item), bindVariable func(syntax.Item, syntax.Item, syntax.Atom, syntax.Atom) (syntax.Item, bool), runtimeVariantSlice bool) Result {
	module = moduleSyntaxForCheck(module, runtimeVariantSlice)
	// The first two default binding tiers need only this module. Keep the
	// project resolver (and its reference completeness requirements) separate.
	qualified := bind
	declarations := collectDeclarations(projectModule{attributesKnownEmpty: input.AttributesKnownEmpty}, module)
	bind = func(r *Result, proc, call syntax.Item) {
		if call.Kind == syntax.SimpleValueCall {
			if definition, ok := intrinsic.Lookup(call.Name.Text); runtimeVariantSlice && ok && definition.RuntimeOnly && stringIntrinsicShadowed(r, proc, call.Name.Text) {
				r.gap("compile.intrinsic-lookup-unverified", call.Span, "VarType is shadowed in the checked module")
				return
			}
			if definition, ok := intrinsic.Lookup(call.Name.Text); runtimeVariantSlice && ok && definition.RuntimeOnly {
				r.Calls = append(r.Calls, Call{Span: call.Span, Member: call.Name, ArgumentsChecked: true})
				return
			}
			bindSimpleValueCall(r, declarations, proc, call)
		} else if call.Kind == syntax.QualifiedCall && call.Qualifier.Text == "" && declarations.complete && declarations.explicit {
			for _, parameter := range proc.Parameters {
				if strings.EqualFold(parameter.Name.Text, call.Name.Text) {
					r.gap("compile.call-lookup-unverified", call.Span, "Procedure name is shadowed in the procedure namespace")
					return
				}
			}
			for _, item := range proc.Body {
				if syntax.UnverifiedScope(item) {
					r.gap("compile.call-lookup-unverified", call.Span, "Procedure namespace includes unsupported declarations or bindings")
					return
				}
				if item.Kind == syntax.Local && strings.EqualFold(item.Name.Text, call.Name.Text) {
					r.gap("compile.call-lookup-unverified", call.Span, "Procedure name is shadowed by a local declaration")
					return
				}
			}
			candidates := declarations.procedures[strings.ToLower(call.Name.Text)]
			if len(candidates) == 1 && candidates[0].Kind == syntax.Sub && len(declarations.variables[strings.ToLower(call.Name.Text)]) == 0 {
				bindResolvedCall(r, proc, call, candidates[0])
			} else {
				r.gap("compile.call-lookup-unverified", call.Span, "No unique procedure in the enclosing module")
			}
		} else if qualified != nil {
			qualified(r, proc, call)
		} else {
			r.gap("compile.call-project-unverified", call.Span, "Qualified call requires project declarations and complete reference project names")
		}
	}
	r := Result{sourceModule: module, stringLocalSites: stringLocalDirectSites(module), moduleNames: declarations,
		qualifiedLong: bindVariable, runtimeVariantSlice: runtimeVariantSlice}
	if runtimeVariantSlice && doubleEntrySource(module) != nil {
		r.doubleEntrySnapshot = module.Source
	}
	for _, item := range module.Items {
		if retainedModuleDeclaration(item, module.Source) {
			r.unknownModuleNames = append(r.unknownModuleNames, item.Name)
		}
	}
	checkModuleVariableCollisions(&r, module)
	r.Gaps = append(r.Gaps, module.Recovery...)
	whole, _ := module.Source.Span(0, len(module.Source.Text()))
	identitySupported := syntax.IsLatinName(input.ProjectName) && syntax.IsLatinName(input.ModuleName) && len(input.ModuleName) <= 31 && !strings.EqualFold(input.ProjectName, input.ModuleName)
	if identitySupported && declarations.complete {
		// Keep the normalized procedure independent of the source and Bound
		// slices, including when an explicit body needs no closure proof.
		if proc, _ := declaredStringProcedure(module, runtimeVariantSlice); proc != nil {
			key := strings.ToLower(proc.Name.Text)
			declarations.procedures[key] = cloneLongLocalItems(declarations.procedures[key])
		}
		r.declaredString = findDeclaredStringScope(module, r.stringLocalSites, runtimeVariantSlice)
	}
	if identitySupported && input.AttributesKnownEmpty {
		for _, site := range module.MissingLetExpressions {
			r.Violations = append(r.Violations, Violation{Code: "compile.syntax.missing-let-expression", Span: site})
		}
	}
	if !identitySupported || !input.AttributesKnownEmpty {
		reason := diagnostic.Unclassified
		if identitySupported {
			// The only failed prerequisite is the caller's attribute evidence.
			reason = diagnostic.Unverified
		}
		r.gapWithReason(reason, "compile.context", whole, "Named project/standard module with known empty attributes required")
	}
	explicit := false
	codeSection := false
	sectionKnown := true
	var explicitSpan source.Span
	procedures := map[string]source.Span{}
	// Inspect the whole module before any negative label lookup. Unknown items
	// above or below a procedure can conceal conditional scope or boundaries.
	labelsKnown := input.AttributesKnownEmpty && len(module.Recovery) == 0
	for _, item := range module.Items {
		if item.Kind != syntax.Explicit && item.Kind != syntax.Sub && item.Kind != syntax.Function && item.Kind != syntax.ModuleVariable {
			labelsKnown = false
		}
	}
	for _, item := range module.Items {
		switch item.Kind {
		case syntax.Explicit:
			if codeSection || !sectionKnown {
				r.gap("compile.directive-context", item.Span, "Directive section not established")
				continue
			}
			if explicit {
				r.Violations = append(r.Violations, Violation{"compile.duplicate-explicit", item.Span, explicitSpan})
			}
			explicit = true
			explicitSpan = item.Span
		case syntax.Sub, syntax.Function:
			codeSection = true
			key := strings.ToLower(item.Name.Text)
			if prior, ok := procedures[key]; ok {
				r.Violations = append(r.Violations, Violation{"compile.duplicate-sub", item.Name.Span, prior})
			} else {
				procedures[key] = item.Name.Span
			}
			if strings.EqualFold(input.ProjectName, item.Name.Text) || strings.EqualFold(input.ModuleName, item.Name.Text) {
				r.gap("compile.identity-collision", item.Name.Span, "Additional identity checks required")
			}
			checkProcedure(&r, item, bind, bindType, runtimeVariantSlice)
			checkLabels(&r, item, labelsKnown)
			checkExits(&r, item, labelsKnown)
		case syntax.ModuleVariable:
			if codeSection || !sectionKnown {
				r.gap("compile.module-variable-unverified", item.Span, "Module declaration section is not established")
			}
		default:
			sectionKnown = false
			r.gapWithReason(diagnostic.Unsupported, "compile.unsupported", item.Span, "Unsupported module item: "+item.Grammar)
		}
	}
	declaredOnly := r.finishDeclaredStringScope(explicit)
	if !explicit && !declaredOnly {
		if sectionKnown {
			r.gapWithReason(diagnostic.Unsupported, "compile.implicit-mode", whole, "Implicit-mode semantics are outside this slice")
		} else {
			r.gap("compile.explicit-mode-unverified", whole, "Module directive section could not be established")
		}
	}
	return r
}

func checkProcedure(r *Result, proc syntax.Item, bind func(*Result, syntax.Item, syntax.Item), bindType func(*Result, syntax.Item), runtimeVariantSlice bool) {
	locals := map[string]syntax.Item{}
	ambiguous := map[string]bool{}
	// Unknown declarations can affect the entire procedure; do not assert binding
	// or absence through them. A positive duplicate pair is independent of gaps.
	scopeKnown := true
	for _, parameter := range proc.Parameters {
		if parameter.ParamArray.Text != "" {
			r.gap("compile.paramarray-parameter-unverified", parameter.Span, "ParamArray storage, element access and initialization remain pending")
		}
		if parameter.Optional.Text != "" {
			if _, ok := smallInteger(parameter.Value.Text); !ok {
				r.gap("compile.optional-default-unverified", parameter.Value.Span, "Only decimal Integer literal defaults 0..32767 are checked")
			}
		}
		if proc.Kind == syntax.Function && strings.EqualFold(parameter.Name.Text, proc.Name.Text) {
			r.Violations = append(r.Violations, Violation{"compile.parameter-function-name", parameter.Name.Span, proc.Name.Span})
		}
		key := strings.ToLower(parameter.Name.Text)
		if prior, ok := locals[key]; ok {
			r.Violations = append(r.Violations, Violation{"compile.duplicate-parameter", parameter.Name.Span, prior.Name.Span})
			ambiguous[key] = true
		} else {
			locals[key] = parameter
		}
	}
	mixedSubtotal := mixedVariantFormals(proc)
	if hasDoubleFormals(proc) && !mixedSubtotal {
		checkDoubleEntryBody(r, proc)
		return
	}
	if hasScalarVariantFormal(proc) {
		if len(proc.Parameters) != 1 && !mixedSubtotal {
			checkVariantArrayBody(r, proc)
			return
		}
		r.runtimeVariantSubtotal = runtimeVariantSlice
		if !r.runtimeVariantSubtotal || !validSubtotalBody(proc) {
			r.gapWithReason(diagnostic.Unsupported, "compile.unsupported", proc.Span, "Expected a Double subtotal over the read-only Variant array formal")
			return
		}
	}
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) {
			scopeKnown = false
		}
		if item.Kind == syntax.Local {
			for _, parameter := range proc.Parameters {
				if strings.EqualFold(parameter.Name.Text, item.Name.Text) {
					ambiguous[strings.ToLower(item.Name.Text)] = true
				}
			}
		}
	}
	var checkItems func([]syntax.Item, syntax.Kind, diagnostic.Code, []resultArithmeticBranch)
	checkItems = func(items []syntax.Item, parent syntax.Kind, bodyGap diagnostic.Code, path []resultArithmeticBranch) {
		ordinal := 0
		for index, item := range items {
			position := directStatementPosition{index, ordinal}
			if item.Kind != syntax.Local {
				ordinal++
			}
			if bodyGap != "" && !syntax.StructuredBodyStatement(item, parent) {
				r.gap(bodyGap, item.Span, "Structured body declarations, labels, jumps, nesting and unsupported statements remain unchecked")
				continue
			}
			if parent == syntax.SingleCase && !caseScalarLocal(proc, item.Name.Text) {
				r.gap("compile.case-body-unverified", item.Name.Span, "Case assignment requires a scalar destination")
				continue
			}
			if parent == syntax.SingleCase && !caseScalarRHS(proc, item) {
				r.gapWithReason(diagnostic.Unsupported, bodyGap, item.Span, "Case assignment requires scalar operands")
				continue
			}
			if mixedSubtotal && parent == syntax.Unknown && strings.EqualFold(item.Name.Text, proc.Name.Text) {
				item.Arithmetic = doubleResultRHS(proc, item)
				checkArithmeticAssignment(r, proc, item, position, path, doubleEntryOperand, false)
				continue
			}
			if r.runtimeVariantSubtotal && item.Kind == syntax.Assignment {
				// The closed subtotal profile has checked this as a Double local
				// read copied to the result, using the common Double Let path.
				item.Arithmetic = &syntax.Expression{Kind: syntax.NameExpression, Site: item.Value}
				checkArithmeticAssignment(r, proc, item, position, path, noResultRead, false)
				continue
			}
			switch item.Kind {
			case syntax.ReDim:
				checkDynamicRedim(r, proc, item)
			case syntax.ForNext:
				checkFor(r, proc, item)
				checkItems(item.Body, syntax.ForNext, "compile.for-body-unverified", arithmeticChild(path, item, false))
			case syntax.DoWhile:
				checkDoWhileCondition(r, proc, item)
				checkItems(item.Body, syntax.DoWhile, "compile.do-while-body-unverified", arithmeticChild(path, item, false))
			case syntax.DoUntil:
				checkDoUntilCondition(r, proc, item)
				checkItems(item.Body, syntax.DoUntil, "compile.do-until-body-unverified", arithmeticChild(path, item, false))
			case syntax.SingleCase:
				proof := checkSingleCase(r, proc, item)
				first := len(r.ValueAssignments)
				checkItems(item.Body, item.Kind, "compile.case-body-unverified", arithmeticChild(path, item, false))
				checkItems(item.Alternative, item.Kind, "compile.case-body-unverified", arithmeticChild(path, item, true))
				if proof == nil {
					body := caseBodySource(proc, item)
					if r.uncheckedCaseBodies == nil {
						r.uncheckedCaseBodies = make(map[source.Span]*caseEvidence)
					}
					r.uncheckedCaseBodies[item.Span] = &body
					proof = &body
				}
				proof.recordOperands(r, proc, item, r.ValueAssignments[first:])
			case syntax.BlockIf:
				checkIfCondition(r, proc, item)
				// Ordinary If never selects a branch during compilation, including
				// literal False/True and conditions whose conversion is unverified.
				checkItems(item.Body, syntax.BlockIf, "compile.if-body-unverified", arithmeticChild(path, item, false))
				checkItems(item.Alternative, syntax.BlockIf, "compile.if-body-unverified", arithmeticChild(path, item, true))
			case syntax.ArithmeticAssignment:
				if len(item.Indices) > 0 {
					checkArrayAssignment(r, proc, item)
					continue
				}
				if proc.Kind == syntax.Function && strings.EqualFold(item.Name.Text, proc.Name.Text) && strings.EqualFold(proc.Type.Text, "Boolean") {
					checkResultAssignment(r, proc, item)
				} else {
					first := len(r.ValueAssignments)
					checkArithmeticAssignment(r, proc, item, position, path, noResultRead, false)
					if resultArithmeticTarget(proc, item) && len(r.ValueAssignments) == first+1 {
						r.rememberResultArithmetic(proc, item, position, path, first)
					}
				}
			case syntax.ComparisonAssignment:
				checkComparisonAssignment(r, proc, item)
			case syntax.Label, syntax.GoTo:
				// Checked separately against the complete procedure label namespace.
			case syntax.ExitSub, syntax.ExitFunction, syntax.ExitFor, syntax.ExitDo:
				// Checked separately after the complete enclosing scope is known.
			case syntax.Local:
				if proc.Kind == syntax.Function && strings.EqualFold(item.Name.Text, proc.Name.Text) {
					// FL07 defers this declaration conflict independently of whether
					// any statement writes the implicit result. Keep both source sites
					// using existing incomplete diagnostics, not a new violation.
					r.gap("compile.function-result-unverified", item.Name.Span, "Explicit local declaration conflicts with the enclosing Function result")
					r.gap("compile.function-result-unverified", proc.Name.Span, "Implicit Function result conflicts with an explicit local declaration")
				}
				key := strings.ToLower(item.Name.Text)
				if prior, ok := locals[key]; ok {
					r.Violations = append(r.Violations, Violation{"compile.duplicate-local", item.Name.Span, prior.Name.Span})
					ambiguous[key] = true
				} else {
					locals[key] = item
				}
				if len(item.ArrayDimensions) > 0 {
					if !strings.EqualFold(item.Type.Text, "Long") || len(item.ArrayDimensions) != 1 {
						r.gapWithReason(diagnostic.Unsupported, "compile.array-shape-unverified", item.Span, "Only one-dimensional fixed Long local arrays are supported")
					} else if lower, upper, invalid := invalidArrayBounds(item); invalid {
						r.Violations = append(r.Violations, Violation{Code: "compile.array-bounds", Span: upper, Previous: lower})
					} else if _, _, ok := arrayBounds(item); !ok {
						r.gapWithReason(diagnostic.Unsupported, "compile.array-bounds-unverified", item.Span, "Array bounds must be decimal Long-coercible constants and contain at most 1000000 elements")
					}
				} else if item.DynamicArrayDeclaration && !strings.EqualFold(item.Type.Text, "String") {
					r.gapWithReason(diagnostic.Unsupported, "compile.array-shape-unverified", item.Span, "Only dynamic String local arrays are supported")
				} else if !item.DynamicArrayDeclaration && !strings.EqualFold(item.Type.Text, "Long") && basicLocalType(item.Type.Text) == "" && (!runtimeVariantSlice || !strings.EqualFold(item.Type.Text, "Variant") && !strings.EqualFold(item.Type.Text, "Double")) {
					r.gapWithReason(diagnostic.Unsupported, "compile.unsupported-type", item.Type.Span, "Only As Long, Boolean and variable-length String locals are checked")
					if bindType != nil {
						bindType(r, item)
					} else {
						r.gapWithReason(diagnostic.Unverified, "compile.type-lookup-unverified", item.Type.Span, "Type binding is unchecked; external metadata, if needed, has not been acquired")
					}
				}
			case syntax.Assignment:
				if runtimeVariantSlice && item.Expression != nil && item.Expression.Kind == syntax.SimpleValueCall && strings.EqualFold(item.Expression.Name.Text, "VarType") {
					checkValueCallAssignment(r, proc, item, bind)
					continue
				}
				if len(item.Indices) > 0 {
					checkArrayAssignment(r, proc, item)
					continue
				}
				if local, ok := locals[strings.ToLower(item.Name.Text)]; ok && (basicLocalType(local.Type.Text) != "" || runtimeVariantSlice && strings.EqualFold(local.Type.Text, "Variant")) {
					checkBasicLocalAssignment(r, proc, item, parent, position)
					continue
				}
				if proc.Kind == syntax.Function && strings.EqualFold(item.Name.Text, proc.Name.Text) {
					checkResultAssignment(r, proc, item)
					continue
				}
				local, found := locals[strings.ToLower(item.Name.Text)]
				if !found {
					local, found = r.longBinding(proc, item, item.Name.Text)
				}
				if ambiguous[strings.ToLower(item.Name.Text)] {
					r.gap("compile.ambiguous-local", item.Name.Span, "Multiple preceding local declarations; no binding emitted")
					continue
				}
				if !scopeKnown || !found {
					r.gapWithReason(diagnostic.Unverified, "compile.name-lookup-unverified", item.Name.Span, "No proven preceding local binding; lower namespace tiers remain unresolved")
					continue
				}
				if !strings.EqualFold(local.Type.Text, "Long") {
					r.gap("compile.assignment-type", item.Span, "Assignment target type has not been checked")
					continue
				}
				if local.PassingMode == syntax.ByRef {
					if _, ok := r.bodyLongBinding(proc, item, item.Name.Text); !ok {
						r.gapWithReason(diagnostic.Unsupported, "compile.byref-parameter-unverified", item.Span, "ByRef target has no unique supported required Long parameter binding")
						continue
					}
				}
				if parent == syntax.Unknown && proc.Kind == syntax.Function && strings.EqualFold(item.Value.Text, proc.Name.Text) {
					declared, unique := uniqueProcedureScalar(proc, item, item.Name.Text)
					if unique && declared.Name == local.Name && declared.Type == local.Type && declared.Span == local.Span {
						if _, ok := r.longResultCopySite(proc, item, local); ok {
							r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{
								Span: item.Span, Target: item.Name, Declaration: local.Name, TargetType: local.Type,
								Value: item.Value, SourceDeclaration: proc.Name, SourceType: "Long", longResultCopy: true,
								expression: functionResultRead(item.Value, proc.Name, proc.Type, "Long").checkedLeaf(),
							})
							continue
						}
					}
				}
				if syntax.IsPlainIdentifier(item.Value.Text) {
					source, ok := r.bodyLongBinding(proc, item, item.Value.Text)
					if !ok {
						r.gapWithReason(diagnostic.Unverified, "compile.name-lookup-unverified", item.Value.Span, "Source has no unique supported Long binding")
						continue
					}
					r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{Span: item.Span, Target: item.Name, Declaration: local.Name, TargetType: local.Type, Value: item.Value, SourceDeclaration: source.Name, SourceType: "Long"})
					continue
				}
				value, ok := smallInteger(item.Value.Text)
				if !ok {
					if parent == syntax.Unknown && checkDecimalLongLocal(r, proc, item) {
						continue
					}
					r.gapWithReason(diagnostic.Unsupported, "compile.unsupported-literal", item.Value.Span, "Literal or target is outside the checked Integer and direct-local decimal Long assignment subset")
					continue
				}
				r.Assignments = append(r.Assignments, Assignment{Span: item.Span, Target: item.Name, Declaration: local.Name, Literal: item.Value, Integer: value})
			case syntax.ValueAssignment:
				if len(item.Indices) > 0 {
					checkArrayAssignment(r, proc, item)
					continue
				}
				checkValueCallAssignment(r, proc, item, bind)
			case syntax.QualifiedCall:
				if bind == nil {
					r.gap("compile.call-project-unverified", item.Span, "Qualified call requires project declarations and complete reference project names")
				} else {
					// The project binder inspects this procedure's ordered local
					// declarations as well as the previously collected module tables.
					bind(r, proc, item)
				}
			default:
				r.gapWithReason(diagnostic.Unsupported, "compile.unsupported", item.Span, "Unsupported procedure item: "+item.Grammar)
			}
		}
	}
	checkItems(proc.Body, syntax.Unknown, "", nil)
}

func smallInteger(text string) (int16, bool) {
	if text == "" {
		return 0, false
	}
	value := uint32(0)
	for _, c := range []byte(text) {
		if c < '0' || c > '9' {
			return 0, false
		}
		value = value*10 + uint32(c-'0')
		if value > 32767 {
			return 0, false
		}
	}
	return int16(value), true
}
