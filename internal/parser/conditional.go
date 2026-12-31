package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// normalizeConditional selects only complete, independently bounded CST lists.
// This is not a general preprocessor: the pinned grammar parses both branches
// before this point. Unknown excluded syntax and recovery therefore stay visible.
// No source is rewritten and every selected atom retains the original snapshot.
func normalizeConditional(n *sitter.Node, s source.Snapshot, moduleLevel bool, constants map[string]bool) ([]syntax.Item, bool) {
	if n.HasError() || n.IsMissing() || !physicalLineStart(n, s) || !physicalLineEnd(n, s) {
		return nil, false
	}
	condition := n.ChildByFieldName("condition")
	if condition == nil || !keywordPrefix(s.Text()[n.StartByte():condition.StartByte()], "#If") {
		return nil, false
	}
	truth, known := conditionalBoolean(condition, s, constants)
	if !known {
		return nil, false
	}
	// Hidden keyword tokens are decoded only inside this exact CST node.
	// Require one physical header line; comments/continuations in directives
	// remain outside this initial shape instead of being textually stripped.
	if n.ChildCount() < 2 || n.Child(1).Kind() != "newline" || !inlineKeyword(s.Text()[condition.EndByte():n.Child(1).StartByte()], "Then") {
		return nil, false
	}
	body := n.ChildByFieldName("body")
	var alternative *sitter.Node
	last := n.Child(1).EndByte()
	for i := uint(2); i < n.ChildCount(); i++ {
		c := n.Child(i)
		switch c.Kind() {
		case "preprocessor_block":
			if body == nil || c.StartByte() != body.StartByte() || alternative != nil {
				return nil, false
			}
		case "preprocessor_else":
			if alternative != nil || c.HasError() || c.ChildCount() < 1 || c.Child(0).Kind() != "newline" || !physicalLineStart(c, s) || !inlineKeyword(s.Text()[c.StartByte():c.Child(0).StartByte()], "#Else") {
				return nil, false
			}
			alternative = c
			for j := uint(1); j < c.ChildCount(); j++ {
				if c.Child(j).Kind() != "preprocessor_block" {
					return nil, false
				}
			}
		default:
			return nil, false
		}
		last = c.EndByte()
	}
	// The body block normally owns its final newline. Empty branches end at
	// their directive newline. No shared procedure header or tail is inferred.
	tail := s.Text()[last:n.EndByte()]
	endStart := int(n.EndByte()) - len(strings.TrimLeft(tail, " \t"))
	if !inlineKeyword(tail, "#End If") || !lineStartAt(endStart, s) {
		return nil, false
	}
	// Conditions/#Const in excluded branches still have preprocessing duties.
	// Reject nesting before recursively normalizing any branch contents.
	if containsDirective(body) || containsDirective(alternative) {
		return nil, false
	}
	var yes, no []syntax.Item
	if body != nil {
		yes = normalizeListIn(body, s, moduleLevel, constants)
	}
	if alternative != nil {
		if b := alternative.ChildByFieldName("body"); b != nil {
			no = normalizeListIn(b, s, moduleLevel, constants)
		}
	}
	if !conditionalItemsKnown(yes, moduleLevel) || !conditionalItemsKnown(no, moduleLevel) {
		return nil, false
	}
	if truth {
		return yes, true
	}
	return no, true
}

func conditionalBoolean(n *sitter.Node, s source.Snapshot, constants map[string]bool) (bool, bool) {
	text := atom(n, s).Text
	if n.Kind() == "boolean_literal" {
		if strings.EqualFold(text, "True") {
			return true, true
		}
		return false, strings.EqualFold(text, "False")
	}
	if n.Kind() != "identifier" || !syntax.IsPlainIdentifier(text) {
		return false, false
	}
	value, known := constants[strings.ToLower(text)]
	return value, known
}

// Scan the whole original CST, including excluded branches and definitions
// below a use. #Const is module-scoped; its unsupported evaluation can prevent
// establishing precedence even when its spelling differs from the queried name.
// Unknown directive kinds are also conservative definition candidates.
func hasConditionalDefinition(n *sitter.Node) bool {
	if strings.Contains(n.Kind(), "preprocessor") || strings.HasPrefix(n.Kind(), "conditional_") {
		switch n.Kind() {
		case "preprocessor_if", "preprocessor_block", "preprocessor_else", "preprocessor_elseif":
		default:
			return true
		}
	}
	for i := range n.NamedChildCount() {
		if hasConditionalDefinition(n.NamedChild(i)) {
			return true
		}
	}
	return false
}

func inlineKeyword(text, keyword string) bool {
	for _, r := range text {
		if r != ' ' && r != '\t' && r != '#' && !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
			return false
		}
	}
	return strings.EqualFold(strings.Join(strings.Fields(text), " "), keyword)
}

func physicalLineStart(n *sitter.Node, s source.Snapshot) bool {
	return lineStartAt(int(n.StartByte()), s)
}

func lineStartAt(offset int, s source.Snapshot) bool {
	start := strings.LastIndexByte(s.Text()[:offset], '\n') + 1
	return strings.Trim(s.Text()[start:offset], " \t") == ""
}

func physicalLineEnd(n *sitter.Node, s source.Snapshot) bool {
	return strings.Trim(physicalLineTail(n, s), " \t\r") == ""
}

func physicalLineTail(n *sitter.Node, s source.Snapshot) string {
	tail := s.Text()[n.EndByte():]
	if i := strings.IndexByte(tail, '\n'); i >= 0 {
		tail = tail[:i]
	}
	return tail
}

func containsDirective(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	if strings.Contains(n.Kind(), "preprocessor") || strings.HasPrefix(n.Kind(), "conditional_") {
		// The caller supplies a branch container, which is not itself a directive.
		if n.Kind() != "preprocessor_block" && n.Kind() != "preprocessor_else" {
			return true
		}
	}
	for i := range n.NamedChildCount() {
		if containsDirective(n.NamedChild(i)) {
			return true
		}
	}
	return false
}

func conditionalItemsKnown(items []syntax.Item, moduleLevel bool) bool {
	for _, item := range items {
		if moduleLevel {
			if item.Kind == syntax.ModuleVariable {
				continue
			}
			if item.Kind != syntax.Sub && item.Kind != syntax.Function || !conditionalItemsKnown(item.Body, false) {
				return false
			}
			continue
		}
		switch item.Kind {
		case syntax.Local:
			if !strings.EqualFold(item.Type.Text, "Long") {
				return false
			}
		case syntax.Assignment, syntax.Label, syntax.GoTo:
		case syntax.QualifiedCall:
			if !item.ArgumentsKnown {
				return false
			}
		case syntax.ValueAssignment:
			if item.Expression == nil || !item.Expression.ArgumentsKnown {
				return false
			}
		default:
			return false
		}
	}
	return true
}
