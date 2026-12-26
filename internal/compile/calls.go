package compile

import (
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Declaration completeness is separate from body check coverage: an unsupported
// statement cannot introduce a module member, but an unknown module item can.
type moduleDeclarations struct {
	complete          bool
	explicit          bool
	procedures        map[string][]syntax.Item
	variables         map[string][]syntax.Item
	literalCandidates []syntax.NamedStringCandidate
	stringTokens      []syntax.Atom
}

func collectDeclarations(input projectModule, module syntax.Module) moduleDeclarations {
	d := moduleDeclarations{complete: input.attributesKnownEmpty && len(module.Recovery) == 0, procedures: map[string][]syntax.Item{}, variables: map[string][]syntax.Item{}}
	d.literalCandidates = slices.Clone(module.NamedStringCandidates)
	d.stringTokens = slices.Clone(module.StringDateTokens)
	codeSection := false
	for _, item := range module.Items {
		switch item.Kind {
		case syntax.Explicit:
			if codeSection {
				d.complete = false
			}
			d.explicit = true
		case syntax.Sub, syntax.Function:
			codeSection = true
			key := strings.ToLower(item.Name.Text)
			d.procedures[key] = append(d.procedures[key], item)
		case syntax.ModuleVariable:
			if codeSection {
				d.complete = false
			}
			key := strings.ToLower(item.Name.Text)
			d.variables[key] = append(d.variables[key], item)
		default:
			d.complete = false
		}
	}
	return d
}

// resolveQualifiedModule shares default-context receiver proof for calls and variables.
func resolveQualifiedModule(p *Project, declarations []moduleDeclarations, caller int, proc, use syntax.Item, qualifier syntax.Atom) (int, string) {
	enclosing := declarations[caller]
	if !enclosing.complete || !enclosing.explicit {
		return -1, "Enclosing module declarations, attributes or explicit mode are unverified"
	}
	// Default binding context, MS-VBAL 5.6.10: a known prefix spelling is
	// insufficient. Earlier local names and module members take precedence.
	start, _ := use.Span.Bounds()
	if proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, qualifier.Text) {
		return -1, "Qualifier selects the enclosing function result variable"
	}
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, qualifier.Text) {
			return -1, "Qualifier selects a parameter in the procedure namespace"
		}
	}
	for _, local := range proc.Body {
		if syntax.UnverifiedScope(local) {
			return -1, "Procedure namespace may contain unsupported declarations or implicit bindings"
		}
		localStart, _ := local.Span.Bounds()
		if local.Kind == syntax.Local && localStart < start && strings.EqualFold(local.Name.Text, qualifier.Text) {
			return -1, "Qualifier selects the procedure namespace; receiver semantics are outside this slice"
		}
	}
	if len(enclosing.procedures[strings.ToLower(qualifier.Text)]) != 0 || len(enclosing.variables[strings.ToLower(qualifier.Text)]) != 0 {
		return -1, "Qualifier selects the enclosing module namespace; receiver semantics are outside this slice"
	}
	// The selected project tier includes referenced PROJECT names, not just
	// current modules. Unknown names cannot be treated as an empty reference set.
	if !p.referenceNamesKnown || !syntax.IsPlainIdentifier(p.name) || strings.EqualFold(p.name, qualifier.Text) {
		return -1, "Project namespace names are incomplete or the qualifier is not a unique module"
	}
	seen := map[string]bool{}
	for _, name := range p.referenceNames {
		key := strings.ToLower(name)
		if !syntax.IsPlainIdentifier(name) || seen[key] || strings.EqualFold(name, qualifier.Text) || strings.EqualFold(name, p.name) {
			return -1, "Reference project names are unsupported, repeated or collide in the project tier"
		}
		seen[key] = true
	}
	target := -1
	moduleNames := map[string]bool{}
	for i, m := range p.modules {
		if !syntax.IsLatinName(m.name) || len(m.name) > 31 {
			return -1, "A module name cannot be compared in the supported Latin subset"
		}
		key := strings.ToLower(m.name)
		if moduleNames[key] || seen[key] || strings.EqualFold(m.name, p.name) {
			return -1, "Project module identities are repeated or collide with project names"
		}
		moduleNames[key] = true
		if strings.EqualFold(m.name, qualifier.Text) {
			target = i
		}
	}
	if target < 0 || !declarations[target].complete {
		return -1, "Target module is unknown or its declaration set/attributes are incomplete"
	}
	return target, ""
}

func bindQualifiedCall(r *Result, p *Project, declarations []moduleDeclarations, caller int, proc, call syntax.Item) {
	pending := func(reason string) { r.gap("compile.call-lookup-unverified", call.Span, reason) }
	target, reason := resolveQualifiedModule(p, declarations, caller, proc, call, call.Qualifier)
	if target < 0 {
		pending(reason)
		return
	}
	candidates := declarations[target].procedures[strings.ToLower(call.Name.Text)]
	if len(candidates) != 1 || len(declarations[target].variables[strings.ToLower(call.Name.Text)]) != 0 {
		pending("No unique supported procedure declaration; absence or ambiguity is not promoted to invalidity")
		return
	}
	declaration := candidates[0]
	if declaration.Private && target != caller {
		pending("Private procedure is not accessible from this module; broader call validation remains pending")
		return
	}
	bindResolvedCall(r, proc, call, declaration)
}

func bindResolvedCall(r *Result, proc, call, declaration syntax.Item) {
	bindResolvedCallInContext(r, proc, call, declaration, false)
}

const entryOnlyCallCode diagnostic.Code = "compile.entry-only-function-call"

// Keep self-call lookup and resolved call policy in sync. Only the new
// parameter-origin Case route restricts an otherwise callable String entry.
func entryOnlyFunction(declaration syntax.Item) bool {
	return declaration.Kind == syntax.Function && !declaration.Private &&
		(len(declaration.Parameters) == 3 || usesParameterSelector(declaration))
}

// Share argument/index classification after the resolver has selected a target.
// No namespace fallback or source interpretation takes place here.
func bindResolvedCallInContext(r *Result, proc, call, declaration syntax.Item, allowPrivateBooleanCall bool) {
	r.Calls = append(r.Calls, Call{Span: call.Span, Qualifier: call.Qualifier, Member: call.Name, Declaration: declaration.Name, ProcedureKind: declaration.Kind, ReturnType: declaration.Type, parameters: declaration.Parameters})
	if entryOnlyFunction(declaration) {
		// Preserve the resolved declaration without claiming an argument
		// mapping or deriving violations from an unsupported invocation.
		message := "three-argument Function calls require a Private Long Function"
		if len(declaration.Parameters) == 1 {
			message = selectorCallMessage
		}
		r.gapWithReason(diagnostic.Unsupported, entryOnlyCallCode, call.Span, message)
		return
	}
	if call.Kind == syntax.SimpleValueCall && call.Qualifier == (syntax.Atom{}) && !declaration.Private && stringLongFunctionSignature(declaration) {
		r.gapWithReason(diagnostic.Unsupported, entryOnlyCallCode, call.Span, "Public String/Long Functions are entry-only")
		return
	}
	if call.Kind == syntax.QualifiedValueCall && declaration.Kind == syntax.Function && declaration.Name.Span == proc.Name.Span {
		r.gap("compile.function-self-reference-unverified", call.Span, "Enclosing function expression is not assumed to invoke recursively")
		return
	}
	// MS-VBAL 5.6.13: a nonempty index on a parameterless Function applies to
	// its result, rather than supplying procedure arguments. A scalar Long has
	// no index/default member. Do not misclassify this as an invocation arity.
	if (call.Kind == syntax.QualifiedValueCall || call.Kind == syntax.SimpleValueCall) && declaration.Kind == syntax.Function && len(declaration.Parameters) == 0 && call.ArgumentsKnown && len(call.Arguments) > 0 {
		for _, actual := range call.Arguments {
			if actual.Omitted.Span.HasLocation() {
				r.gap("compile.call-arguments-unverified", call.Span, "Empty positional slots on a parameterless Function result remain pending")
				return
			}
		}
		r.Violations = append(r.Violations, Violation{"compile.function-result-index", call.Span, declaration.Name.Span})
		return
	}
	// Argument checks may bind nested calls, appending to r.Calls and growing
	// its backing array. Keep the outer record by value and write it back by
	// index after the nested checks so evidence is not stored through a stale
	// pointer into the prior backing array.
	callIndex := len(r.Calls) - 1
	bound := r.Calls[callIndex]
	checkCallArguments(r, proc, call, declaration, &bound, allowPrivateBooleanCall)
	if bound.argumentsAssociated && hasByRefArrayIndexCall(proc, call, bound) {
		// A nested call can establish the array index's Long value, but the
		// runtime does not yet preserve an indexed ByRef location across that
		// evaluation. Keep the call explicitly incomplete.
		bound.byrefStaticComplete = false
		bound.byrefLocals = nil
		r.gapWithReason(diagnostic.Unsupported, "compile.call-arguments-unverified", call.Span, "Function-call array indices for ByRef actuals remain unsupported")
	}
	r.Calls[callIndex] = bound
}

func hasByRefArrayIndexCall(proc, call syntax.Item, bound Call) bool {
	if call.Kind != syntax.QualifiedCall || bound.ProcedureKind != syntax.Sub {
		return false
	}
	for _, association := range bound.associations {
		actual := association.actual
		if actual.Group != nil || actual.Expression == nil || actual.Expression.Call == nil {
			continue
		}
		if association.parameter.PassingMode != syntax.ByRef || actual.Expression.Kind != syntax.FunctionCallExpression {
			continue
		}
		if _, ok := precedingArrayLocal(proc, call, actual.Expression.Call.Name.Text); !ok {
			continue
		}
		for _, index := range actual.Expression.ArrayIndices {
			if expressionContainsCall(index) {
				return true
			}
		}
	}
	return false
}

func expressionContainsCall(expression *syntax.Expression) bool {
	if expression == nil {
		return false
	}
	if expression.Kind == syntax.FunctionCallExpression {
		return true
	}
	return expressionContainsCall(expression.Left) || expressionContainsCall(expression.Right)
}
