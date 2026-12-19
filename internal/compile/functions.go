package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// A result location is introduced by the Function header, never by fabricating
// a Dim declaration. Collisions and incomplete procedure scopes remain pending.
func resultLocationKnown(proc syntax.Item) bool {
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, proc.Name.Text) {
			return false
		}
	}
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) || item.Kind == syntax.Local && strings.EqualFold(item.Name.Text, proc.Name.Text) {
			return false
		}
	}
	return true
}

func checkResultAssignment(r *Result, proc, item syntax.Item) {
	pending := func() {
		r.gap("compile.function-result-unverified", item.Span, "Function result location or source value is not uniquely checked")
	}
	if !resultLocationKnown(proc) {
		pending()
		return
	}
	a := ValueAssignment{Span: item.Span, Target: item.Name, Declaration: proc.Name, TargetType: proc.Type, Value: item.Value, FunctionResult: true}
	if strings.EqualFold(proc.Type.Text, "Boolean") {
		if item.LiteralKind == syntax.BooleanExpression {
			a.SourceType = "Boolean"
		} else if item.Arithmetic != nil {
			expression := checkBooleanExpression(r, proc, item, item.Arithmetic)
			if expression == nil || expression.typ != "Boolean" {
				pending()
				return
			}
			a.SourceType, a.expression = expression.typ, expression
		} else {
			pending()
			return
		}
		r.ValueAssignments = append(r.ValueAssignments, a)
		return
	}
	if strings.EqualFold(proc.Type.Text, "String") {
		if _, ok := decodeStringLiteral(item.Value.Text); ok {
			a.SourceType = "String"
		} else if syntax.IsPlainIdentifier(item.Value.Text) && !strings.EqualFold(item.Value.Text, proc.Name.Text) {
			local, ok := bodyStringBinding(proc, item, item.Value.Text)
			if !ok {
				pending()
				return
			}
			a.SourceDeclaration, a.SourceType = local.Name, "String"
		} else {
			pending()
			return
		}
	} else if _, ok := smallInteger(item.Value.Text); ok {
		a.SourceType = "Integer"
	} else if syntax.IsPlainIdentifier(item.Value.Text) && !strings.EqualFold(item.Value.Text, proc.Name.Text) {
		local, ok := r.bodyLongBinding(proc, item, item.Value.Text)
		if ok {
			a.SourceDeclaration, a.SourceType = local.Name, "Long"
		} else if doubleLocal, found := precedingDoubleLocal(proc, item, item.Value.Text); found && strings.EqualFold(proc.Type.Text, "Double") {
			a.SourceDeclaration, a.SourceType = doubleLocal.Name, "Double"
		} else {
			pending()
			return
		}
	} else {
		pending()
		return
	}
	r.ValueAssignments = append(r.ValueAssignments, a)
}

// Only calls recorded while checking this RHS participate, including calls
// inside operands and groups. Result variables and indexed targets already
// have separate location checks. A Long element type cannot prove scalarity.
func (r *Result) checkStringLongDestination(proc, item, target syntax.Item, firstCall int) bool {
	for i := firstCall; i < len(r.Calls); i++ {
		call := &r.Calls[i]
		if !call.ArgumentsChecked || call.ProcedureKind != syntax.Function || !strings.EqualFold(call.ReturnType.Text, "Long") ||
			len(call.parameters) != 2 || !strings.EqualFold(call.parameters[0].Type.Text, "String") || !strings.EqualFold(call.parameters[1].Type.Text, "Long") {
			continue
		}
		// Only the Private mixed signature can publish this checked pair.
		if strings.EqualFold(target.Type.Text, "Long") && scalarDeclaration(target) {
			if target.Kind == syntax.ModuleVariable {
				return true
			}
			if d, ok := uniqueProcedureScalar(proc, item, item.Name.Text); ok && d.Name == target.Name {
				return true
			}
		}
		r.gap("compile.value-assignment-unverified", item.Span, "String/Long Function value requires a unique scalar Long destination")
		return false
	}
	return true
}

func checkValueCallAssignment(r *Result, proc, item syntax.Item, bind func(*Result, syntax.Item, syntax.Item)) {
	firstCall := len(r.Calls)
	stringTarget, stringLocal := assignmentBasicBinding(proc, item, item.Name.Text)
	if item.Expression != nil && item.Expression.Kind == syntax.SimpleValueCall && (isStringIntrinsic(item.Expression.Name.Text) || stringLocal && strings.EqualFold(stringTarget.Type.Text, "String")) {
		indices, _ := normalizeCallArrayCandidates(item.Expression)
		expression := &syntax.Expression{Kind: syntax.FunctionCallExpression, Site: item.Value, Call: item.Expression, ArrayIndices: indices}
		value := checkArithmetic(r, proc, item, expression)
		if value == nil {
			return
		}
		assignment := ValueAssignment{Span: item.Span, Target: item.Name, Value: item.Value, SourceType: value.typ, expression: value}
		if proc.Kind == syntax.Function && strings.EqualFold(item.Name.Text, proc.Name.Text) {
			if !resultLocationKnown(proc) || !(strings.EqualFold(proc.Type.Text, value.typ) || value.typ == "Integer" && strings.EqualFold(proc.Type.Text, "Long")) {
				r.gap("compile.value-assignment-unverified", item.Span, "Intrinsic result is incompatible with the uniquely checked Function result")
				return
			}
			assignment.Declaration, assignment.TargetType, assignment.FunctionResult = proc.Name, proc.Type, true
		} else if value.typ == "Array(String)" && strings.EqualFold(item.Expression.Name.Text, "Split") && r.runtimeVariantSlice {
			local, ok := precedingVariantLocal(proc, item, item.Name.Text)
			if !ok {
				r.gap("compile.value-assignment-unverified", item.Name.Span, "Split result requires a unique preceding Variant local")
				return
			}
			assignment.Declaration, assignment.TargetType = local.Name, local.Type
		} else if value.typ == "Double" && strings.EqualFold(item.Expression.Name.Text, "CDbl") && r.runtimeVariantSlice {
			local, ok := precedingVariantLocal(proc, item, item.Name.Text)
			if !ok {
				r.gap("compile.value-assignment-unverified", item.Name.Span, "CDbl result requires a unique preceding Variant local")
				return
			}
			assignment.Declaration, assignment.TargetType = local.Name, local.Type
		} else if value.typ == "String" {
			local, ok := assignmentBasicBinding(proc, item, item.Name.Text)
			if !ok || basicLocalType(local.Type.Text) != "String" {
				r.gap("compile.value-assignment-unverified", item.Name.Span, "String intrinsic result requires a unique preceding String local")
				return
			}
			assignment.Declaration, assignment.TargetType = local.Name, local.Type
		} else {
			local, ok := r.assignmentLongBinding(proc, item)
			if !ok || !(strings.EqualFold(local.Type.Text, value.typ) || value.typ == "Integer" && strings.EqualFold(local.Type.Text, "Long")) {
				r.gap("compile.value-assignment-unverified", item.Name.Span, "Numeric intrinsic result requires a unique Long target")
				return
			}
			if !r.checkStringLongDestination(proc, item, local, firstCall) {
				return
			}
			assignment.Declaration, assignment.TargetType = local.Name, local.Type
		}
		r.ValueAssignments = append(r.ValueAssignments, assignment)
		return
	}
	if item.Expression != nil && item.Expression.Kind == syntax.SimpleValueCall {
		_, arraySource := precedingArrayLocal(proc, item, item.Expression.Name.Text)
		if !arraySource {
			_, arraySource = precedingVariantSplitArray(proc, item, item.Expression.Name.Text)
		}
		if arraySource {
			indices, _ := normalizeCallArrayCandidates(item.Expression)
			expression := &syntax.Expression{Kind: syntax.FunctionCallExpression, Site: item.Value, Call: item.Expression, ArrayIndices: indices}
			checked := checkArithmetic(r, proc, item, expression)
			if checked == nil {
				return
			}
			if proc.Kind == syntax.Function && strings.EqualFold(item.Name.Text, proc.Name.Text) {
				if !resultLocationKnown(proc) {
					r.gap("compile.function-result-unverified", item.Span, "Function result location is not uniquely checked")
					return
				}
				r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{Span: item.Span, Target: item.Name, Declaration: proc.Name, TargetType: proc.Type, Value: item.Value, SourceType: checked.typ, FunctionResult: true, expression: checked})
				return
			}
			if target, ok := assignmentBasicBinding(proc, item, item.Name.Text); ok && basicLocalType(target.Type.Text) == checked.typ {
				r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{Span: item.Span, Target: item.Name, Declaration: target.Name, TargetType: target.Type, Value: item.Value, SourceType: checked.typ, expression: checked})
				return
			}
			target, ok := r.assignmentLongBinding(proc, item)
			if !ok || len(target.ArrayDimensions) > 0 {
				r.gap("compile.value-assignment-unverified", item.Span, "Array element value target is not a unique supported scalar Long or String location")
				return
			}
			r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{Span: item.Span, Target: item.Name, Declaration: target.Name, TargetType: target.Type, Value: item.Value, SourceType: checked.typ, expression: checked})
			return
		}
	}
	if proc.Kind == syntax.Function && strings.EqualFold(item.Name.Text, proc.Name.Text) && item.Expression != nil && item.Expression.Kind == syntax.SimpleValueCall {
		if !resultLocationKnown(proc) {
			r.gap("compile.function-result-unverified", item.Span, "Function result location is not uniquely checked")
			return
		}
		indices, _ := normalizeCallArrayCandidates(item.Expression)
		expression := &syntax.Expression{Kind: syntax.FunctionCallExpression, Site: item.Value, Call: item.Expression, ArrayIndices: indices}
		checked := checkArithmetic(r, proc, item, expression)
		if checked != nil {
			if !strings.EqualFold(proc.Type.Text, checked.typ) && !(checked.typ == "Integer" && strings.EqualFold(proc.Type.Text, "Long")) {
				r.gap("compile.value-assignment-unverified", item.Span, "Called Function result requires a compatible Function result target")
				return
			}
			r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{Span: item.Span, Target: item.Name, Declaration: proc.Name, TargetType: proc.Type, Value: item.Value, SourceType: checked.typ, FunctionResult: true, expression: checked})
		}
		return
	}
	if bind == nil {
		r.gap("compile.call-project-unverified", item.Span, "Qualified value call requires project declarations and complete reference project names")
		return
	}
	bind(r, proc, *item.Expression)
	if len(r.Calls) == firstCall {
		return
	}
	call := r.Calls[firstCall]
	if call.ProcedureKind == syntax.Sub {
		r.Violations = append(r.Violations, Violation{"compile.sub-value", call.Span, call.Declaration.Span})
		return
	}
	if call.Declaration.Span == proc.Name.Span {
		return
	}
	if !call.ArgumentsChecked {
		return
	}
	if !strings.EqualFold(call.ReturnType.Text, "Long") {
		r.gap("compile.value-assignment-unverified", item.Span, "Called Function result requires a compatible checked target")
		return
	}
	// Calls can write a preceding Dim Long or a checked accessible module Long variable.
	// Result assignments from calls and parameter targets stay pending.
	local, ok := r.assignmentLongBinding(proc, item)
	localDeclaration := false
	for _, candidate := range proc.Body {
		if candidate.Kind == syntax.Local && candidate.Name.Span == local.Name.Span {
			localDeclaration = true
		}
	}
	if !ok || !localDeclaration && local.Kind != syntax.ModuleVariable || proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, item.Name.Text) {
		r.gap("compile.value-assignment-unverified", item.Span, "Value call target is not a unique supported local or accessible module Long variable")
		return
	}
	if !r.checkStringLongDestination(proc, item, local, firstCall) {
		return
	}
	r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{Span: item.Span, Target: item.Name, Declaration: local.Name, TargetType: local.Type, Value: item.Value, SourceDeclaration: call.Declaration, SourceType: "Long", Call: &call})
}
