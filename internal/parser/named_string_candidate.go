package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Only normalized whole-RHS assignments that failed both ordinary call modes
// can nominate a CST site. No signature, visibility or declaration lookup occurs.
func collectNamedStringCandidates(root *sitter.Node, module *syntax.Module) {
	sites := make(map[source.Span]syntax.NamedStringCandidate)
	var body func(syntax.Item, []syntax.Item)
	body = func(proc syntax.Item, items []syntax.Item) {
		for i, item := range items {
			c := item.Expression
			if item.Kind == syntax.ValueAssignment && c != nil && c.Kind == syntax.SimpleValueCall &&
				!c.ArgumentsKnown && item.Qualifier == (syntax.Atom{}) && item.Member == (syntax.Atom{}) &&
				len(item.Indices) == 0 && !item.ArrayAccessSpan.HasLocation() && syntax.IsPlainIdentifier(item.Name.Text) &&
				syntax.IsPlainIdentifier(c.Name.Text) && item.Value.Span == c.Span {
				sites[c.Span] = syntax.NamedStringCandidate{Procedure: proc.Span, Statement: item.Span,
					BodyIndex: i, Target: item.Name, Member: c.Name, Call: item.Value}
			}
			body(proc, item.Body)
			body(proc, item.Alternative)
		}
	}
	for _, proc := range module.Items {
		if proc.Kind == syntax.Function || proc.Kind == syntax.Sub {
			body(proc, proc.Body)
		}
	}
	var visit func(*sitter.Node)
	visit = func(n *sitter.Node) {
		if n.Kind() == "call_expression" {
			if candidate, ok := sites[atom(n, module.Source).Span]; ok {
				if c, ok := normalizeNamedStringCandidate(n, module.Source, candidate); ok {
					module.NamedStringCandidates = append(module.NamedStringCandidates, c)
				}
			}
		}
		for i := range n.ChildCount() {
			visit(n.Child(i))
		}
	}
	visit(root)
}

func normalizeNamedStringCandidate(n *sitter.Node, s source.Snapshot, c syntax.NamedStringCandidate) (syntax.NamedStringCandidate, bool) {
	args, callee := n.ChildByFieldName("arguments"), n.ChildByFieldName("function")
	if n.HasError() || n.IsMissing() || args == nil || callee == nil || callee.Kind() != "identifier" ||
		len(named(n)) != 2 || atom(callee, s) != c.Member || args.Kind() != "argument_list" ||
		args.HasError() || args.IsMissing() || strings.ContainsAny(c.Call.Text, "\r\n") || args.ChildCount() < 3 {
		return c, false
	}
	last := args.ChildCount() - 1
	if last%2 != 0 {
		return c, false
	}
	if args.Child(0).Kind() != "(" || args.Child(last).Kind() != ")" || args.Child(0).IsMissing() || args.Child(last).IsMissing() {
		return c, false
	}
	c.Open, c.Close = atom(args.Child(0), s), atom(args.Child(last), s)
	literals := 0
	for i := uint(1); i < last; i += 2 {
		if c.Count == len(c.Actuals) {
			return c, false
		}
		node := args.Child(i)
		if node.HasError() || node.IsMissing() {
			return c, false
		}
		a := syntax.StringCandidateActual{Site: atom(node, s)}
		value := node
		if node.Kind() == "named_argument" {
			label := node.ChildByFieldName("name")
			value = node.ChildByFieldName("value")
			if label == nil || value == nil || label.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(label, s).Text) ||
				len(named(node)) != 2 || node.ChildCount() != 3 || node.Child(1).Kind() != ":=" || node.Child(1).IsMissing() {
				return c, false
			}
			a.Label, a.Assign = atom(label, s), atom(node.Child(1), s)
		}
		switch value.Kind() {
		case "identifier":
			if !syntax.IsPlainIdentifier(atom(value, s).Text) {
				return c, false
			}
			a.Kind = syntax.NameExpression
		case "string_literal":
			if a.Label == (syntax.Atom{}) {
				return c, false
			}
			a.Kind = syntax.StringExpression
			literals++
		default:
			return c, false
		}
		a.Value = atom(value, s)
		if i+1 < last {
			separator := args.Child(i + 1)
			if separator.Kind() != "," || separator.IsMissing() {
				return c, false
			}
			a.Separator = atom(separator, s)
		} else if i+1 != last {
			return c, false
		}
		c.Actuals[c.Count] = a
		c.Count++
	}
	return c, c.Count >= 1 && literals == 1
}
