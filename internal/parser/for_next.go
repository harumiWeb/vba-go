package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// The pinned grammar owns pairing. Accept only the ordinary multiline block
// tail; shared/multiple Next and ambiguous forms remain outside this syntax.
func normalizeFor(n *sitter.Node, s source.Snapshot, constants map[string]bool) syntax.Item {
	out := syntax.Item{Span: atom(n, s).Span, Grammar: "unverified-for-next"}
	variable, start, limit := n.ChildByFieldName("variable"), n.ChildByFieldName("start"), n.ChildByFieldName("end")
	step, body, next := n.ChildByFieldName("step"), n.ChildByFieldName("body"), n.ChildByFieldName("next_variables")
	if variable == nil || start == nil || limit == nil || variable.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(variable, s).Text) || n.ChildByFieldName("start_line") != nil || n.ChildByFieldName("end_line") != nil || body != nil && body.Kind() != "block" || !physicalLineStart(n, s) || !physicalLineEnd(n, s) {
		return out
	}
	text := s.Text()
	if !keywordPrefix(text[n.StartByte():variable.StartByte()], "For") || strings.Trim(text[variable.EndByte():start.StartByte()], " \t") != "=" || !inlineKeyword(text[start.EndByte():limit.StartByte()], "To") {
		return out
	}
	headerEnd := limit.EndByte()
	if step != nil {
		if !inlineKeyword(text[limit.EndByte():step.StartByte()], "Step") {
			return out
		}
		headerEnd = step.EndByte()
	}
	// Next is a hidden regex token. Decode only the exact final CST line.
	lineStart := uint(strings.LastIndexByte(text[:n.EndByte()], '\n') + 1)
	end := n.EndByte()
	if next != nil {
		children := named(next)
		if len(children) != 1 || children[0].Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(children[0], s).Text) || next.ChildCount() != 1 {
			return out
		}
		end = next.StartByte()
	}
	if lineStart <= headerEnd || !inlineKeyword(text[lineStart:end], "Next") || !strings.Contains(text[headerEnd:lineStart], "\n") {
		return out
	}
	// No hidden adjacency, continuation or colon on the header line.
	headerTail := text[headerEnd:lineStart]
	if body != nil {
		headerTail = text[headerEnd:body.StartByte()]
	}
	if strings.Trim(headerTail, " \t\r\n") != "" {
		return out
	}
	for i := range n.ChildCount() {
		c := n.Child(i)
		if c.Kind() == ":" || c.Kind() == "line_continuation" || c.Kind() == "comment" {
			return out
		}
	}
	out.Kind, out.Name, out.Grammar = syntax.ForNext, atom(variable, s), "for-next"
	out.For = &syntax.ForClause{}
	copyExpression := func(n *sitter.Node) *syntax.Expression {
		if e := normalizeArithmetic(n, s); e != nil {
			return e
		}
		return &syntax.Expression{Site: atom(n, s)} // Unknown conversion remains located.
	}
	out.For.Start, out.For.Limit = copyExpression(start), copyExpression(limit)
	if step != nil {
		out.For.Step = copyExpression(step)
	}
	nextStart := lineStart + uint(len(text[lineStart:end])-len(strings.TrimLeft(text[lineStart:end], " \t")))
	span, _ := s.Span(int(nextStart), int(n.EndByte()))
	out.For.NextSite = syntax.Atom{Text: text[nextStart:n.EndByte()], Span: span}
	if next != nil {
		out.For.NextName = atom(named(next)[0], s)
	}
	if body != nil {
		out.Body = normalizeList(body, s, constants)
	}
	return out
}
