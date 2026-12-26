package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func checkComparisonAssignment(r *Result, proc, item syntax.Item) {
	if proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, item.Name.Text) && strings.EqualFold(proc.Type.Text, "Boolean") {
		expression := checkBooleanExpression(r, proc, item, item.Comparison)
		if expression != nil && expression.typ == "Boolean" {
			r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{
				Span: item.Span, Target: item.Name, Declaration: proc.Name, TargetType: proc.Type,
				Value: item.Value, SourceType: expression.typ, FunctionResult: true, expression: expression,
			})
		}
		return
	}
	local, ok := precedingBasicLocal(proc, item, item.Name.Text)
	if !ok || basicLocalType(local.Type.Text) != "Boolean" {
		r.gap("compile.value-assignment-unverified", item.Name.Span, "Comparison assignment requires a unique preceding Boolean local; other target conversions remain unchecked")
		return
	}
	e := checkBooleanExpression(r, proc, item, item.Comparison)
	if e != nil {
		if e.typ != "Boolean" {
			r.gapWithReason(diagnostic.Unsupported, "compile.boolean-expression-unverified", e.site.Span, "Boolean assignment requires statically Boolean expression operands")
			return
		}
		r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{Span: item.Span, Target: item.Name, Declaration: local.Name, TargetType: local.Type, Value: item.Value, SourceType: e.typ, expression: e})
	}
}

// MS-VBAL 5.6.9.5: Integer/Long operands give a Boolean declared result.
// The effective numeric type records the statically known runtime coercions;
// no comparison, arithmetic evaluation or constant folding takes place.
func checkComparison(r *Result, proc, item syntax.Item, expr *syntax.Expression) *checkedExpression {
	if expr == nil {
		r.gap("compile.comparison-unverified", item.Span, "Comparison syntax is incomplete")
		return nil
	}
	e := &checkedExpression{kind: expr.Kind, site: expr.Site, operator: expr.Operator}
	switch expr.Kind {
	case syntax.GroupExpression:
		e.left = checkComparison(r, proc, item, expr.Left)
		if e.left == nil {
			return nil
		}
		e.typ = e.left.typ
	case syntax.ComparisonExpression:
		switch expr.Operator.Text {
		case "=", "<>", "<", ">", "<=", ">=":
		default:
			r.gap("compile.comparison-unverified", expr.Site.Span, "Comparison operator is outside this slice")
			return nil
		}
		if !comparisonOperandCallsWithinBoundary(r, proc, item, expr.Left, true) || !comparisonOperandCallsWithinBoundary(r, proc, item, expr.Right, true) {
			r.gap("compile.comparison-unverified", expr.Site.Span, "Function calls are checked only as direct comparison operands")
			return nil
		}
		e.left, e.right = checkComparisonOperand(r, proc, item, expr.Left), checkComparisonOperand(r, proc, item, expr.Right)
		if e.left == nil || e.right == nil {
			return nil
		}
		if e.left.typ == "String" && e.right.typ == "String" {
			if !setStringComparison(e, expr.Operator.Text) {
				r.gapWithReason(diagnostic.Unsupported, "compile.comparison-unverified", expr.Operator.Span, "String comparison supports only equality and inequality in the binary comparison slice")
				return nil
			}
			return e
		} else if e.left.typ == "Integer" || e.left.typ == "Long" {
			if e.right.typ != "Integer" && e.right.typ != "Long" {
				r.gapWithReason(diagnostic.Unsupported, "compile.comparison-unverified", expr.Operator.Span, "Comparison operands must both be String or numeric in the supported subset")
				return nil
			}
			e.operandType = "Integer"
			if e.left.typ == "Long" || e.right.typ == "Long" {
				e.operandType = "Long"
			}
		} else {
			r.gapWithReason(diagnostic.Unsupported, "compile.comparison-unverified", expr.Operator.Span, "Comparison operands must both be String or numeric in the supported subset")
			return nil
		}
		e.typ = "Boolean"
	default:
		r.gap("compile.comparison-unverified", expr.Site.Span, "Comparison expression is outside this slice")
		return nil
	}
	return e
}

// MS-VBAL 5.6.9.5. Case uses implicit equality with no operator token.
func setStringComparison(e *checkedExpression, op string) bool {
	if e.left == nil || e.right == nil || e.left.typ != "String" || e.right.typ != "String" ||
		(op != "=" && op != "<>") {
		return false
	}
	e.stringComparison, e.operandType, e.typ = op, "String", "Boolean"
	return true
}

func checkComparisonOperand(r *Result, proc, item syntax.Item, expr *syntax.Expression) *checkedExpression {
	if call := directComparisonCall(proc, item, expr); call != nil {
		if declaration, ok := comparisonSubValueTarget(r, proc, call); ok {
			r.Violations = append(r.Violations, Violation{"compile.sub-value", call.Span, declaration.Name.Span})
			return nil
		}
	}
	return checkArithmetic(r, proc, item, expr)
}

// Parentheses around a comparison operand do not add an operation.
func directComparisonCall(proc, item syntax.Item, expr *syntax.Expression) *syntax.Item {
	for expr != nil && expr.Kind == syntax.GroupExpression {
		expr = expr.Left
	}
	if expr == nil || expr.Kind != syntax.FunctionCallExpression || expr.Call == nil || expr.Call.Kind != syntax.SimpleValueCall {
		return nil
	}
	if _, ok := precedingArrayLocal(proc, item, expr.Call.Name.Text); ok {
		return nil
	}
	if _, ok := precedingVariantSplitArray(proc, item, expr.Call.Name.Text); ok {
		return nil
	}
	return expr.Call
}

// Keep the established array/String-intrinsic comparison paths. The new
// same-module Function call path is limited to a whole comparison operand,
// allowing harmless grouping around it.
func comparisonOperandCallsWithinBoundary(r *Result, proc, item syntax.Item, expr *syntax.Expression, direct bool) bool {
	if expr == nil {
		return true
	}
	if expr.Kind == syntax.GroupExpression {
		return comparisonOperandCallsWithinBoundary(r, proc, item, expr.Left, direct)
	}
	if expr.Kind == syntax.FunctionCallExpression {
		if expr.Call == nil {
			return false
		}
		if isStringIntrinsic(expr.Call.Name.Text) {
			return true
		}
		if len(expr.ArrayIndices) > 0 {
			if _, ok := precedingArrayLocal(proc, item, expr.Call.Name.Text); ok {
				return true
			}
			if _, ok := precedingVariantSplitArray(proc, item, expr.Call.Name.Text); ok {
				return true
			}
		}
		return direct && expr.Call.Kind == syntax.SimpleValueCall
	}
	return comparisonOperandCallsWithinBoundary(r, proc, item, expr.Left, false) &&
		comparisonOperandCallsWithinBoundary(r, proc, item, expr.Right, false)
}

// A uniquely resolved same-module Sub is a known non-value for this comparison
// check. Keep generic arithmetic's existing unresolved call diagnostic intact.
func comparisonSubValueTarget(r *Result, proc syntax.Item, call *syntax.Item) (syntax.Item, bool) {
	if call == nil || call.Kind != syntax.SimpleValueCall || !r.moduleNames.complete || !r.moduleNames.explicit {
		return syntax.Item{}, false
	}
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, call.Name.Text) {
			return syntax.Item{}, false
		}
	}
	for _, local := range proc.Body {
		if syntax.UnverifiedScope(local) {
			return syntax.Item{}, false
		}
		if local.Kind == syntax.Local && strings.EqualFold(local.Name.Text, call.Name.Text) {
			return syntax.Item{}, false
		}
	}
	candidates := r.moduleNames.procedures[strings.ToLower(call.Name.Text)]
	if len(candidates) != 1 || candidates[0].Kind != syntax.Sub || len(r.moduleNames.variables[strings.ToLower(call.Name.Text)]) != 0 {
		return syntax.Item{}, false
	}
	return candidates[0], true
}
