package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// missingLetExpressions copies a deliberately narrow syntactic fact, separately
// from normalization and recovery. MS-VBAL 5.4.3.8 requires an expression after
// '=' with or without Let. A real simple left token and a real line ending
// inside an independently bounded, flat Sub establish that absence here.
// This never makes recovered syntax known or relaxes any binder/IR gate.
func missingLetExpressions(root *sitter.Node, s source.Snapshot) []source.Span {
	if !root.HasError() {
		return nil
	}
	var sites []source.Span
	for _, n := range named(root) {
		if !n.HasError() {
			item := normalize(n, s, true, nil)
			if item.Kind != syntax.Explicit && item.Kind != syntax.Sub && item.Kind != syntax.Function && item.Kind != syntax.ModuleVariable {
				return nil
			}
			continue
		}
		if n.Kind() != "sub_declaration" || !missingLetSub(n, s) {
			return nil
		}
		body := n.ChildByFieldName("body")
		for i := range body.ChildCount() {
			c := body.Child(i)
			if c.Kind() == "newline" || c.Kind() == "comment" {
				continue
			}
			if site, ok := missingLetLine(c, s); ok {
				sites = append(sites, site)
			} else if c.HasError() || normalize(c, s, false, nil).Kind == syntax.Unknown {
				return nil
			}
		}
	}
	if len(sites) == 0 {
		return nil
	}
	// Every recovery must be exactly one of the established RHS insertions.
	// Any directive/continuation or other recovery can change lexical extent
	// or ownership; preserve the old pending outcome for the entire module.
	missing := 0
	pending := []*sitter.Node{root}
	for len(pending) > 0 {
		n := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if n.IsError() || n.Kind() == "line_continuation" || strings.Contains(n.Kind(), "preprocessor") || strings.HasPrefix(n.Kind(), "conditional_") {
			return nil
		}
		if n.Kind() == "newline" && atom(n, s).Text != "\n" && atom(n, s).Text != "\r\n" {
			return nil
		}
		if n.IsMissing() {
			if n.Kind() != "identifier" {
				return nil
			}
			found := false
			for _, site := range sites {
				a, b := site.Bounds()
				if a == int(n.StartByte()) && b == int(n.EndByte()) {
					found = true
				}
			}
			if !found {
				return nil
			}
			missing++
		}
		for i := range n.ChildCount() {
			pending = append(pending, n.Child(i))
		}
	}
	if missing != len(sites) || strings.ContainsAny(s.Text(), "\u2028\u2029\x19") {
		return nil
	}
	return sites
}

func missingLetSub(n *sitter.Node, s source.Snapshot) bool {
	name, parameters := n.ChildByFieldName("name"), n.ChildByFieldName("parameters")
	body, end := n.ChildByFieldName("body"), n.ChildByFieldName("end")
	if name == nil || parameters == nil || body == nil || end == nil {
		return false
	}
	if name.HasError() || parameters.HasError() || end.HasError() || !syntax.IsPlainIdentifier(atom(name, s).Text) || atom(parameters, s).Text != "()" {
		return false
	}
	if !inlineKeyword(atom(end, s).Text, "End Sub") || !physicalLineStart(n, s) || !physicalLineStart(end, s) || !physicalLineEnd(end, s) {
		return false
	}
	header := s.Text()[n.StartByte():name.StartByte()]
	if strings.ContainsAny(header, "\r\n") || !keywordPrefix(header, "Sub") && !keywordPrefix(header, "Public Sub") && !keywordPrefix(header, "Private Sub") {
		return false
	}
	if strings.Trim(s.Text()[name.EndByte():parameters.StartByte()], " \t") != "" {
		return false
	}
	headerEnd := s.Text()[parameters.EndByte():body.StartByte()]
	if !strings.Contains(headerEnd, "\n") || strings.Trim(headerEnd, " \t\r\n") != "" {
		return false
	}
	for _, c := range named(n) {
		switch c.Kind() {
		case "identifier", "parameter_list", "block", "end_sub_statement", "visibility":
		default:
			return false
		}
	}
	return true
}

func missingLetLine(n *sitter.Node, s source.Snapshot) (source.Span, bool) {
	if n.Kind() != "let_statement" && n.Kind() != "assignment_statement" || n.IsMissing() || n.ChildCount() != 3 || !physicalLineStart(n, s) || strings.ContainsAny(atom(n, s).Text, "\r\n") {
		return source.Span{}, false
	}
	left, right, equal := n.ChildByFieldName("left"), n.ChildByFieldName("right"), n.Child(1)
	if left == nil || right == nil || left.Kind() != "identifier" || left.HasError() || !syntax.IsPlainIdentifier(atom(left, s).Text) {
		return source.Span{}, false
	}
	if !right.IsMissing() || right.Kind() != "identifier" || right.StartByte() != right.EndByte() || right.StartByte() != n.EndByte() {
		return source.Span{}, false
	}
	if equal.Kind() != "=" || equal.IsMissing() || atom(equal, s).Text != "=" {
		return source.Span{}, false
	}
	// Explicit Let has a hidden keyword marker. Without it, the real left
	// token must start this entire independently bounded assignment statement;
	// a comparison or recovered fragment inside another construct is no proof.
	if n.Kind() == "let_statement" {
		if !keywordPrefix(s.Text()[n.StartByte():left.StartByte()], "Let") {
			return source.Span{}, false
		}
	} else if n.StartByte() != left.StartByte() {
		return source.Span{}, false
	}
	if strings.Trim(s.Text()[left.EndByte():equal.StartByte()], " \t") != "" || strings.Trim(s.Text()[equal.EndByte():n.EndByte()], " \t") != "" {
		return source.Span{}, false
	}
	tail := s.Text()[n.EndByte():]
	i := strings.IndexByte(tail, '\n')
	if i < 0 || strings.Trim(strings.TrimSuffix(tail[:i], "\r"), " \t") != "" {
		return source.Span{}, false
	}
	return atom(right, s).Span, true
}
