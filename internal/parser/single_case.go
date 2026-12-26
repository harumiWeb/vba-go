package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Only revisit opaque direct children after If pairing and list layout
// checks. A nested Select or a procedure with jumps stays opaque.
func normalizeProcedureCases(block *sitter.Node, items []syntax.Item, s source.Snapshot) {
	var pending map[source.Span]int
	for i, item := range items {
		switch item.Kind {
		case syntax.Label, syntax.GoTo:
			return
		case syntax.Unknown:
			if item.Grammar == "select_statement" {
				if pending == nil {
					pending = make(map[source.Span]int)
				}
				pending[item.Span] = i
			}
		}
	}
	if len(pending) == 0 {
		return
	}
	for i := range block.ChildCount() {
		n := block.Child(i)
		if n.Kind() != "select_statement" {
			continue
		}
		if index, ok := pending[atom(n, s).Span]; ok {
			if item, valid := normalizeSingleCase(n, s); valid {
				items[index] = item
			}
		}
	}
}

func caseChildren(n *sitter.Node, kinds ...string) bool {
	if n == nil || n.HasError() || n.IsMissing() || int(n.ChildCount()) != len(kinds) {
		return false
	}
	cursor := n.StartByte()
	for i, kind := range kinds {
		c := n.Child(uint(i))
		if c.Kind() != kind || c.IsMissing() || c.HasError() || c.StartByte() < cursor ||
			c.EndByte() <= c.StartByte() || c.EndByte() > n.EndByte() {
			return false
		}
		cursor = c.EndByte()
	}
	return true
}

func caseBlank(text string) bool {
	return strings.Trim(text, " \t") == ""
}

// The grammar owns the newline. Allow CR only immediately before LF.
func caseEOS(s source.Snapshot, previous uint, newline *sitter.Node, next uint) bool {
	if newline.Kind() != "newline" || !caseChildren(newline) ||
		previous > newline.StartByte() || newline.EndByte() > next {
		return false
	}
	text := s.Text()
	eol := strings.TrimLeft(text[previous:newline.EndByte()], " \t")
	return (eol == "\n" || eol == "\r\n") && caseBlank(text[newline.EndByte():next])
}

func caseAtom(s source.Snapshot, start, end uint) syntax.Atom {
	span, _ := s.Span(int(start), int(end))
	return syntax.Atom{Text: s.Text()[start:end], Span: span}
}

func normalizeSingleCase(n *sitter.Node, s source.Snapshot) (syntax.Item, bool) {
	if !caseChildren(n, "identifier", "newline", "case_clause", "case_clause", "newline") ||
		!physicalLineStart(n, s) || !physicalLineEnd(n, s) {
		return syntax.Item{}, false
	}
	text := s.Text()
	selector, first, last := n.Child(0), n.Child(2), n.Child(3)
	prefix := text[n.StartByte():selector.StartByte()]
	if !caseChildren(selector) || !syntax.IsPlainIdentifier(atom(selector, s).Text) ||
		!inlineKeyword(prefix, "Select Case") || strings.TrimRight(prefix, " \t") == prefix ||
		!caseEOS(s, selector.EndByte(), n.Child(1), first.StartByte()) ||
		!caseChildren(first, "case_expression", "newline", "block") ||
		!caseChildren(last, "newline", "block") || !physicalLineStart(last, s) {
		return syntax.Item{}, false
	}
	expr, yes, no := first.Child(0), first.Child(2), last.Child(1)
	if !caseChildren(expr, "string_literal") || !caseChildren(expr.Child(0)) ||
		atom(expr, s) != atom(expr.Child(0), s) || strings.ContainsAny(atom(expr, s).Text, "\r\n\u2028\u2029") ||
		!keywordPrefix(text[first.StartByte():expr.StartByte()], "Case") ||
		!inlineKeyword(text[first.StartByte():expr.StartByte()], "Case") ||
		!caseEOS(s, expr.EndByte(), first.Child(1), yes.StartByte()) ||
		yes.EndByte() != first.EndByte() || !caseBlank(text[first.EndByte():last.StartByte()]) ||
		no.EndByte() != last.EndByte() {
		return syntax.Item{}, false
	}
	// Both clauses have the same kind. Neither Else nor End Select is
	// exposed as a token, so inspect only their exact hidden CST ranges.
	elseEnd := last.StartByte() + uint(len(strings.TrimRight(text[last.StartByte():last.Child(0).StartByte()], " \t\r")))
	endStart := n.EndByte() - uint(len(strings.TrimLeft(text[n.Child(4).EndByte():n.EndByte()], " \t")))
	otherwise, end := caseAtom(s, last.StartByte(), elseEnd), caseAtom(s, endStart, n.EndByte())
	if !inlineKeyword(otherwise.Text, "Case Else") || !caseEOS(s, elseEnd, last.Child(0), no.StartByte()) ||
		!inlineKeyword(end.Text, "End Select") || !caseEOS(s, last.EndByte(), n.Child(4), endStart) {
		return syntax.Item{}, false
	}
	item := syntax.Item{
		Kind: syntax.SingleCase, Grammar: n.Kind(), Span: atom(n, s).Span,
		Case: &syntax.StringCase{
			Selector: atom(selector, s), Header: caseAtom(s, first.StartByte(), expr.EndByte()), Literal: atom(expr.Child(0), s),
		},
		Body: caseAssignments(yes, s, true), Alternative: caseAssignments(no, s, false),
		Else: otherwise, End: end,
	}
	return item, !syntax.UnverifiedScope(item)
}

// The first block owns its final EOS. The Select owns the final Else EOS.
// No filtering of anonymous children, comments or extra statements.
func caseAssignments(block *sitter.Node, s source.Snapshot, finalEOS bool) []syntax.Item {
	count := block.ChildCount()
	if count == 0 || (count%2 == 0) != finalEOS {
		return nil
	}
	var items []syntax.Item
	for i := uint(0); i < count; i += 2 {
		stmt := block.Child(i)
		if stmt.Kind() != "assignment_statement" && stmt.Kind() != "let_statement" ||
			stmt.ChildCount() != 3 || !caseChildren(stmt, "identifier", "=", stmt.Child(2).Kind()) ||
			!physicalLineStart(stmt, s) || strings.ContainsAny(atom(stmt, s).Text, "\r\n\u2028\u2029") {
			return nil
		}
		left, eq, rhs := stmt.Child(0), stmt.Child(1), stmt.Child(2)
		prefix := s.Text()[stmt.StartByte():left.StartByte()]
		if (prefix != "" && !inlineKeyword(prefix, "Let")) ||
			!caseBlank(s.Text()[left.EndByte():eq.StartByte()]) || !caseBlank(s.Text()[eq.EndByte():rhs.StartByte()]) ||
			rhs.EndByte() != stmt.EndByte() || !caseOperand(rhs) {
			return nil
		}
		item := normalize(stmt, s, false, nil)
		if !syntax.StructuredBodyStatement(item, syntax.SingleCase) || item.Name != atom(left, s) || item.Value != atom(rhs, s) {
			return nil
		}
		items = append(items, item)
		next := block.EndByte()
		if i+2 < count {
			next = block.Child(i + 2).StartByte()
		}
		if i+1 < count {
			if !caseEOS(s, stmt.EndByte(), block.Child(i+1), next) {
				return nil
			}
		} else if stmt.EndByte() != next {
			return nil
		}
	}
	return items
}

// Arithmetic normalization still owns the expression grammar. Exclude
// calls, comparisons and continuation even when hidden under grouping.
func caseOperand(n *sitter.Node) bool {
	switch n.Kind() {
	case "call_expression", "comparison_expression", "line_continuation", "comment", "newline", ":":
		return false
	}
	for i := range n.ChildCount() {
		if !caseOperand(n.Child(i)) {
			return false
		}
	}
	return !n.HasError() && !n.IsMissing()
}
