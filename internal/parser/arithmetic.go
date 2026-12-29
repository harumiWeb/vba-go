package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Copy only exact CST shapes. No source-text expression parsing or precedence
// repair occurs here. Recovery, continuation and every other operator stay gaps.
func normalizeArithmetic(n *sitter.Node, s source.Snapshot) *syntax.Expression {
	return normalizeArithmeticMode(n, s, false)
}

func normalizeArithmeticMode(n *sitter.Node, s source.Snapshot, allowStringLiteral bool) *syntax.Expression {
	return normalizeArithmeticContext(n, s, allowStringLiteral, false)
}

func normalizeArithmeticContext(n *sitter.Node, s source.Snapshot, allowStringLiteral, runtimeString bool) *syntax.Expression {
	if n == nil || n.HasError() || n.IsMissing() {
		return nil
	}
	e := &syntax.Expression{Site: atom(n, s)}
	switch n.Kind() {
	case "number_literal":
		// This pinned grammar folds a leading minus into signed number_literal
		// leaves. Split only that CST token so existing magnitude checks apply to
		// the unsigned operand and the operator keeps its exact source span.
		if strings.HasPrefix(e.Site.Text, "-") && len(e.Site.Text) > 1 {
			start, end := e.Site.Span.Bounds()
			operatorSpan, operatorErr := s.Span(start, start+1)
			operandSpan, operandErr := s.Span(start+1, end)
			if operatorErr != nil || operandErr != nil {
				return nil
			}
			e.Kind = syntax.UnaryExpression
			e.Operator = syntax.Atom{Text: "-", Span: operatorSpan}
			e.Left = &syntax.Expression{Kind: syntax.NumberExpression, Site: syntax.Atom{Text: e.Site.Text[1:], Span: operandSpan}}
		} else {
			e.Kind = syntax.NumberExpression
		}
	case "string_literal":
		if !allowStringLiteral {
			return nil
		}
		e.Kind = syntax.StringExpression
	case "identifier":
		if !syntax.IsPlainIdentifier(e.Site.Text) {
			return nil
		}
		e.Kind = syntax.NameExpression
	case "qualified_member_expression":
		q, m, ok := normalizeQualifiedName(n, s)
		if !ok {
			return nil
		}
		e.Kind, e.Qualifier, e.Member = syntax.QualifiedNameExpression, q, m
	case "call_expression":
		call := normalizeValueCallContext(n, s, true, runtimeString)
		if call == nil || call.Kind != syntax.SimpleValueCall {
			return nil
		}
		e.Kind, e.Call = syntax.FunctionCallExpression, call
		if indices, ok := normalizeArrayIndices(n.ChildByFieldName("arguments"), s); ok {
			e.ArrayIndices = indices
		}
	case "binary_expression":
		if n.ChildCount() != 3 || len(named(n)) != 2 {
			return nil
		}
		operator := n.Child(1)
		if operator.IsNamed() || operator.IsMissing() {
			return nil
		}
		switch operator.Kind() {
		case "+", "-", "*", "&":
		default:
			return nil
		}
		e.Kind, e.Operator = syntax.BinaryExpression, atom(operator, s)
		allowStringOperands := operator.Kind() == "&"
		e.Left, e.Right = normalizeArithmeticContext(n.Child(0), s, allowStringOperands, runtimeString && allowStringOperands), normalizeArithmeticContext(n.Child(2), s, allowStringOperands, runtimeString && allowStringOperands)
		if e.Left == nil || e.Right == nil {
			return nil
		}
	case "unary_expression":
		if n.ChildCount() == 2 && len(named(n)) == 1 {
			operator, operand := n.Child(0), n.Child(1)
			if operator.Kind() != "-" || operator.IsNamed() || operator.IsMissing() || operand.IsMissing() {
				return nil
			}
			child := normalizeArithmeticMode(operand, s, allowStringLiteral)
			if child == nil {
				return nil
			}
			e.Kind, e.Operator, e.Left = syntax.UnaryExpression, atom(operator, s), child
			break
		}
		if n.ChildCount() != 1 || len(named(n)) != 1 || n.Child(0).IsMissing() {
			return nil
		}
		operand := n.Child(0)
		prefix := s.Text()[n.StartByte():operand.StartByte()]
		keyword := strings.TrimSpace(prefix)
		if !strings.EqualFold(keyword, "Not") {
			return nil
		}
		operatorOffset := strings.Index(prefix, keyword)
		operatorSpan, err := s.Span(int(n.StartByte())+operatorOffset, int(n.StartByte())+operatorOffset+len(keyword))
		if err != nil {
			return nil
		}
		operatorAtom := syntax.Atom{Text: keyword, Span: operatorSpan}
		var child *syntax.Expression
		if operand.Kind() == "boolean_literal" && !operand.HasError() {
			child = &syntax.Expression{Kind: syntax.BooleanExpression, Site: atom(operand, s)}
		} else {
			child = normalizeComparison(operand, s)
			if child == nil {
				child = normalizeArithmeticMode(operand, s, allowStringLiteral)
			}
		}
		if child == nil {
			return nil
		}
		e.Kind, e.Operator, e.Left = syntax.UnaryExpression, operatorAtom, child
	case "parenthesized_expression":
		if n.ChildCount() != 3 || len(named(n)) != 1 || n.Child(0).Kind() != "(" || n.Child(2).Kind() != ")" || n.Child(0).IsMissing() || n.Child(2).IsMissing() {
			return nil
		}
		e.Kind, e.Left = syntax.GroupExpression, normalizeArithmeticContext(n.Child(1), s, allowStringLiteral, runtimeString)
		if e.Left == nil {
			return nil
		}
	default:
		return nil
	}
	return e
}

// Candidate subscripts are only syntax. Binding decides whether this is a
// fixed-array element or a same-named Function invocation.
func normalizeArrayIndices(n *sitter.Node, s source.Snapshot) ([]*syntax.Expression, bool) {
	if n == nil || n.Kind() != "argument_list" || n.HasError() || n.IsMissing() {
		return nil, false
	}
	var result []*syntax.Expression
	for _, child := range named(n) {
		e := normalizeArithmetic(child, s)
		if e == nil {
			return nil, false
		}
		result = append(result, e)
	}
	return result, len(result) > 0
}

// Accept only the grammar's two plain identifier children and exact dot layout.
// Classification as a module variable belongs exclusively to binding.
func normalizeQualifiedName(n *sitter.Node, s source.Snapshot) (syntax.Atom, syntax.Atom, bool) {
	if n == nil || n.Kind() != "qualified_member_expression" || n.HasError() || n.IsMissing() {
		return syntax.Atom{}, syntax.Atom{}, false
	}
	receiver, member := n.ChildByFieldName("receiver"), n.ChildByFieldName("member")
	if receiver == nil || member == nil || len(named(n)) != 2 || receiver.Kind() != "identifier" || member.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(receiver, s).Text) || !syntax.IsPlainIdentifier(atom(member, s).Text) || s.Text()[receiver.EndByte():member.StartByte()] != "." {
		return syntax.Atom{}, syntax.Atom{}, false
	}
	return atom(receiver, s), atom(member, s), true
}
