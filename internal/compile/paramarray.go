package compile

import "github.com/harumiWeb/vba-go/internal/syntax"

// The normal finite-signature path stays independent. This handles only the
// normalized explicit trailing ParamArray and ordinary positional actuals.
func checkParamArrayArguments(r *Result, proc, call, declaration syntax.Item, bound *Call) {
	pending := func(reason string) { r.gap("compile.call-arguments-unverified", call.Span, reason) }
	for _, actual := range call.Arguments {
		if actual.Label.Text != "" || actual.Omitted.Span.HasLocation() {
			pending("Named or explicitly omitted ParamArray arguments remain pending")
			return
		}
	}
	fixed := len(declaration.Parameters) - 1
	if len(call.Arguments) < fixed {
		r.Violations = append(r.Violations, Violation{"compile.argument-count", call.Span, declaration.Name.Span})
		return
	}
	parameter := declaration.Parameters[fixed]
	for i, actual := range call.Arguments {
		formal := parameter
		if i < fixed {
			formal = declaration.Parameters[i]
		}
		bound.associations = append(bound.associations, argumentAssociation{actual, formal})
	}
	bound.argumentsAssociated = true
	facts := &paramArrayArguments{parameter: parameter}
	for i, association := range bound.associations {
		actual := association.actual.Value
		argument := Argument{Expression: actual, Parameter: association.parameter.Name}
		if _, ok := smallInteger(actual.Text); ok {
			argument.SourceType = "Integer"
		} else {
			local, ok := r.longBinding(proc, call, actual.Text)
			if !ok {
				pending("ParamArray actual has no supported Integer/Long type evidence")
				return
			}
			argument.SourceType, argument.Declaration = "Long", local.Name
		}
		if i < fixed {
			facts.fixed = append(facts.fixed, argument)
		} else {
			facts.elements = append(facts.elements, argument)
		}
	}
	bound.paramArray = facts
	pending("ParamArray positional association and source types are known; Variant element binding, boxing and array initialization remain pending")
}
