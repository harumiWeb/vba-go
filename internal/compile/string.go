package compile

import (
	"strings"
	"unicode/utf16"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func decodeStringLiteral(text string) ([]uint16, bool) {
	if len(text) < 2 || text[0] != '"' || text[len(text)-1] != '"' {
		return nil, false
	}
	body := text[1 : len(text)-1]
	var decoded strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '"' {
			decoded.WriteByte(body[i])
			continue
		}
		if i+1 >= len(body) || body[i+1] != '"' {
			return nil, false
		}
		decoded.WriteByte('"')
		i++
	}
	return utf16.Encode([]rune(decoded.String())), true
}

func isStringIntrinsic(name string) bool {
	_, ok := intrinsic.Lookup(name)
	return ok
}

func lookupDeclaredStringIntrinsic(name string, runtime bool) (intrinsic.Definition, bool) {
	definition, ok := intrinsic.Lookup(name)
	if !ok && runtime {
		return intrinsic.LookupDeclaredStringRuntime(name)
	}
	return definition, ok
}

func isASCIICaseIntrinsic(id intrinsic.ID) bool {
	return id == intrinsic.UCaseString || id == intrinsic.LCaseString
}

func isStringTrimIntrinsic(id intrinsic.ID) bool {
	return id == intrinsic.TrimString || id == intrinsic.RTrimString || id == intrinsic.LTrimString
}

func bodyStringBinding(proc, use syntax.Item, name string) (syntax.Item, bool) {
	if !syntax.IsLatinName(name) || proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, name) {
		return syntax.Item{}, false
	}
	var candidate syntax.Item
	count := 0
	isParameter := false
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			candidate = parameter
			count++
			isParameter = true
		}
	}
	start, _ := use.Span.Bounds()
	for _, declaration := range proc.Body {
		if syntax.UnverifiedScope(declaration) {
			return syntax.Item{}, false
		}
		localStart, _ := declaration.Span.Bounds()
		if declaration.Kind == syntax.Local && !declaration.DynamicArrayDeclaration && strings.EqualFold(declaration.Name.Text, name) {
			if localStart < start || count != 0 {
				candidate = declaration
				count++
			}
		}
	}
	if count != 0 {
		if count != 1 || basicLocalType(candidate.Type.Text) != "String" {
			return syntax.Item{}, false
		}
		if isParameter && (candidate.PassingMode != syntax.ByVal || candidate.Optional.Text != "" || candidate.ParamArray.Text != "" || candidate.ArrayBounds.Text != "") {
			return syntax.Item{}, false
		}
		localStart, _ := candidate.Span.Bounds()
		return candidate, candidate.Kind != syntax.Local || localStart < start
	}
	return syntax.Item{}, false
}

func expressionForStringCallArgument(argument syntax.Argument) *syntax.Expression {
	if argument.Expression != nil {
		return argument.Expression
	}
	if argument.Group != nil {
		return argument.Group
	}
	kind := syntax.NameExpression
	if _, ok := smallInteger(argument.Value.Text); ok {
		kind = syntax.NumberExpression
	} else if _, ok := decodeStringLiteral(argument.Value.Text); ok {
		kind = syntax.StringExpression
	}
	return &syntax.Expression{Kind: kind, Site: argument.Value}
}

func checkStringIntrinsic(r *Result, proc, item syntax.Item, expr *syntax.Expression, checked *checkedExpression) *checkedExpression {
	call := expr.Call
	if call == nil || call.Kind != syntax.SimpleValueCall || !call.ArgumentsKnown || stringIntrinsicShadowed(r, proc, call.Name.Text) {
		r.gapWithReason(diagnostic.Unverified, "compile.intrinsic-lookup-unverified", expr.Site.Span, "String intrinsic has no unique supported binding in the checked module")
		return nil
	}
	definition, ok := lookupDeclaredStringIntrinsic(call.Name.Text, r.declaredString != nil && r.declaredString.runtime)
	if !ok {
		return nil
	}
	if isASCIICaseIntrinsic(definition.ID) {
		if !r.noteDeclaredStringExpression(proc, call.Span) || r.declaredString.shadows(definition.Name) {
			r.gapWithReason(diagnostic.Unverified, "compile.intrinsic-lookup-unverified", call.Span, definition.Name+" requires a closed declared String function and an unshadowed intrinsic")
			return nil
		}
	}
	if definition.ID == intrinsic.MidString && len(call.Arguments) == 2 {
		// Keep the existing three-argument ID and resolve the omitted-Length
		// overload to its appended private ID.
		definition, _ = intrinsic.ByID(intrinsic.MidStringToEnd)
	}
	if definition.ID == intrinsic.LBound || definition.ID == intrinsic.UBound {
		if len(call.Arguments) < int(definition.MinimumArity) || len(call.Arguments) > int(definition.Arity) || call.Arguments[0].Label.Text != "" || len(call.Arguments) == 2 && call.Arguments[1].Label.Text != "" {
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-arguments-unverified", call.Span, "LBound/UBound support one array name and an optional literal dimension 1")
			return nil
		}
		if len(call.Arguments) == 2 {
			dimension := expressionForStringCallArgument(call.Arguments[1])
			if dimension.Kind != syntax.NumberExpression || dimension.Site.Text != "1" || !intrinsic.Accepts(definition, 1, "Integer") {
				r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-dimension-unverified", call.Arguments[1].Value.Span, "Only explicit decimal dimension 1 is supported")
				return nil
			}
		}
		argument := expressionForStringCallArgument(call.Arguments[0])
		if argument.Kind != syntax.NameExpression || !intrinsic.Accepts(definition, 0, string(intrinsic.ArrayReferenceType)) || stringIntrinsicShadowed(r, proc, call.Name.Text) {
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-array-argument-unverified", argument.Site.Span, "LBound/UBound require a uniquely bound local dynamic String array")
			return nil
		}
		if r.runtimeVariantSubtotal && strings.EqualFold(argument.Site.Text, proc.Parameters[0].Name.Text) {
			checked.typ, checked.intrinsic = string(definition.Result), definition.ID
			checked.arrayBound = &checkedArrayBound{declaration: proc.Parameters[0].Name, upper: definition.ID == intrinsic.UBound, variant: true}
			return checked
		}
		local, found := precedingArrayLocal(proc, item, argument.Site.Text)
		arrayLocal, variantArray := precedingVariantSplitArray(proc, item, argument.Site.Text)
		if variantArray {
			local, found = arrayLocal, true
		}
		if !found || (!local.DynamicArrayDeclaration || !strings.EqualFold(local.Type.Text, "String")) && !variantArray {
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-array-argument-unverified", argument.Site.Span, "LBound/UBound require a preceding local dynamic String array or Variant-held Split array")
			return nil
		}
		checked.typ = string(definition.Result)
		checked.intrinsic = definition.ID
		checked.arrayBound = &checkedArrayBound{declaration: local.Name, upper: definition.ID == intrinsic.UBound, variant: variantArray}
		return checked
	}
	if definition.ID == intrinsic.Split {
		if !r.runtimeVariantSlice || len(call.Arguments) < int(definition.MinimumArity) || len(call.Arguments) > int(definition.Arity) || call.Arguments[0].Label.Text != "" || len(call.Arguments) == 2 && call.Arguments[1].Label.Text != "" {
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-arguments-unverified", call.Span, "Split supports one or two positional String arguments in the runtime Variant slice")
			return nil
		}
		args := make([]*checkedExpression, len(call.Arguments), int(definition.Arity))
		for i, actual := range call.Arguments {
			args[i] = checkArithmetic(r, proc, item, expressionForStringCallArgument(actual))
			if args[i] == nil || args[i].typ != "String" {
				r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-argument-type", actual.Value.Span, "Split arguments must be statically checked String values")
				return nil
			}
		}
		if len(args) == 1 {
			// Microsoft VBA Split defaults an omitted delimiter to one U+0020 space.
			defaultDelimiter := syntax.Expression{
				Kind: syntax.StringExpression,
				Site: syntax.Atom{Text: `" "`, Span: call.Span},
			}
			args = append(args, checkArithmetic(r, proc, item, &defaultDelimiter))
		}
		checked.intrinsic, checked.arguments, checked.typ = definition.ID, args, "Array(String)"
		return checked
	}
	if definition.ID == intrinsic.CVar {
		if !r.runtimeVariantSlice {
			bindSimpleValueCall(r, r.moduleNames, proc, *call)
			return nil
		}
		for _, argument := range call.Arguments {
			if argument.Label.Text != "" {
				r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-named-arguments-unverified", argument.Label.Span, "Named arguments are outside the limited CVar(String) execution slice")
				return nil
			}
		}
		if len(call.Arguments) != int(definition.Arity) {
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-arguments-unverified", call.Span, "CVar supports exactly one positional String argument")
			return nil
		}
		argument := expressionForStringCallArgument(call.Arguments[0])
		value := checkArithmetic(r, proc, item, argument)
		if value == nil {
			return nil
		}
		if !intrinsic.Accepts(definition, 0, value.typ) {
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-argument-type", argument.Site.Span, "CVar is limited to a statically checked String argument")
			return nil
		}
		checked.intrinsic = definition.ID
		checked.arguments = []*checkedExpression{value}
		checked.typ = string(definition.Result)
		return checked
	}
	if definition.RuntimeOnly {
		if !r.runtimeVariantSlice {
			bindSimpleValueCall(r, r.moduleNames, proc, *call)
			return nil
		}
		if definition.ID == intrinsic.IsNumeric {
			for _, argument := range call.Arguments {
				if argument.Label.Text != "" {
					r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-named-arguments-unverified", argument.Label.Span, "Named arguments are outside the limited IsNumeric execution slice")
					return nil
				}
			}
		}
		if definition.ID == intrinsic.CDbl {
			for _, argument := range call.Arguments {
				if argument.Label.Text != "" {
					r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-named-arguments-unverified", argument.Label.Span, "Named arguments are outside the limited CDbl execution slice")
					return nil
				}
			}
		}
		if len(call.Arguments) != int(definition.Arity) {
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-arguments-unverified", call.Span, "Runtime Variant intrinsics are limited to one local Variant variable")
			return nil
		}
		argument := expressionForStringCallArgument(call.Arguments[0])
		if argument.Kind == syntax.FunctionCallExpression {
			value := checkArithmetic(r, proc, item, argument)
			if value == nil {
				return nil
			}
			checked.intrinsic = definition.ID
			checked.arguments = []*checkedExpression{value}
			checked.typ = string(definition.Result)
			return checked
		}
		if argument.Kind != syntax.NameExpression {
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-argument-type", argument.Site.Span, definition.Name+" is limited to a local Variant variable")
			return nil
		}
		local, ok := precedingLocal(proc, item, argument.Site.Text)
		if !ok {
			r.gapWithReason(diagnostic.Unverified, "compile.name-lookup-unverified", argument.Site.Span, definition.Name+" argument has no unique preceding local Variant binding")
			return nil
		}
		declaredType, accepted := intrinsic.DeclaredType(definition, 0, local.Type.Text)
		if !accepted {
			r.gapWithReason(diagnostic.Unverified, "compile.name-lookup-unverified", argument.Site.Span, definition.Name+" argument has no unique preceding local Variant binding")
			return nil
		}
		checked.intrinsic = definition.ID
		checked.arguments = []*checkedExpression{{kind: syntax.NameExpression, site: argument.Site, declaration: local.Name, typ: string(declaredType)}}
		checked.typ = string(definition.Result)
		return checked
	}
	if len(call.Arguments) != int(definition.Arity) {
		reason := "Only Len(String) and Mid$(String, Long[, Long]) calls with exact argument counts are implemented"
		if definition.ID == intrinsic.LeftString || definition.ID == intrinsic.RightString {
			reason = "Left$/Right$ calls require exactly two positional String and Integer/Long arguments"
		} else if isStringTrimIntrinsic(definition.ID) || isASCIICaseIntrinsic(definition.ID) {
			reason = definition.Name + " calls require exactly one positional String argument"
		}
		r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-arguments-unverified", call.Span, reason)
		return nil
	}
	if definition.ID == intrinsic.LeftString || definition.ID == intrinsic.RightString || isStringTrimIntrinsic(definition.ID) || isASCIICaseIntrinsic(definition.ID) {
		for _, argument := range call.Arguments {
			if argument.Omitted.Span.HasLocation() && isASCIICaseIntrinsic(definition.ID) {
				r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-arguments-unverified", argument.Omitted.Span, definition.Name+" requires one positional String argument")
				return nil
			}
			if argument.Label.Text != "" {
				reason := "Named arguments are outside the checked Left$/Right$ execution slice"
				if isStringTrimIntrinsic(definition.ID) || isASCIICaseIntrinsic(definition.ID) {
					reason = "Named arguments are outside the checked " + definition.Name + " execution slice"
				}
				r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-named-arguments-unverified", argument.Label.Span, reason)
				return nil
			}
		}
	}
	arguments := make([]*checkedExpression, len(call.Arguments))
	for i, argument := range call.Arguments {
		argExpr := expressionForStringCallArgument(argument)
		if definition.ID == intrinsic.TrimString && groupedStringLiteral(argExpr) &&
			!r.noteDeclaredStringExpression(proc, argExpr.Site.Span) {
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-argument-type", argExpr.Site.Span, "A grouped String literal requires a closed declared String function")
			return nil
		}
		value := checkArithmetic(r, proc, item, argExpr)
		if value == nil {
			return nil
		}
		if !intrinsic.Accepts(definition, i, value.typ) {
			reason := "Len/Mid$ argument type is outside the supported String and Integer/Long subset"
			if definition.ID == intrinsic.LeftString || definition.ID == intrinsic.RightString {
				reason = "Left$/Right$ argument type is outside the supported String and Integer/Long subset"
			} else if isStringTrimIntrinsic(definition.ID) || isASCIICaseIntrinsic(definition.ID) {
				reason = definition.Name + " argument type is outside the supported String subset"
			}
			r.gapWithReason(diagnostic.Unsupported, "compile.intrinsic-argument-type", argExpr.Site.Span, reason)
			return nil
		}
		arguments[i] = value
	}
	checked.intrinsic = definition.ID
	checked.arguments = arguments
	checked.typ = string(definition.Result)
	return checked
}

func precedingVariantLocal(proc, use syntax.Item, name string) (syntax.Item, bool) {
	local, ok := precedingLocal(proc, use, name)
	return local, ok && strings.EqualFold(local.Type.Text, "Variant")
}

func precedingLocal(proc, use syntax.Item, name string) (syntax.Item, bool) {
	if proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, name) {
		return syntax.Item{}, false
	}
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			return syntax.Item{}, false
		}
	}
	var local syntax.Item
	count := 0
	start, _ := use.Span.Bounds()
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) {
			return syntax.Item{}, false
		}
		if item.Kind == syntax.Local && strings.EqualFold(item.Name.Text, name) {
			local = item
			count++
		}
	}
	localStart, _ := local.Span.Bounds()
	return local, count == 1 && localStart < start
}

func stringIntrinsicShadowed(r *Result, proc syntax.Item, name string) bool {
	key := strings.ToLower(name)
	if len(r.moduleNames.procedures[key]) != 0 || len(r.moduleNames.variables[key]) != 0 {
		return true
	}
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			return true
		}
	}
	for _, declaration := range proc.Body {
		if declaration.Kind == syntax.Local && strings.EqualFold(declaration.Name.Text, name) {
			return true
		}
	}
	return false
}
