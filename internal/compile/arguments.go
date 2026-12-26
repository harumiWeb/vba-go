package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func checkCallArguments(r *Result, proc, call, declaration syntax.Item, bound *Call, allowPrivateBooleanCall bool) {
	pending := func(reason string) { r.gap("compile.call-arguments-unverified", call.Span, reason) }
	privateThreeLongFunction := privateThreeLongFunctionSignature(declaration)
	stringParameter := false
	for _, parameter := range declaration.Parameters {
		if strings.EqualFold(parameter.Type.Text, "String") {
			stringParameter = true
		}
	}
	mixed := privateStringLongFunctionSignature(declaration)
	if stringParameter && !mixed {
		if declaration.Kind != syntax.Function || call.Qualifier.Text != "" || len(declaration.Parameters) != 1 {
			pending("String calls require one supported parameter or a Private ByVal String and Long Function")
			return
		}
		parameter := declaration.Parameters[0]
		if parameter.PassingMode != syntax.ByVal || parameter.Optional.Text != "" || parameter.ParamArray.Text != "" || parameter.ArrayBounds.Text != "" {
			pending("Only one required scalar ByVal String parameter is checked")
			return
		}
		// Check the result context before associating arguments. Outside a
		// Boolean context this signature cannot establish an argument violation.
		booleanValueCall := allowPrivateBooleanCall && call.Kind == syntax.SimpleValueCall && privateBooleanFunctionSignature(declaration)
		if !strings.EqualFold(declaration.Type.Text, "Long") && !booleanValueCall && !privateStringFunctionSignature(declaration) {
			pending("A called String-parameter Function requires Long, Private String, or a checked Private Boolean value call")
			return
		}
	}
	// Duplicated formal names cannot establish an unambiguous signature.
	seen := map[string]bool{}
	for _, parameter := range declaration.Parameters {
		if parameter.Optional.Text != "" {
			if _, ok := smallInteger(parameter.Value.Text); !ok {
				pending("Optional default type and conversion are outside this slice")
				return
			}
		}
		if declaration.Kind == syntax.Function && strings.EqualFold(parameter.Name.Text, declaration.Name.Text) {
			pending("Parameter name collides with the function name")
			return
		}
		key := strings.ToLower(parameter.Name.Text)
		if seen[key] {
			pending("Parameter names are not distinct")
			return
		}
		seen[key] = true
	}
	var literalNamed *mixedOrigin
	if mixed {
		view, candidate := mixedLiteralCall(r.moduleNames, call)
		// Keep ordinary two-positional successes on their existing path.
		if candidate.Count != 0 || hasMixedLabel(view) && mixedLiteralFamily(r.moduleNames, view) ||
			len(view.Arguments) != 2 && mixedLiteralFamily(r.moduleNames, view) {
			literalNamed = mixedNamedSource(r.moduleNames, proc, call)
			if literalNamed != nil {
				call = view
			}
		}
	}
	if !call.ArgumentsKnown {
		pending("Argument shape, labels or expressions are outside this slice")
		return
	}
	var mixedActuals *[2]Argument
	var mixedNamed *mixedOrigin
	if literalNamed != nil {
		mixedNamed = literalNamed
	} else if mixed && hasMixedLabel(call) {
		mixedNamed = mixedNamedSource(r.moduleNames, proc, call)
		if mixedNamed == nil {
			pending("Named String/Long arguments require a direct assignment and unique scalar procedure names")
			return
		}
	} else if mixed {
		mixedActuals = stringLongActuals(proc, call)
		if mixedActuals == nil {
			pending("Private String/Long calls require unqualified positional scalar names or matching literals")
			return
		}
	}
	var namedThreeLongActuals []Argument
	if privateThreeLongFunction {
		for _, actual := range call.Arguments {
			if actual.Label.Text != "" {
				namedThreeLongActuals = privateThreeLongNamedActuals(proc, call)
				if namedThreeLongActuals == nil {
					pending("Named arguments for a Private three-Long Function require a simple call and unique scalar procedure Long names")
					return
				}
				break
			}
		}
	}
	grouped := false
	for _, actual := range call.Arguments {
		grouped = grouped || actual.Group != nil
	}
	// The new finite shape requires a complete mapping before its type facts
	// can be checked. Preserve the old pending outcome for ambiguous or invalid
	// grouped mappings; ordinary arguments retain their existing diagnostics.
	incompatible := func(code diagnostic.Code, span, previous source.Span) {
		if grouped {
			pending("Grouped arguments require a complete supported parameter association")
		} else {
			r.Violations = append(r.Violations, Violation{code, span, previous})
		}
	}
	if n := len(declaration.Parameters); n > 0 && declaration.Parameters[n-1].ParamArray.Text != "" {
		for _, actual := range call.Arguments {
			if actual.Group != nil {
				pending("Grouped ParamArray arguments remain outside this slice")
				return
			}
		}
		checkParamArrayArguments(r, proc, call, declaration, bound)
		return
	}
	// An empty slot is meaningful only within a known supported signature.
	// Extra comma positions remain pending, rather than proving an arity error
	// from the grammar's deliberately permissive omitted-argument production.
	empty, positions := false, 0
	for _, actual := range call.Arguments {
		empty = empty || actual.Omitted.Span.HasLocation()
		if actual.Label.Text == "" {
			positions++
		}
	}
	if empty && positions > len(declaration.Parameters) {
		pending("Extra empty positional slots are outside this slice")
		return
	}
	// Associate without reordering expressions. Named arguments form a suffix;
	// each required formal must be mapped exactly once; Optional may remain
	// unmapped (MS-VBAL 5.3.1.11). Explicit empty slots still consume a position.
	parameters := make([]int, len(call.Arguments))
	mapped := make([]syntax.Atom, len(declaration.Parameters))
	omitted := make([]syntax.Atom, len(declaration.Parameters))
	namedSeen := false
	positional := 0
	for i, actual := range call.Arguments {
		parameter := -1
		if actual.Label.Text != "" {
			namedSeen = true
			for j, formal := range declaration.Parameters {
				if strings.EqualFold(actual.Label.Text, formal.Name.Text) {
					parameter = j
					break
				}
			}
			if parameter < 0 {
				incompatible("compile.argument-name", actual.Label.Span, declaration.Name.Span)
				return
			}
		} else {
			if namedSeen {
				site := actual.Value
				if actual.Omitted.Span.HasLocation() {
					site = actual.Omitted
				}
				incompatible("compile.argument-order", site.Span, call.Span)
				return
			}
			parameter = positional
			positional++
			if parameter >= len(mapped) {
				incompatible("compile.argument-count", call.Span, declaration.Name.Span)
				return
			}
		}
		if mapped[parameter].Text != "" {
			incompatible("compile.argument-duplicate", actual.Label.Span, mapped[parameter].Span)
			return
		}
		site := actual.Label
		if site.Text == "" {
			site = actual.Value
		}
		if actual.Omitted.Span.HasLocation() {
			site = actual.Omitted
			if declaration.Parameters[parameter].Optional.Text == "" {
				incompatible("compile.argument-count", site.Span, declaration.Parameters[parameter].Name.Span)
				return
			}
			omitted[parameter] = site
		}
		mapped[parameter] = site
		parameters[i] = parameter
	}
	for i, site := range mapped {
		if site.Text == "" && declaration.Parameters[i].Optional.Text == "" {
			incompatible("compile.argument-count", call.Span, declaration.Name.Span)
			return
		}
	}
	for i, actual := range call.Arguments {
		formal := declaration.Parameters[parameters[i]]
		if actual.Group != nil && formal.PassingMode == syntax.ByRef && (formal.Optional.Text != "" || formal.ParamArray.Text != "") {
			pending("Only grouped arguments mapped to required ByRef Long parameters are checked")
			return
		}
		if call.Kind == syntax.QualifiedCall && actual.Expression != nil && actual.Expression.Kind == syntax.FunctionCallExpression {
			if actual.Expression.Call == nil || formal.PassingMode != syntax.ByRef {
				pending("Argument shape, labels or expressions are outside the checked slice")
				return
			}
			if _, found := precedingArrayLocal(proc, call, actual.Expression.Call.Name.Text); !found {
				pending("Argument shape, labels or expressions are outside the checked slice")
				return
			}
		}
	}
	for i, actual := range call.Arguments {
		if actual.Omitted.Span.HasLocation() {
			continue
		}
		bound.associations = append(bound.associations, argumentAssociation{actual, declaration.Parameters[parameters[i]]})
	}
	for i, site := range mapped {
		if site.Text == "" || omitted[i].Span.HasLocation() {
			bound.omitted = append(bound.omitted, omittedArgument{declaration.Parameters[i], "Integer", omitted[i]})
		}
	}
	bound.argumentsAssociated = true
	if mixedNamed != nil && mixedNamed.literalFamily && (len(call.Arguments) != 2 ||
		call.Arguments[0].Label == (syntax.Atom{}) || call.Arguments[1].Label == (syntax.Atom{})) {
		pending("New literal execution requires two named exact-type actuals")
		return
	}
	// A direct, unique preceding Dim local can prove exact declared type
	// compatibility independently of executable reference binding. Expressions,
	// forwarded parameters and incomplete declarations remain outside this proof.
	byref := false
	byrefStaticComplete := true
	for _, association := range bound.associations {
		if association.parameter.PassingMode != syntax.ByRef {
			byrefStaticComplete = false
			continue
		}
		byref = true
		if association.actual.Group != nil {
			byrefStaticComplete = false
			if evidence, ok := groupedByRefValue(proc, call, association); ok {
				bound.byrefLocals = append(bound.byrefLocals, evidence)
				if !evidence.compatible {
					// The pinned specification requires exact types, but Office's
					// product documentation describes coercion for grouped ByRef
					// values. No adopted strict-spec profile or oracle resolves this.
					// Retain the type/sites without asserting either invalidity or
					// a conversion/temporary execution plan in the default check.
					r.gapWithReason(diagnostic.Unverified, "compile.call-arguments-unverified", association.actual.Value.Span, "Grouped Integer value mapped to required ByRef Long: pinned specification and Office product documentation differ; compatibility remains unverified")
				}
			}
			continue
		}
		if association.actual.Expression != nil && association.actual.Expression.Kind == syntax.FunctionCallExpression && association.actual.Expression.Call != nil {
			expression := association.actual.Expression
			array, found := precedingArrayLocal(proc, call, expression.Call.Name.Text)
			if found {
				access, complete := checkArrayElement(r, proc, call, expression, array)
				if complete {
					parameter := association.parameter
					if parameter.Optional.Text == "" && parameter.ParamArray.Text == "" && parameter.ArrayBounds.Text == "" && strings.EqualFold(parameter.Type.Text, "Long") {
						evidence := byrefLocalArgument{association: association, declaration: array.Name, sourceType: "Long", compatible: true, arrayElement: access}
						evidence.binding = &boundByRefArgument{
							call: call.Span, association: association, passingMode: parameter.PassingMode,
							actual:    boundLocation{id: boundID{array.Name.Span, boundLocalRole}, site: association.actual.Value, typ: "Long"},
							parameter: boundLocation{id: boundID{parameter.Name.Span, boundParameterRole}, site: parameter.Name, typ: "Long"},
						}
						bound.byrefLocals = append(bound.byrefLocals, evidence)
						continue
					}
				}
				byrefStaticComplete = false
				continue
			}
		}
		local, ok := precedingByRefLocal(proc, call, association.actual.Value.Text)
		if !ok {
			byrefStaticComplete = false
			continue
		}
		typ := "Long"
		if basic := basicLocalType(local.Type.Text); basic != "" {
			typ = basic
		}
		compatible := typ == "Long" // The normalized formal is always Long.
		evidence := byrefLocalArgument{association: association, declaration: local.Name, sourceType: typ, compatible: compatible}
		parameter := association.parameter
		if compatible && parameter.Optional.Text == "" && parameter.ParamArray.Text == "" && parameter.ArrayBounds.Text == "" {
			// MS-VBAL 5.6.10 / 5.3.1.11: this direct local has variable
			// classification and exactly the required formal's declared type.
			// These locations identify declarations only, never runtime cells.
			evidence.binding = &boundByRefArgument{
				call: call.Span, association: association, passingMode: parameter.PassingMode,
				actual:    boundLocation{id: boundID{local.Name.Span, boundLocalRole}, site: association.actual.Value, typ: "Long"},
				parameter: boundLocation{id: boundID{parameter.Name.Span, boundParameterRole}, site: parameter.Name, typ: "Long"},
			}
		}
		bound.byrefLocals = append(bound.byrefLocals, evidence)
		if !compatible {
			r.Violations = append(r.Violations, Violation{"compile.argument-type", association.actual.Value.Span, association.parameter.Type.Span})
		}
	}
	// Static direct-location evidence completes this narrow semantic association,
	// but does not produce an executable call or ByRef alias. Other ByRef shapes
	// remain statically incomplete; mixed signatures still need ByVal checking.
	if byref {
		bound.byrefStaticComplete = byrefStaticComplete && len(bound.byrefLocals) == len(bound.associations)
		if !bound.byrefStaticComplete || bound.ProcedureKind == syntax.Function {
			r.gapWithReason(diagnostic.Unsupported, "compile.call-arguments-unverified", call.Span, "Only direct local locations for required ByRef Long parameters have complete static association; other ByRef/value argument shapes remain unchecked")
		}
		return
	}
	for _, parameter := range declaration.Parameters {
		if parameter.PassingMode != syntax.ByVal {
			pending("ByRef argument type, Location, conversion and temporary checks remain pending")
			return
		}
	}
	var arguments []Argument
	for i, actual := range call.Arguments {
		if actual.Omitted.Span.HasLocation() {
			continue
		}
		expression := actual.Value
		argument := Argument{Label: actual.Label, Expression: expression, Parameter: declaration.Parameters[parameters[i]].Name}
		if mixedNamed != nil {
			a := mixedNamed.actuals[i]
			argument.Declaration, argument.SourceType = a.decl.name, a.sourceType()
			if argument.SourceType != executionTypeName(declaration.Parameters[parameters[i]].Type.Text) {
				pending("Named String/Long arguments require exact types after association")
				return
			}
		} else if mixed {
			argument.Declaration, argument.SourceType = mixedActuals[i].Declaration, mixedActuals[i].SourceType
		} else if namedThreeLongActuals != nil {
			argument.Declaration, argument.SourceType = namedThreeLongActuals[i].Declaration, namedThreeLongActuals[i].SourceType
		} else if stringParameter {
			if syntax.IsPlainIdentifier(expression.Text) {
				stringLocal, ok := bodyStringBinding(proc, call, expression.Text)
				if !ok {
					if declaration.Private && (strings.EqualFold(declaration.Type.Text, "Boolean") || privateStringFunctionSignature(declaration)) {
						if _, isLong := precedingLong(proc, call, expression.Text); isLong {
							r.Violations = append(r.Violations, Violation{"compile.argument-type", expression.Span, declaration.Parameters[parameters[i]].Type.Span})
							return
						}
					}
					r.gapWithReason(diagnostic.Unverified, "compile.call-arguments-unverified", call.Span, "String argument has no unique supported local or ByVal String parameter binding")
					return
				}
				argument.Declaration, argument.SourceType = stringLocal.Name, "String"
			} else if _, ok := decodeStringLiteral(expression.Text); ok {
				argument.SourceType = "String"
			} else if privateStringFunctionSignature(declaration) && actual.Expression != nil {
				checked := checkArithmetic(r, proc, call, actual.Expression)
				if checked == nil {
					return
				}
				if checked.typ != "String" {
					pending("String arguments require a statically String expression")
					return
				}
				argument.SourceType, argument.expression = checked.typ, checked
			} else if actual.Expression != nil && declaration.Private && singleStringLong(declaration) {
				proof, ok := r.trimActualSource(proc, call)
				if !ok {
					pending("Only a uniquely bound String local/parameter or String literal is checked")
					return
				}
				checked := checkArithmetic(r, proc, call, actual.Expression)
				if checked == nil || !reflect.DeepEqual(checked, proof.expression()) {
					return
				}
				argument.SourceType, argument.expression = "String", checked
				bound.trimStatement = proof.statement
			} else {
				pending("Only a uniquely bound String local/parameter or String literal is checked")
				return
			}
		} else if actual.Expression != nil {
			checked := checkArithmetic(r, proc, call, actual.Expression)
			if checked == nil {
				return
			}
			argument.SourceType, argument.expression = checked.typ, checked
		} else if _, ok := smallInteger(expression.Text); ok {
			argument.SourceType = "Integer"
		} else if syntax.IsPlainIdentifier(expression.Text) {
			local, ok := r.longBinding(proc, call, expression.Text)
			if !ok {
				r.gapWithReason(diagnostic.Unverified, "compile.call-arguments-unverified", call.Span, "Argument name has no unique supported procedure or same-module Long binding")
				return
			}
			argument.Declaration, argument.SourceType = local.Name, "Long"
		} else {
			pending("Only unsuffixed decimal Integer literals 0..32767 are checked")
			return
		}
		// MS-VBAL 5.3.1.11 and 5.5.1.1 allow Integer -> Long and Long -> Long.
		// No runtime coercion or value evaluation is performed here.
		arguments = append(arguments, argument)
	}
	bound.Arguments = arguments
	bound.ArgumentsChecked = true
	if mixedNamed != nil {
		if r.mixedNamed == nil {
			r.mixedNamed = make(map[source.Span]mixedOrigin)
		}
		bound.mixedStatement = mixedNamed.statement
		r.mixedNamed[mixedNamed.statement] = *mixedNamed
	}
}

func scalarDeclaration(d syntax.Item) bool {
	return len(d.ArrayDimensions) == 0 && !d.DynamicArrayDeclaration && d.ArrayBounds == (syntax.Atom{}) && d.ParamArray == (syntax.Atom{})
}

func requiredScalarByVal(d syntax.Item) bool {
	return scalarDeclaration(d) && d.PassingMode == syntax.ByVal && strings.EqualFold(d.Passing.Text, "ByVal") &&
		d.Passing.Span.HasLocation() && d.Optional == (syntax.Atom{}) && d.Value == (syntax.Atom{})
}

func privateStringLongFunctionSignature(d syntax.Item) bool {
	return d.Private && stringLongFunctionSignature(d)
}

func stringLongFunctionSignature(d syntax.Item) bool {
	return d.Kind == syntax.Function && strings.EqualFold(d.Type.Text, "Long") && scalarDeclaration(d) &&
		len(d.Parameters) == 2 && requiredScalarByVal(d.Parameters[0]) && requiredScalarByVal(d.Parameters[1]) &&
		strings.EqualFold(d.Parameters[0].Type.Text, "String") && strings.EqualFold(d.Parameters[1].Type.Text, "Long")
}

// Count every declaration before testing source order. A later Dim (including
// an array) disqualifies both a preceding local and a same-name parameter.
func uniqueProcedureScalar(proc, use syntax.Item, name string) (syntax.Item, bool) {
	if !syntax.IsPlainIdentifier(name) || proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, name) {
		return syntax.Item{}, false
	}
	var found syntax.Item
	count := 0
	for _, declarations := range [][]syntax.Item{proc.Parameters, proc.Body} {
		for _, d := range declarations {
			if syntax.UnverifiedScope(d) {
				return syntax.Item{}, false
			}
			if d.Kind == syntax.Local && strings.EqualFold(d.Name.Text, name) {
				found = d
				count++
			}
		}
	}
	start, _ := use.Span.Bounds()
	_, end := found.Span.Bounds()
	return found, count == 1 && scalarDeclaration(found) && found.Name.Span.HasLocation() &&
		found.Name.Span.Source() == use.Span.Source() && end <= start
}

// Validate all leaves before the common association pass. A known ordinary
// positional list of the wrong length still reaches its arity diagnostic.
func stringLongActuals(proc, call syntax.Item) *[2]Argument {
	if call.Kind != syntax.SimpleValueCall || call.Qualifier != (syntax.Atom{}) {
		return nil
	}
	var values [2]Argument
	for i, actual := range call.Arguments {
		if actual.Label != (syntax.Atom{}) || actual.Omitted != (syntax.Atom{}) || actual.Group != nil || actual.Expression != nil {
			return nil
		}
		if !actual.Value.Span.HasLocation() || actual.Value.Span.Source() != call.Span.Source() {
			return nil
		}
		var value Argument
		text := actual.Value.Text
		if syntax.IsPlainIdentifier(text) {
			d, ok := uniqueProcedureScalar(proc, call, text)
			if !ok {
				return nil
			}
			for _, parameter := range proc.Parameters {
				if parameter.Name == d.Name && !requiredScalarByVal(parameter) {
					return nil
				}
			}
			value.Declaration, value.SourceType = d.Name, executionTypeName(d.Type.Text)
			if value.SourceType != "String" && value.SourceType != "Long" {
				return nil
			}
		} else if _, ok := smallInteger(text); ok {
			value.SourceType = "Integer"
		} else if _, ok := decodeStringLiteral(text); ok && !strings.ContainsAny(text, "\r\n") {
			value.SourceType = "String"
		} else {
			return nil
		}
		if len(call.Arguments) == len(values) {
			if i == 0 && value.SourceType != "String" || i == 1 && value.SourceType == "String" {
				return nil
			}
			values[i] = value
		}
	}
	return &values
}

func privateBooleanFunctionSignature(declaration syntax.Item) bool {
	if declaration.Kind != syntax.Function || !declaration.Private || !strings.EqualFold(declaration.Type.Text, "Boolean") || len(declaration.Parameters) != 1 {
		return false
	}
	formal := declaration.Parameters[0]
	return (strings.EqualFold(formal.Type.Text, "Long") || strings.EqualFold(formal.Type.Text, "String")) &&
		formal.PassingMode == syntax.ByVal && formal.Optional.Text == "" && formal.ParamArray.Text == "" && formal.ArrayBounds.Text == ""
}

func privateThreeLongFunctionSignature(declaration syntax.Item) bool {
	if declaration.Kind != syntax.Function || !declaration.Private || len(declaration.Parameters) != 3 || !strings.EqualFold(declaration.Type.Text, "Long") {
		return false
	}
	for _, parameter := range declaration.Parameters {
		if !strings.EqualFold(parameter.Type.Text, "Long") || parameter.PassingMode != syntax.ByVal || parameter.Optional.Text != "" || parameter.ParamArray.Text != "" || parameter.ArrayBounds.Text != "" {
			return false
		}
	}
	return true
}

// Check the supported value shape before association so an unchecked actual
// cannot supply evidence for an argument-list violation. Short lists still
// reach the common required-parameter check.
func privateThreeLongNamedActuals(proc, call syntax.Item) []Argument {
	if call.Kind != syntax.SimpleValueCall || call.Qualifier.Span.HasLocation() || call.Qualifier.Text != "" {
		return nil
	}
	actuals := make([]Argument, 0, len(call.Arguments))
	for _, actual := range call.Arguments {
		if actual.Group != nil || actual.Expression != nil || actual.Omitted.Span.HasLocation() || !syntax.IsPlainIdentifier(actual.Value.Text) {
			return nil
		}
		local, ok := precedingLong(proc, call, actual.Value.Text)
		if !ok || len(local.ArrayDimensions) != 0 || local.DynamicArrayDeclaration || local.ArrayBounds.Text != "" ||
			local.Optional.Text != "" || local.ParamArray.Text != "" {
			return nil
		}
		if !uniqueRequiredLongSource(proc, local) {
			return nil
		}
		actuals = append(actuals, Argument{Declaration: local.Name, SourceType: "Long"})
	}
	return actuals
}

func uniqueRequiredLongSource(proc, local syntax.Item) bool {
	// Parameters share syntax.Local with Dim declarations. Use declaration
	// identity to require the parameter's explicit, required ByVal mode.
	for _, parameter := range proc.Parameters {
		if parameter.Name.Span == local.Name.Span {
			return parameter.PassingMode == syntax.ByVal
		}
	}
	// precedingLong only counts preceding Dim locals for a local use. A
	// second declaration later in the procedure also prevents uniqueness here.
	for _, item := range proc.Body {
		if item.Kind == syntax.Local && item.Name.Span != local.Name.Span && strings.EqualFold(item.Name.Text, local.Name.Text) {
			return false
		}
	}
	return local.Kind == syntax.Local
}

// A value expression keeps its declared type (5.6.6). It does not gain ByVal
// coercion rules merely because ByRef's runtime value branch needs a new local.
func groupedByRefValue(proc, call syntax.Item, association argumentAssociation) (byrefLocalArgument, bool) {
	parameter := association.parameter
	if parameter.Optional.Text != "" || parameter.ParamArray.Text != "" || parameter.ArrayBounds.Text != "" || !strings.EqualFold(parameter.Type.Text, "Long") {
		return byrefLocalArgument{}, false
	}
	group := association.actual.Group
	leaf := group
	for leaf.Kind == syntax.GroupExpression {
		leaf = leaf.Left
	}
	evidence := byrefLocalArgument{association: association, group: group}
	switch leaf.Kind {
	case syntax.NumberExpression:
		if _, ok := smallInteger(leaf.Site.Text); !ok {
			return byrefLocalArgument{}, false
		}
		evidence.sourceType = "Integer"
	case syntax.NameExpression:
		local, ok := precedingByRefLocal(proc, call, leaf.Site.Text)
		if !ok || !strings.EqualFold(local.Type.Text, "Long") {
			return byrefLocalArgument{}, false
		}
		evidence.declaration, evidence.sourceType = local.Name, "Long"
	default:
		return byrefLocalArgument{}, false
	}
	evidence.compatible = evidence.sourceType == "Long"
	// Exact-type evidence only: the Integer/Long source conflict remains
	// unverified, with no conversion or executable temporary plan inferred.
	evidence.temporaryRequired = evidence.compatible
	return evidence, true
}

// precedingByRefLocal admits only explicitly declared Dim locals. In particular
// a parameter's name/type is not proof that reference forwarding is implemented.
func precedingByRefLocal(proc, call syntax.Item, name string) (syntax.Item, bool) {
	if !syntax.IsPlainIdentifier(name) || proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, name) {
		return syntax.Item{}, false
	}
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			return syntax.Item{}, false
		}
	}
	var candidate syntax.Item
	count := 0
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) {
			return syntax.Item{}, false
		}
		if item.Kind == syntax.Local && strings.EqualFold(item.Name.Text, name) {
			candidate = item
			count++
		}
	}
	start, _ := call.Span.Bounds()
	localStart, _ := candidate.Span.Bounds()
	return candidate, count == 1 && localStart < start && (strings.EqualFold(candidate.Type.Text, "Long") || basicLocalType(candidate.Type.Text) != "")
}

func precedingLong(proc, call syntax.Item, name string) (syntax.Item, bool) {
	return precedingLongBinding(proc, call, name, false)
}

// Body references may identify a required ByRef declaration without proving
// caller reference binding. Call arguments continue through precedingLong.
func precedingLongBinding(proc, call syntax.Item, name string, byrefBody bool) (syntax.Item, bool) {
	// A Function result is not an explicit parameter/Dim local. In particular a
	// conflicting Dim must not impersonate that implicit location in arguments.
	if proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, name) {
		return syntax.Item{}, false
	}
	var candidate syntax.Item
	count := 0
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			candidate = parameter
			count++
		}
	}
	parameterFound := count > 0
	start, _ := call.Span.Bounds()
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) {
			return syntax.Item{}, false
		}
		localStart, _ := item.Span.Bounds()
		if item.Kind == syntax.Local && strings.EqualFold(item.Name.Text, name) {
			// A later local cannot shadow a parameter legally: the pair is a
			// proved duplicate, not a valid parameter binding at this call site.
			if localStart < start || parameterFound {
				candidate = item
				count++
			}
		}
	}
	modeKnown := candidate.PassingMode != syntax.ByRef || byrefBody && candidate.Optional.Text == "" && candidate.ParamArray.Text == "" && candidate.ArrayBounds.Text == ""
	return candidate, count == 1 && strings.EqualFold(candidate.Type.Text, "Long") && modeKnown
}

// privateStringFunctionSignature is the selected same-module String helper
// contract. General String coercions and public helper signatures remain outside it.
func privateStringFunctionSignature(declaration syntax.Item) bool {
	if declaration.Kind != syntax.Function || !declaration.Private || !strings.EqualFold(declaration.Type.Text, "String") || len(declaration.Parameters) != 1 {
		return false
	}
	formal := declaration.Parameters[0]
	return strings.EqualFold(formal.Type.Text, "String") && formal.PassingMode == syntax.ByVal && formal.Optional.Text == "" && formal.ParamArray.Text == "" && formal.ArrayBounds.Text == ""
}
