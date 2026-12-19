package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Copy the pinned grammar's comparison nodes, including condition parentheses.
// Operand syntax is restricted to the existing arithmetic slice. No value
// evaluation or general source-text expression parsing occurs here.
func normalizeComparison(n *sitter.Node, s source.Snapshot) *syntax.Expression {
	if n == nil || n.HasError() || n.IsMissing() {
		return nil
	}
	e := &syntax.Expression{Site: atom(n, s)}
	switch n.Kind() {
	case "parenthesized_expression", "parenthesized_condition_expression":
		if n.ChildCount() != 3 || len(named(n)) != 1 || n.Child(0).Kind() != "(" || n.Child(2).Kind() != ")" || n.Child(0).IsMissing() || n.Child(2).IsMissing() {
			return nil
		}
		e.Kind, e.Left = syntax.GroupExpression, normalizeComparison(n.Child(1), s)
		if e.Left == nil {
			return nil
		}
	case "comparison_expression":
		left, right, operator := n.ChildByFieldName("left"), n.ChildByFieldName("right"), n.ChildByFieldName("operator")
		if left == nil || right == nil || operator == nil || n.ChildCount() != 3 || len(named(n)) != 3 || operator.Kind() != "comparison_operator" || operator.ChildCount() != 1 || operator.Child(0).IsMissing() {
			return nil
		}
		switch operator.Child(0).Kind() {
		case "=", "<>", "<", ">", "<=", ">=":
		default:
			return nil
		}
		e.Kind, e.Operator = syntax.ComparisonExpression, atom(operator, s)
		e.Left, e.Right = normalizeComparisonOperand(left, s), normalizeComparisonOperand(right, s)
		if e.Left == nil || e.Right == nil {
			return nil
		}
	default:
		return nil
	}
	return e
}

// normalizeBooleanExpression copies the existing grammar tree for the limited
// Boolean slice. The pinned grammar hides logical operator tokens; exact token
// text is recovered only from the gap between the parsed left and right nodes.
func normalizeBooleanExpression(n *sitter.Node, s source.Snapshot) *syntax.Expression {
	if n == nil || n.HasError() || n.IsMissing() {
		return nil
	}
	if comparison := normalizeComparison(n, s); comparison != nil {
		return comparison
	}
	switch n.Kind() {
	case "binary_expression", "condition_binary_expression", "logical_value_expression":
		children := named(n)
		if len(children) != 2 || (n.ChildCount() != 2 && n.ChildCount() != 3) {
			return nil
		}
		var operator syntax.Atom
		if n.ChildCount() == 3 {
			op := n.Child(1)
			if op.IsNamed() || op.IsMissing() {
				return nil
			}
			operator = atom(op, s)
		} else {
			gap := s.Text()[children[0].EndByte():children[1].StartByte()]
			trimmed := strings.Trim(gap, " \t")
			if !strings.EqualFold(trimmed, "And") && !strings.EqualFold(trimmed, "Or") {
				return nil
			}
			leading := len(gap) - len(strings.TrimLeft(gap, " \t"))
			span, err := s.Span(int(children[0].EndByte())+leading, int(children[0].EndByte())+leading+len(trimmed))
			if err != nil {
				return nil
			}
			operator = syntax.Atom{Text: trimmed, Span: span}
		}
		if !strings.EqualFold(operator.Text, "And") && !strings.EqualFold(operator.Text, "Or") {
			return nil
		}
		left, right := normalizeBooleanExpression(children[0], s), normalizeBooleanExpression(children[1], s)
		if left == nil || right == nil {
			return nil
		}
		return &syntax.Expression{Kind: syntax.BinaryExpression, Site: atom(n, s), Operator: operator, Left: left, Right: right}
	case "unary_expression":
		if n.ChildCount() != 1 || len(named(n)) != 1 || n.Child(0).IsMissing() || !strings.EqualFold(strings.TrimSpace(s.Text()[n.StartByte():n.Child(0).StartByte()]), "Not") {
			return nil
		}
		child := normalizeBooleanExpression(n.Child(0), s)
		if child == nil {
			return nil
		}
		prefix := s.Text()[n.StartByte():n.Child(0).StartByte()]
		keyword := strings.TrimSpace(prefix)
		start := strings.Index(prefix, keyword)
		span, err := s.Span(int(n.StartByte())+start, int(n.StartByte())+start+len(keyword))
		if err != nil {
			return nil
		}
		return &syntax.Expression{Kind: syntax.UnaryExpression, Site: atom(n, s), Operator: syntax.Atom{Text: keyword, Span: span}, Left: child}
	case "parenthesized_expression", "parenthesized_condition_expression":
		if n.ChildCount() != 3 || len(named(n)) != 1 || n.Child(0).Kind() != "(" || n.Child(2).Kind() != ")" || n.Child(0).IsMissing() || n.Child(2).IsMissing() {
			return nil
		}
		child := normalizeBooleanExpression(n.Child(1), s)
		if child == nil {
			return nil
		}
		return &syntax.Expression{Kind: syntax.GroupExpression, Site: atom(n, s), Left: child}
	case "boolean_literal":
		return &syntax.Expression{Kind: syntax.BooleanExpression, Site: atom(n, s)}
	case "null_literal":
		return &syntax.Expression{Kind: syntax.NullExpression, Site: atom(n, s)}
	default:
		return normalizeArithmetic(n, s)
	}
}

func hasBooleanBinary(e *syntax.Expression) bool {
	if e == nil {
		return false
	}
	if e.Kind == syntax.BinaryExpression && (strings.EqualFold(e.Operator.Text, "And") || strings.EqualFold(e.Operator.Text, "Or")) {
		return true
	}
	return hasBooleanBinary(e.Left) || hasBooleanBinary(e.Right)
}

func normalizeComparisonOperand(node *sitter.Node, s source.Snapshot) *syntax.Expression {
	if node != nil && node.Kind() == "string_literal" && !node.HasError() && !node.IsMissing() {
		return &syntax.Expression{Kind: syntax.StringExpression, Site: atom(node, s)}
	}
	if node == nil || node.Kind() == "boolean_literal" {
		return nil
	}
	return normalizeArithmetic(node, s)
}
