package parser

import (
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// The pinned grammar exposes If/Else/End If as sibling CST fragments. Pair
// those node kinds here, never by scanning source keywords in the binder.
// An unbalanced or unsupported chain is one unknown region, not flat operations.
func normalizeBlockIf(nodes []*sitter.Node, first int, s source.Snapshot, constants map[string]bool) (syntax.Item, int) {
	depth, alternative, last := 0, -1, -1
	elseIfs := make([]int, 0, 2)
	known := true
	sawElse := false
	for i := first; i < len(nodes); i++ {
		n := nodes[i]
		switch n.Kind() {
		case "if_statement":
			depth++
			if depth > 1 {
				known = false // Nested control is a single hole in this slice.
			}
		case "else_fragment":
			if depth == 1 {
				if sawElse {
					known = false
				}
				alternative = i
				sawElse = true
			}
		case "elseif_fragment":
			if depth == 1 {
				if sawElse {
					known = false
				}
				elseIfs = append(elseIfs, i)
			}
		case "end_if_fragment":
			if depth == 0 {
				known = false
				continue
			}
			depth--
			if depth == 0 {
				last = i
			}
		}
		if last >= 0 {
			break
		}
	}
	if last < 0 {
		last, known = len(nodes)-1, false
	}
	span, _ := s.Span(int(nodes[first].StartByte()), int(nodes[last].EndByte()))
	out := syntax.Item{Span: span, Grammar: "unverified-block-if"}
	header, end := nodes[first], nodes[last]
	condition := header.ChildByFieldName("condition")
	if !known || condition == nil || header.HasError() || end.HasError() || len(named(header)) != 1 || len(named(end)) != 0 || !physicalLineStart(header, s) || !syntax.LineTrivia(physicalLineTail(header, s)) || !physicalLineStart(end, s) || !physicalLineEnd(end, s) || !keywordPrefix(s.Text()[header.StartByte():condition.StartByte()], "If") || !syntax.KeywordLineTail(s.Text()[condition.EndByte():header.EndByte()], "Then") || !inlineKeyword(atom(end, s).Text, "End If") {
		return out, last + 1
	}
	out.Kind, out.Grammar, out.End = syntax.BlockIf, "block-if", atom(end, s)
	out.Condition = normalizeBlockIfCondition(condition, s)
	for _, index := range elseIfs {
		fragment := nodes[index]
		fragmentCondition := fragment.ChildByFieldName("condition")
		if fragment.HasError() || fragmentCondition == nil || len(named(fragment)) != 1 || !physicalLineStart(fragment, s) || !physicalLineEnd(fragment, s) || !keywordPrefix(s.Text()[fragment.StartByte():fragmentCondition.StartByte()], "ElseIf") || !inlineKeyword(s.Text()[fragmentCondition.EndByte():fragment.EndByte()], "Then") {
			return syntax.Item{Span: span, Grammar: "unverified-block-if"}, last + 1
		}
	}
	bodyEnd := last
	if alternative >= 0 {
		a := nodes[alternative]
		if a.HasError() || len(named(a)) != 0 || !physicalLineStart(a, s) || !physicalLineEnd(a, s) || !inlineKeyword(atom(a, s).Text, "Else") {
			return syntax.Item{Span: span, Grammar: "unverified-block-if"}, last + 1
		}
		out.Else, bodyEnd = atom(a, s), alternative
	}
	if len(elseIfs) == 0 {
		out.Body = normalizeNodes(nodes[first+1:bodyEnd], s, false, constants)
		if alternative >= 0 {
			out.Alternative = normalizeNodes(nodes[alternative+1:last], s, false, constants)
		}
		return out, last + 1
	}

	firstBoundary := elseIfs[0]
	out.Body = normalizeNodes(nodes[first+1:firstBoundary], s, false, constants)
	var next []syntax.Item
	for i := len(elseIfs) - 1; i >= 0; i-- {
		index := elseIfs[i]
		boundary := last
		if i+1 < len(elseIfs) {
			boundary = elseIfs[i+1]
		} else if alternative >= 0 {
			boundary = alternative
		}
		fragment := nodes[index]
		condition := fragment.ChildByFieldName("condition")
		clauseSpan, _ := s.Span(int(fragment.StartByte()), int(nodes[boundary].StartByte()))
		clause := syntax.Item{
			Kind:      syntax.BlockIf,
			Span:      clauseSpan,
			Grammar:   "elseif-block-if",
			Condition: normalizeBlockIfCondition(condition, s),
			Body:      normalizeNodes(nodes[index+1:boundary], s, false, constants),
			ElseIf:    true,
		}
		if len(next) != 0 {
			clause.Alternative = next
		} else if alternative >= 0 {
			clause.Alternative = normalizeNodes(nodes[alternative+1:last], s, false, constants)
		}
		next = []syntax.Item{clause}
	}
	out.Alternative = next
	return out, last + 1
}

func normalizeBlockIfCondition(condition *sitter.Node, s source.Snapshot) *syntax.Expression {
	expression := &syntax.Expression{Site: atom(condition, s)}
	// Keep condition parentheses and Not even without a binary operator.
	// Binding determines whether the enclosed value is Boolean.
	if candidate := normalizeBooleanExpression(condition, s); candidate != nil {
		expression = candidate
	} else if candidate := normalizeArithmetic(condition, s); candidate != nil {
		expression = candidate
	}
	switch condition.Kind() {
	case "boolean_literal":
		expression.Kind = syntax.BooleanExpression
	case "number_literal":
		expression.Kind = syntax.NumberExpression
	case "string_literal":
		expression.Kind = syntax.StringExpression
	case "identifier":
		if syntax.IsPlainIdentifier(expression.Site.Text) {
			expression.Kind = syntax.NameExpression
		}
	case "qualified_member_expression":
		if candidate := normalizeArithmetic(condition, s); candidate != nil {
			expression = candidate
		}
	case "call_expression":
		if call := normalizeValueCallWithArguments(condition, s, true); call != nil && call.Kind == syntax.SimpleValueCall {
			expression = &syntax.Expression{Kind: syntax.FunctionCallExpression, Site: atom(condition, s), Call: call}
		}
	}
	return expression
}
