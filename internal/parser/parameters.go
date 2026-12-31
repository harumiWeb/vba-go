package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func normalizeParameters(n *sitter.Node, s source.Snapshot, mixedCandidate bool) ([]syntax.Item, bool) {
	multiline := strings.ContainsAny(atom(n, s).Text, "\r\n")
	if multiline && !mixedCandidate {
		return nil, false
	}
	children := named(n)
	if len(children) > 3 {
		return nil, false
	}
	var result []syntax.Item
	optionalSeen := false
	for i, p := range children {
		name, mode, typ := p.ChildByFieldName("name"), p.ChildByFieldName("passing_mode"), p.ChildByFieldName("type")
		if p.Kind() != "parameter" || name == nil || typ == nil || name.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(name, s).Text) {
			return nil, false
		}
		if modifier := p.ChildByFieldName("paramarray_modifier"); modifier != nil {
			bounds := p.ChildByFieldName("bounds")
			t := typ.ChildByFieldName("type")
			if i != len(children)-1 || optionalSeen || mode != nil || p.ChildByFieldName("default_value") != nil || p.ChildByFieldName("optional_modifier") != nil ||
				modifier.Kind() != "paramarray_modifier" || !strings.EqualFold(atom(modifier, s).Text, "ParamArray") || len(named(p)) != 4 ||
				bounds == nil || bounds.Kind() != "array_bounds" || bounds.ChildCount() != 2 || bounds.Child(0).Kind() != "(" || bounds.Child(1).Kind() != ")" ||
				t == nil || t.Kind() != "type_expression" || len(named(typ)) != 1 || !keywordPrefix(s.Text()[typ.StartByte():t.StartByte()], "As") || !strings.EqualFold(atom(t, s).Text, "Variant") {
				return nil, false
			}
			for _, fixed := range result {
				if fixed.PassingMode != syntax.ByVal || fixed.Optional.Text != "" {
					return nil, false
				}
			}
			result = append(result, syntax.Item{Kind: syntax.Local, Span: atom(p, s).Span, Name: atom(name, s), Type: atom(t, s), ParamArray: atom(modifier, s), ArrayBounds: atom(bounds, s)})
			continue
		}
		if strings.ContainsAny(atom(p, s).Text, "\r\n") {
			return nil, false
		}
		passingMode := syntax.ByRef // MS-VBAL 5.3.1.5: omitted mechanism is ByRef.
		var passing syntax.Atom
		children := 2
		if mode != nil {
			children++
			passing = atom(mode, s)
			switch {
			case mode.Kind() == "byval_modifier" && strings.EqualFold(passing.Text, "ByVal"):
				passingMode = syntax.ByVal
			case mode.Kind() == "byref_modifier" && strings.EqualFold(passing.Text, "ByRef"):
			default:
				return nil, false
			}
		}
		var optional, value syntax.Atom
		if modifier := p.ChildByFieldName("optional_modifier"); modifier != nil {
			initializer := p.ChildByFieldName("default_value")
			if passingMode != syntax.ByVal || modifier.Kind() != "optional_modifier" || !strings.EqualFold(atom(modifier, s).Text, "Optional") || initializer == nil || initializer.Kind() != "initializer" {
				return nil, false
			}
			literal := initializer.ChildByFieldName("value")
			if literal == nil || literal.Kind() != "number_literal" || len(named(initializer)) != 1 || initializer.ChildCount() != 2 || initializer.Child(0).Kind() != "=" {
				return nil, false
			}
			optional, value = atom(modifier, s), atom(literal, s)
			optionalSeen = true
			children += 2
		} else if optionalSeen {
			// A required parameter after Optional is outside this normalized slice.
			return nil, false
		}
		if len(named(p)) != children {
			return nil, false
		}
		t := typ.ChildByFieldName("type")
		if t == nil || t.Kind() != "type_expression" || len(named(typ)) != 1 || !keywordPrefix(s.Text()[typ.StartByte():t.StartByte()], "As") ||
			!strings.EqualFold(atom(t, s).Text, "Long") && !strings.EqualFold(atom(t, s).Text, "String") &&
				!strings.EqualFold(atom(t, s).Text, "Double") && !strings.EqualFold(atom(t, s).Text, "Variant") {
			return nil, false
		}
		result = append(result, syntax.Item{Kind: syntax.Local, Span: atom(p, s).Span, Name: atom(name, s), Type: atom(t, s), PassingMode: passingMode, Passing: passing, Optional: optional, Value: value})
	}
	mixed := mixedCandidate && len(result) == 2 && strings.EqualFold(result[0].Type.Text, "Variant") &&
		strings.EqualFold(result[1].Type.Text, "Double")
	if multiline && !mixed || mixed && !validMixedParameterList(n, s, result) {
		return nil, false
	}
	return result, true
}

// Both delimiters and continuations must be real direct CST children. Only
// the three documented boundaries can contain a continuation.
func validMixedParameterList(n *sitter.Node, s source.Snapshot, parameters []syntax.Item) bool {
	want := [...]string{"(", "parameter", ",", "parameter", ")"}
	i := 0
	at := n.StartByte()
	gapStart := at
	continued := false
	text := s.Text()
	for j := range n.ChildCount() {
		c := n.Child(j)
		start, end := c.StartByte(), c.EndByte()
		if i == len(want) || c.HasError() || c.IsMissing() || start < at || end <= start ||
			strings.Trim(text[at:start], " \t") != "" {
			return false
		}
		canContinue := i == 1 || i == 3 || i == 4
		if c.Kind() == "line_continuation" {
			if !canContinue || continued || !c.IsExtra() || (text[start:end] != "_\n" && text[start:end] != "_\r\n") {
				return false
			}
			continued, at = true, end
			continue
		}
		if c.Kind() != want[i] || c.IsExtra() || !syntax.ParameterGap(text[gapStart:start]) {
			return false
		}
		if c.Kind() == "parameter" {
			p := parameters[(i-1)/2]
			if atom(c, s).Span != p.Span || p.PassingMode != syntax.ByVal || p.Optional.Text != "" ||
				p.ParamArray.Text != "" || p.ArrayBounds.Text != "" {
				return false
			}
		} else if text[start:end] != want[i] {
			return false
		}
		i, at, gapStart, continued = i+1, end, end, false
	}
	return i == len(want) && at == n.EndByte()
}

// Validate separators from CST children, never reconstruct omitted positions
// from named children alone. Unsupported expressions retain a call coverage gap.
func normalizeArguments(n *sitter.Node, s source.Snapshot) ([]syntax.Argument, bool) {
	return normalizeArgumentsWithModes(n, s, false, false, false)
}

func normalizeArgumentsWithExpressions(n *sitter.Node, s source.Snapshot, allowExpressions bool) ([]syntax.Argument, bool) {
	return normalizeArgumentsWithModes(n, s, allowExpressions, allowExpressions, false)
}

func normalizeArgumentsWithArrayAccess(n *sitter.Node, s source.Snapshot) ([]syntax.Argument, bool) {
	return normalizeArgumentsWithModes(n, s, false, true, false)
}

func normalizeArgumentsWithModes(n *sitter.Node, s source.Snapshot, allowExpressions, allowArrayAccess, allowGroupedStringLiteral bool) ([]syntax.Argument, bool) {
	return normalizeArgumentsContext(n, s, allowExpressions, allowArrayAccess, allowGroupedStringLiteral, false)
}

func normalizeArgumentsContext(n *sitter.Node, s source.Snapshot, allowExpressions, allowArrayAccess, allowGroupedStringLiteral, runtimeString bool) ([]syntax.Argument, bool) {
	if n.Kind() != "argument_list" || n.HasError() || n.IsMissing() || strings.ContainsAny(atom(n, s).Text, "\r\n") {
		return nil, false
	}
	var result []syntax.Argument
	expectValue := true
	for i := range n.ChildCount() {
		c := n.Child(i)
		switch c.Kind() {
		case "(", ")":
		case ",":
			if expectValue {
				// The anonymous CST separator ends a specified position with
				// no expression (MS-VBAL 5.6.13.1). It is not a literal value.
				result = append(result, syntax.Argument{Omitted: atom(c, s)})
			}
			expectValue = true
		case "number_literal", "identifier", "string_literal", "parenthesized_expression", "binary_expression", "call_expression":
			if c.Kind() == "binary_expression" && !allowExpressions || c.Kind() == "call_expression" && !allowArrayAccess || c.Kind() == "string_literal" && !allowExpressions {
				return nil, false
			}
			if !expectValue || c.Kind() == "identifier" && !syntax.IsPlainIdentifier(atom(c, s).Text) {
				return nil, false
			}
			argument := syntax.Argument{Value: atom(c, s)}
			if c.Kind() == "binary_expression" || c.Kind() == "call_expression" {
				argument.Expression = normalizeArithmeticContext(c, s, false, runtimeString && len(result) == 0)
				if argument.Expression == nil {
					return nil, false
				}
			}
			if c.Kind() == "parenthesized_expression" {
				argument.Group = normalizeArgumentGroupContext(c, s, allowExpressions, allowGroupedStringLiteral, runtimeString && len(result) == 0)
				if argument.Group == nil {
					return nil, false
				}
				if allowExpressions {
					argument.Expression = argument.Group
				}
			}
			result = append(result, argument)
			expectValue = false
		case "named_argument":
			label, value := c.ChildByFieldName("name"), c.ChildByFieldName("value")
			if !expectValue || label == nil || value == nil || label.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(label, s).Text) || len(named(c)) != 2 || c.ChildCount() != 3 || c.Child(1).Kind() != ":=" {
				return nil, false
			}
			validValue := value.Kind() == "number_literal" || value.Kind() == "identifier" || value.Kind() == "parenthesized_expression" || allowExpressions && (value.Kind() == "binary_expression" || value.Kind() == "string_literal") || allowArrayAccess && value.Kind() == "call_expression"
			if !validValue || value.Kind() == "identifier" && !syntax.IsPlainIdentifier(atom(value, s).Text) {
				return nil, false
			}
			argument := syntax.Argument{Label: atom(label, s), Value: atom(value, s)}
			if value.Kind() == "binary_expression" && allowExpressions || value.Kind() == "string_literal" && allowExpressions || value.Kind() == "call_expression" && allowArrayAccess {
				if allowExpressions || allowArrayAccess {
					argument.Expression = normalizeArithmetic(value, s)
					if argument.Expression == nil {
						return nil, false
					}
				}
			}
			if value.Kind() == "parenthesized_expression" {
				argument.Group = normalizeArgumentGroup(value, s, allowExpressions, false)
				if argument.Group == nil {
					return nil, false
				}
				if allowExpressions {
					argument.Expression = argument.Group
				}
			}
			result = append(result, argument)
			expectValue = false
		default:
			return nil, false
		}
	}
	return result, len(result) == 0 || !expectValue
}

// Copy only individual CST groups ending in a name/number. Arithmetic, members,
// calls and other leaves remain unsupported; binding establishes types later.
func normalizeArgumentGroup(n *sitter.Node, s source.Snapshot, allowExpressions, allowGroupedStringLiteral bool) *syntax.Expression {
	return normalizeArgumentGroupContext(n, s, allowExpressions, allowGroupedStringLiteral, false)
}

func normalizeArgumentGroupContext(n *sitter.Node, s source.Snapshot, allowExpressions, allowGroupedStringLiteral, runtimeString bool) *syntax.Expression {
	e := normalizeArithmeticContext(n, s, allowGroupedStringLiteral, runtimeString)
	if e == nil || e.Kind != syntax.GroupExpression {
		return nil
	}
	leaf := e
	for leaf.Kind == syntax.GroupExpression {
		leaf = leaf.Left
	}
	if !allowExpressions {
		leaf := e
		for leaf.Kind == syntax.GroupExpression {
			leaf = leaf.Left
		}
		if leaf.Kind != syntax.NumberExpression && leaf.Kind != syntax.NameExpression {
			return nil
		}
	}
	return e
}
