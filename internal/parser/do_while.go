package parser

import (
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// normalizeDoWhile accepts only the multiline, precondition Do While/Until forms.
// Other Do forms remain one opaque region until their control-flow contracts
// are implemented independently.
func normalizeDoWhile(n *sitter.Node, s source.Snapshot, constants map[string]bool) syntax.Item {
	out := syntax.Item{Span: atom(n, s).Span, Grammar: "unverified-do-statement"}
	var conditionNode, body *sitter.Node
	for _, child := range named(n) {
		switch child.Kind() {
		case "do_condition":
			if conditionNode != nil {
				return out
			}
			conditionNode = child
		case "block":
			if body != nil {
				return out
			}
			body = child
		default:
			return out
		}
	}
	if conditionNode == nil || body != nil && body.Kind() != "block" || n.HasError() || n.IsMissing() || body != nil && body.HasError() || !physicalLineStart(n, s) || !physicalLineEnd(n, s) {
		return out
	}
	for i := range n.ChildCount() {
		if n.Child(i).Kind() == "line_continuation" {
			return out
		}
	}
	condition := conditionNode.ChildByFieldName("condition")
	if condition == nil || body != nil && conditionNode.EndByte() >= body.StartByte() {
		return out
	}

	header := s.Text()[n.StartByte():condition.StartByte()]
	switch {
	case keywordPrefix(header, "Do While"):
		out.Kind, out.Grammar = syntax.DoWhile, "do-while"
	case keywordPrefix(header, "Do Until"):
		out.Kind, out.Grammar = syntax.DoUntil, "do-until"
	default:
		return out
	}
	out.Condition = normalizeComparison(condition, s)
	if out.Condition == nil {
		out.Condition = normalizeBooleanExpression(condition, s)
	}
	if out.Condition == nil {
		out.Condition = &syntax.Expression{Site: atom(condition, s)}
	}
	if body != nil {
		out.Body = normalizeListIn(body, s, false, constants)
	}
	return out
}
