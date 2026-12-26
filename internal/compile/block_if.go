package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// A source value's known declared type is independent of whether its Boolean
// context conversion has been checked. No guest value is evaluated here.
type checkedCondition struct {
	singleCase *caseEvidence
	span       source.Span
	value      checkedExpression
	conversion *letConversion // nil means unverified, never an implicit identity.
}

func checkIfCondition(r *Result, proc, item syntax.Item) {
	checkBooleanCondition(r, proc, item, "compile.if-condition-unverified", "If", true)
}

func checkDoWhileCondition(r *Result, proc, item syntax.Item) {
	checkBooleanCondition(r, proc, item, "compile.do-while-condition-unverified", "Do While", false)
}

func checkDoUntilCondition(r *Result, proc, item syntax.Item) {
	checkBooleanCondition(r, proc, item, "compile.do-until-condition-unverified", "Do Until", false)
}

func checkBooleanCondition(r *Result, proc, item syntax.Item, code diagnostic.Code, construct string, allowPrivateBooleanCall bool) {
	c := checkedCondition{span: item.Span, value: checkedExpression{kind: item.Condition.Kind, site: item.Condition.Site}}
	switch item.Condition.Kind {
	case syntax.ComparisonExpression:
		if e := checkComparison(r, proc, item, item.Condition); e != nil {
			c.value = *e
		}
	case syntax.GroupExpression:
		var e *checkedExpression
		if containsBooleanOperator(item.Condition) || allowPrivateBooleanCall && groupContainsCallOrNot(item.Condition) {
			e = checkBooleanOperand(r, proc, item, item.Condition, allowPrivateBooleanCall)
		} else {
			e = checkComparison(r, proc, item, item.Condition)
		}
		if e != nil {
			c.value = *e
		}
	case syntax.BinaryExpression:
		if strings.EqualFold(item.Condition.Operator.Text, "And") || strings.EqualFold(item.Condition.Operator.Text, "Or") {
			if e := checkBooleanOperand(r, proc, item, item.Condition, allowPrivateBooleanCall); e != nil {
				c.value = *e
			}
		}
	case syntax.BooleanExpression:
		c.value.typ = "Boolean"
	case syntax.StringExpression:
		c.value.typ = "String"
	case syntax.NumberExpression:
		if _, ok := smallInteger(item.Condition.Site.Text); ok {
			c.value.typ = "Integer"
		}
	case syntax.NameExpression:
		if local, ok := precedingBasicLocal(proc, item, item.Condition.Site.Text); ok {
			c.value.typ = basicLocalType(local.Type.Text)
			c.value.declaration = local.Name
		} else if local, ok := r.longBinding(proc, item, item.Condition.Site.Text); ok {
			c.value.typ = "Long"
			c.value.declaration = local.Name
		}
	case syntax.QualifiedNameExpression, syntax.UnaryExpression, syntax.FunctionCallExpression:
		if e := checkValueExpression(r, proc, item, item.Condition, allowPrivateBooleanCall); e != nil {
			if allowPrivateBooleanCall && e.call != nil && e.typ != "Boolean" {
				r.gap("compile.call-return-unverified", e.call.Span, "Direct Block If calls require a checked Boolean-returning Function")
			} else {
				c.value = *e
			}
		}
	}
	if c.value.typ == "Boolean" {
		c.conversion = &letConversion{"Boolean", "Boolean"}
	} else {
		r.gap(code, item.Condition.Site.Span, construct+" condition lacks a checked Boolean-context conversion; other conversions or lookups remain unverified")
	}
	r.conditions = append(r.conditions, c)
}

// checkPrivateBooleanCall uses the declaration and actual/formal mapping
// selected by the simple-name binder. The direct If signature and exact-type
// positional actual rule also apply to logical operands.
func checkPrivateBooleanCall(r *Result, call *syntax.Item, fact *Call) bool {
	var declaration syntax.Item
	for _, candidate := range r.moduleNames.procedures[strings.ToLower(call.Name.Text)] {
		if candidate.Name.Span == fact.Declaration.Span {
			declaration = candidate
			break
		}
	}
	if !privateBooleanFunctionSignature(declaration) {
		r.gap("compile.call-return-unverified", fact.Span, "Boolean helper must resolve to a same-module Private Function with one required scalar ByVal Long or String parameter")
		return false
	}
	formal := declaration.Parameters[0]
	if len(call.Arguments) != 1 || call.Arguments[0].Label.Text != "" || call.Arguments[0].Group != nil || len(fact.Arguments) != 1 ||
		fact.Arguments[0].Label.Text != "" || !strings.EqualFold(fact.Arguments[0].SourceType, formal.Type.Text) ||
		!fact.argumentsAssociated || len(fact.associations) != 1 || fact.associations[0].parameter.Name.Span != formal.Name.Span {
		r.gap("compile.call-return-unverified", fact.Span, "Boolean helper requires one checked positional actual with the formal's declared type")
		return false
	}
	return true
}

func groupContainsCallOrNot(expression *syntax.Expression) bool {
	for expression != nil && expression.Kind == syntax.GroupExpression {
		expression = expression.Left
	}
	return expression != nil && (expression.Kind == syntax.FunctionCallExpression ||
		expression.Kind == syntax.UnaryExpression && strings.EqualFold(expression.Operator.Text, "Not"))
}

func containsBooleanOperator(expression *syntax.Expression) bool {
	if expression == nil {
		return false
	}
	if expression.Kind == syntax.BinaryExpression && (strings.EqualFold(expression.Operator.Text, "And") || strings.EqualFold(expression.Operator.Text, "Or")) {
		return true
	}
	return containsBooleanOperator(expression.Left) || containsBooleanOperator(expression.Right)
}
