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
	if variable == nil || start == nil || limit == nil || variable.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(variable, s).Text) || n.ChildByFieldName("start_line") != nil || n.ChildByFieldName("end_line") != nil || body != nil && body.Kind() != "block" || !physicalLineStart(n, s) || !syntax.LineTrivia(physicalLineTail(n, s)) {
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
	nextStart := lineStart + uint(len(text[lineStart:n.EndByte()])-len(strings.TrimLeft(text[lineStart:n.EndByte()], " \t")))
	nextEnd := nextStart + uint(len("Next"))
	if next != nil {
		children := named(next)
		if len(children) != 1 || children[0].Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(children[0], s).Text) || next.ChildCount() != 1 {
			return out
		}
		if !inlineKeyword(text[lineStart:next.StartByte()], "Next") {
			return out
		}
		nextEnd = children[0].EndByte()
	}
	if lineStart <= headerEnd || nextEnd > n.EndByte() || !syntax.LineTrivia(text[nextEnd:n.EndByte()]) ||
		(next == nil && !syntax.KeywordLineTail(text[nextStart:n.EndByte()], "Next")) {
		return out
	}
	// No hidden adjacency, continuation or colon on the header line.
	headerTail := text[headerEnd:lineStart]
	if body != nil {
		headerTail = text[headerEnd:body.StartByte()]
	}
	for line := range strings.SplitSeq(headerTail, "\n") {
		if !syntax.LineTrivia(line) {
			return out
		}
	}
	for i := range n.ChildCount() {
		c := n.Child(i)
		if c.Kind() == ":" || c.Kind() == "line_continuation" ||
			c.Kind() == "comment" && !(headerEnd <= c.StartByte() && c.EndByte() <= headerEnd+uint(len(headerTail)) || nextEnd <= c.StartByte()) {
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
	span, _ := s.Span(int(nextStart), int(nextEnd))
	out.For.NextSite = syntax.Atom{Text: text[nextStart:nextEnd], Span: span}
	if next != nil {
		out.For.NextName = atom(named(next)[0], s)
	}
	if body != nil {
		out.Body = normalizeList(body, s, constants)
	}
	return out
}
