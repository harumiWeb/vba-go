package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func bindSimpleValueCall(r *Result, declarations moduleDeclarations, proc, call syntax.Item) {
	bindSimpleValueCallInContext(r, declarations, proc, call, false)
}

// bindSimpleValueCallInContext stops at the enclosing module tier. A CST call shape is
// also compatible with array/default-member indexing; it is not a classification.
func bindSimpleValueCallInContext(r *Result, declarations moduleDeclarations, proc, call syntax.Item, allowPrivateBooleanCall bool) {
	pending := func(reason string) { r.gap("compile.call-lookup-unverified", call.Span, reason) }
	if !declarations.complete || !declarations.explicit {
		pending("Enclosing module declarations, attributes or explicit mode are unverified")
		return
	}
	// Entry-only self references stay unsupported at the original call site
	// even when their actuals cannot be mapped. Keep all lookup gates below.
	if proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, call.Name.Text) && (!call.ArgumentsKnown || len(call.Arguments) == 0) && !entryOnlyFunction(proc) {
		pending("Parameterless self-name syntax may refer to the implicit Function result or its index")
		return
	}
	switch procedureNameBlocker(proc, call.Name.Text) {
	case procedureNameParameter:
		pending("Simple name selects a parameter; variable index semantics remain pending")
		return
	case procedureNameUnknownScope:
		pending("Procedure namespace may contain unsupported declarations or bindings")
		return
	case procedureNameLocal:
		pending("Same-name local declaration prevents a checked Function classification")
		return
	}
	candidates := declarations.procedures[strings.ToLower(call.Name.Text)]
	if len(candidates) != 1 || candidates[0].Kind != syntax.Function || len(declarations.variables[strings.ToLower(call.Name.Text)]) != 0 {
		pending("No unique supported Function in the enclosing module; lower tiers remain unresolved")
		return
	}
	declaration := candidates[0]
	byrefExpression := false
	for _, parameter := range declaration.Parameters {
		if parameter.PassingMode == syntax.ByRef {
			for _, actual := range call.Arguments {
				if actual.Expression != nil && actual.Group == nil {
					byrefExpression = true
					break
				}
			}
		}
	}
	if byrefExpression {
		call.ArgumentsKnown = false
	}
	if proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, call.Name.Text) && (!call.ArgumentsKnown || len(call.Arguments) != len(declaration.Parameters)) && !entryOnlyFunction(declaration) &&
		!shortPrivateThreeLongNamedCall(proc, call, declaration) {
		pending("Self-name invocation does not have a fully mapped declared argument list")
		return
	}
	// MS-VBAL 5.6.10 explicitly discards this match and searches lower tiers.
	if strings.EqualFold(call.Name.Text, "Left") && len(declaration.Parameters) == 0 && (!call.ArgumentsKnown || len(call.Arguments) == 2) {
		pending("Parameterless scalar Left may require lower binding tiers; two-argument exception is not excluded")
		return
	}
	bindResolvedCallInContext(r, proc, call, declaration, allowPrivateBooleanCall)
}

type procedureNameBlock uint8

const (
	procedureNameClear procedureNameBlock = iota
	procedureNameParameter
	procedureNameUnknownScope
	procedureNameLocal
)

// Check parameters first, then return the first blocker in body order.
// A same-name local can block classification even after the call site.
func procedureNameBlocker(proc syntax.Item, name string) procedureNameBlock {
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			return procedureNameParameter
		}
	}
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) {
			return procedureNameUnknownScope
		}
		if item.Kind == syntax.Local && strings.EqualFold(item.Name.Text, name) {
			return procedureNameLocal
		}
	}
	return procedureNameClear
}

// Let the existing named-call subset report missing required parameters
// through the common argument association check.
func shortPrivateThreeLongNamedCall(proc, call, declaration syntax.Item) bool {
	if !call.ArgumentsKnown || len(call.Arguments) >= len(declaration.Parameters) || !privateThreeLongFunctionSignature(declaration) {
		return false
	}
	for _, actual := range call.Arguments {
		if actual.Label.Text != "" {
			return privateThreeLongNamedActuals(proc, call) != nil
		}
	}
	return false
}
