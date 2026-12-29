package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func checkDoubleRound(r *Result, proc, item syntax.Item, expr *syntax.Expression, subtotalTerm bool) *checkedExpression {
	direct := !subtotalTerm && item.Expression == expr.Call && item.Value == expr.Site
	actuals, ok := roundActuals(proc, expr, direct, subtotalTerm)
	if !ok {
		r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", expr.Site.Span, "Expected unshadowed Round with a Double expression and literal 2")
		return nil
	}
	mode := doubleRoundOperand
	if subtotalTerm {
		mode = subtotalRoundFactor
	}
	first := checkArithmeticIn(r, proc, item, actuals[0], mode)
	if first == nil {
		return nil
	}
	if first.typ != "Double" {
		r.gapWithReason(diagnostic.Unsupported, "compile.arithmetic-unverified", first.site.Span, "Round requires a Double first operand")
		return nil
	}
	return &checkedExpression{
		kind: expr.Kind, site: expr.Site, typ: "Double", intrinsic: intrinsic.RoundDoubleTwoPlaces,
		arguments: []*checkedExpression{first, {kind: syntax.NumberExpression, site: actuals[1].Site, typ: "Integer"}},
	}
}

func roundActuals(proc syntax.Item, expr *syntax.Expression, direct, subtotalTerm bool) ([2]*syntax.Expression, bool) {
	var actuals [2]*syntax.Expression
	call := expr.Call
	if call == nil || !call.ArgumentsKnown || len(call.Arguments) != len(actuals) ||
		expr.Operator != (syntax.Atom{}) || expr.Qualifier != (syntax.Atom{}) || expr.Member != (syntax.Atom{}) ||
		expr.Left != nil || expr.Right != nil ||
		!reflect.DeepEqual(*call, syntax.Item{Kind: syntax.SimpleValueCall, Span: expr.Site.Span, Name: call.Name,
			ArgumentsKnown: true, Arguments: call.Arguments}) {
		return actuals, false
	}
	if direct && expr.ArrayIndices != nil || !direct && len(expr.ArrayIndices) != len(actuals) {
		return actuals, false
	}
	definition, _ := intrinsic.ByID(intrinsic.RoundDoubleTwoPlaces)
	if !strings.EqualFold(call.Name.Text, definition.Name) || strings.EqualFold(proc.Name.Text, call.Name.Text) {
		return actuals, false
	}
	for _, formal := range proc.Parameters {
		if strings.EqualFold(formal.Name.Text, call.Name.Text) {
			return actuals, false
		}
	}
	if mixedVariantFormals(proc) {
		for _, item := range proc.Body {
			if item.Kind != syntax.Local {
				break
			}
			if strings.EqualFold(item.Name.Text, call.Name.Text) {
				return actuals, false
			}
		}
	}
	src := proc.Span.Source()
	lo, hi := expr.Site.Span.Bounds()
	first, second := call.Arguments[0], call.Arguments[1]
	if !longLocalToken(src, expr.Site, lo, hi) || !longLocalToken(src, call.Name, lo, hi) ||
		!longLocalToken(src, first.Value, lo, hi) || !longLocalToken(src, second.Value, lo, hi) ||
		first.Label != (syntax.Atom{}) || first.Omitted != (syntax.Atom{}) ||
		second != (syntax.Argument{Value: second.Value}) || second.Value.Text != "2" {
		return actuals, false
	}
	nameStart, nameEnd := call.Name.Span.Bounds()
	firstStart, firstEnd := first.Value.Span.Bounds()
	secondStart, secondEnd := second.Value.Span.Bounds()
	text := src.Text()
	if nameStart != lo || nameEnd >= firstStart || firstEnd >= secondStart || secondEnd >= hi ||
		strings.TrimSpace(text[nameEnd:firstStart]) != "(" || strings.TrimSpace(text[firstEnd:secondStart]) != "," ||
		strings.TrimSpace(text[secondEnd:hi]) != ")" || text[hi-1] != ')' {
		return actuals, false
	}
	operand := first.Expression
	switch {
	case first.Group != nil:
		if first.Group.Site != first.Value || first.Group.Kind != syntax.GroupExpression {
			return actuals, false
		}
		// Whole-RHS calls try argument normalization without expressions first.
		// That mode represents a grouped bare name as Group alone. The
		// expression mode stores the same Group in both fields.
		groupOnly := direct && roundGroupEndsInName(proc, first.Group)
		if groupOnly && operand != nil || !groupOnly && operand != first.Group {
			return actuals, false
		}
		operand = first.Group
	case operand != nil:
		if operand.Site != first.Value ||
			(operand.Kind != syntax.BinaryExpression && !(subtotalTerm && operand.Kind == syntax.FunctionCallExpression)) {
			return actuals, false
		}
	default:
		if !syntax.IsPlainIdentifier(first.Value.Text) {
			return actuals, false
		}
		operand = &syntax.Expression{Kind: syntax.NameExpression, Site: first.Value}
	}
	return [2]*syntax.Expression{operand, {Kind: syntax.NumberExpression, Site: second.Value}}, true
}

// Follow only progressively smaller parenthesis spans, even for damaged raw syntax.
func roundGroupEndsInName(proc syntax.Item, group *syntax.Expression) bool {
	src := proc.Span.Source()
	start, end := group.Site.Span.Bounds()
	for group != nil && longLocalToken(src, group.Site, start, end) {
		if group.Kind != syntax.GroupExpression {
			return group.Kind == syntax.NameExpression
		}
		if !validDoubleRawOperand(group) {
			return false
		}
		lo, hi := group.Site.Span.Bounds()
		start, end, group = lo+1, hi-1, group.Left
	}
	return false
}

func (s doubleSourceScope) roundType(r *syntax.Expression, c *checkedExpression, v *boundValue, direct bool) string {
	if c.left != nil || c.right != nil || c.declaration != (syntax.Atom{}) || c.typ != "Double" ||
		c.intrinsic != intrinsic.RoundDoubleTwoPlaces || len(c.arguments) != 2 ||
		v != nil && (v.declaration != (boundID{}) || v.typ != "Double" || v.intrinsic != intrinsic.RoundDoubleTwoPlaces || len(v.arguments) != 2) {
		return ""
	}
	actuals, ok := roundActuals(s.procedure, r, direct, false)
	if !ok {
		return ""
	}
	for i, want := range [...]string{"Double", "Integer"} {
		var bound *boundValue
		if v != nil {
			bound = &v.arguments[i]
		}
		start, end := actuals[i].Site.Span.Bounds()
		if s.expressionType(actuals[i], c.arguments[i], bound, start, end, false, false) != want {
			return ""
		}
		// The parser also projects expression-position calls into candidate
		// subscripts. Check that independent view against the typed operand.
		if !direct && s.expressionType(r.ArrayIndices[i], c.arguments[i], nil, start, end, false, false) != want {
			return ""
		}
	}
	return "Double"
}
