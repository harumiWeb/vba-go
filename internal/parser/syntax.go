package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Syntax copies a conservative subset into Go values. Binding is deliberately
// absent here. The caller may Close the document before inspecting the result.
func (d *Document) Syntax() (syntax.Module, error) {
	return d.SyntaxWithProjectConditionalBooleans(nil)
}

// SyntaxWithProjectConditionalBooleans additionally accepts a caller-established
// project-origin Boolean environment keyed by lowercase plain Latin identifiers.
// Missing names remain unknown, not absent.
// Module definitions/recovery can shadow these values; no machine defaults or
// ordinary reference/member lookup participate in this preprocessing context.
func (d *Document) SyntaxWithProjectConditionalBooleans(constants map[string]bool) (syntax.Module, error) {
	return d.normalizedSyntax(constants, false)
}

// RuntimeSyntax enables the closed String-assignment name extension on this document.
func (d *Document) RuntimeSyntax() (syntax.Module, error) {
	return d.normalizedSyntax(nil, true)
}

func (d *Document) normalizedSyntax(constants map[string]bool, runtime bool) (syntax.Module, error) {
	snapshot, err := d.Snapshot()
	if err != nil {
		return syntax.Module{}, err
	}
	recovery, err := d.Diagnostics()
	if err != nil {
		return syntax.Module{}, err
	}
	result := syntax.Module{Source: snapshot, Recovery: recovery}
	err = d.Read(func(root *sitter.Node, _ string) {
		result.TokenInventoryComplete = !root.HasError()
		collectStringDateTokens(root, snapshot, &result)
		if span, found := continuedComment(root, snapshot); found {
			// A continued comment can consume a procedure header or End Sub.
			// The pinned CST therefore cannot establish even the alleged scope
			// boundaries of this module. Retain uncertainty before discarding
			// trivia; do not resurrect comment text as declarations or bindings.
			result.Items = []syntax.Item{{Span: span, Grammar: "unverified-comment-continuation"}}
			return
		}
		if len(constants) > 0 && (root.HasError() || hasConditionalDefinition(root)) {
			constants = nil
		}
		result.MissingLetExpressions = missingLetExpressions(root, snapshot)
		if runtime && result.TokenInventoryComplete && len(result.Recovery) == 0 && len(result.MissingLetExpressions) == 0 {
			result.Items = normalizeListContext(root, snapshot, true, constants, runtimeStringModule(root, snapshot))
		} else {
			result.Items = normalizeList(root, snapshot, constants)
		}
		collectNamedStringCandidates(root, &result)
	})
	return result, err
}

// collectStringDateTokens records only literal leaves from the original CST.
// Text inside comments and identifier/string-like source fragments is never
// searched heuristically. Any recovery or missing node makes absence unknown.
func collectStringDateTokens(root *sitter.Node, s source.Snapshot, result *syntax.Module) {
	var visit func(*sitter.Node)
	visit = func(node *sitter.Node) {
		if node.HasError() || node.IsMissing() {
			result.TokenInventoryComplete = false
		}
		if kind := node.Kind(); kind == "string_literal" || kind == "date_literal" {
			result.StringDateTokens = append(result.StringDateTokens, atom(node, s))
		}
		for i := range node.ChildCount() {
			visit(node.Child(i))
		}
	}
	visit(root)
}

// The pinned VBA grammar accepts some adjacent statements without an EOS.
// Do not repair that grammar here or infer invalidity: the first slice checks
// only separate physical lines. Colon layouts and suspicious adjacency remain
// unknown, even when the CST is clean. This is a coverage gate, not a parser.
func normalizeList(parent *sitter.Node, s source.Snapshot, constants map[string]bool) []syntax.Item {
	return normalizeListIn(parent, s, parent.Kind() == "source_file", constants)
}

func normalizeListIn(parent *sitter.Node, s source.Snapshot, moduleLevel bool, constants map[string]bool) []syntax.Item {
	return normalizeListContext(parent, s, moduleLevel, constants, false)
}

func normalizeListContext(parent *sitter.Node, s source.Snapshot, moduleLevel bool, constants map[string]bool, runtimeString bool) []syntax.Item {
	for i := range parent.ChildCount() {
		if c := parent.Child(i); c.Kind() == ":" || c.Kind() == "line_continuation" {
			return []syntax.Item{{Span: atom(parent, s).Span, Grammar: "unverified-statement-layout"}}
		}
	}
	children := named(parent)
	for i, n := range children {
		if i > 0 && !strings.Contains(s.Text()[children[i-1].EndByte():n.StartByte()], "\n") {
			return []syntax.Item{{Span: atom(parent, s).Span, Grammar: "unverified-statement-layout"}}
		}
	}
	return normalizeNodesContext(children, s, moduleLevel, constants, runtimeString)
}

func normalizeNodes(children []*sitter.Node, s source.Snapshot, moduleLevel bool, constants map[string]bool) []syntax.Item {
	return normalizeNodesContext(children, s, moduleLevel, constants, false)
}

func normalizeNodesContext(children []*sitter.Node, s source.Snapshot, moduleLevel bool, constants map[string]bool, runtimeString bool) []syntax.Item {
	var result []syntax.Item
	for i := 0; i < len(children); {
		n := children[i]
		if !moduleLevel && n.Kind() == "if_statement" {
			item, next := normalizeBlockIf(children, i, s, constants)
			result = append(result, item)
			i = next
			continue
		}
		i++
		if n.Kind() == "preprocessor_if" {
			if selected, ok := normalizeConditional(n, s, moduleLevel, constants); ok {
				result = append(result, selected...)
				continue
			}
		}
		result = append(result, normalizeContext(n, s, moduleLevel, constants, runtimeString))
	}
	return result
}

func keywordPrefix(text, keyword string) bool {
	return len(text) > len(keyword) && (text[len(text)-1] == ' ' || text[len(text)-1] == '\t') && strings.EqualFold(strings.TrimSpace(text), keyword)
}

func trivia(n *sitter.Node) bool {
	return !n.HasError() && (n.Kind() == "newline" || n.Kind() == "comment" || n.Kind() == "line_continuation")
}

func atom(n *sitter.Node, s source.Snapshot) syntax.Atom {
	if n == nil {
		return syntax.Atom{}
	}
	// Tree-sitter ranges are bounded by the exact input used to create the tree.
	span, _ := s.Span(int(n.StartByte()), int(n.EndByte()))
	return syntax.Atom{Text: s.Text()[n.StartByte():n.EndByte()], Span: span}
}

func named(n *sitter.Node) []*sitter.Node {
	var children []*sitter.Node
	for i := range n.NamedChildCount() {
		c := n.NamedChild(i)
		if !trivia(c) {
			children = append(children, c)
		}
	}
	return children
}

func normalize(n *sitter.Node, s source.Snapshot, moduleLevel bool, constants map[string]bool) syntax.Item {
	return normalizeContext(n, s, moduleLevel, constants, false)
}

func normalizeContext(n *sitter.Node, s source.Snapshot, moduleLevel bool, constants map[string]bool, runtimeString bool) syntax.Item {
	out := syntax.Item{Span: atom(n, s).Span, Grammar: n.Kind()}
	if n.HasError() || n.IsMissing() {
		return out
	}
	for i := range n.ChildCount() {
		if n.Child(i).Kind() == "line_continuation" {
			return out
		}
	}
	switch n.Kind() {
	case "exit_statement":
		// The pinned grammar hides both keyword tokens. Decode only this exact
		// leaf; list/procedure gates still own physical statement boundaries.
		if n.ChildCount() != 0 || !physicalLineStart(n, s) {
			return out
		}
		switch {
		case inlineKeyword(atom(n, s).Text, "Exit Sub"):
			out.Kind = syntax.ExitSub
		case inlineKeyword(atom(n, s).Text, "Exit Function"):
			out.Kind = syntax.ExitFunction
		case inlineKeyword(atom(n, s).Text, "Exit For"):
			out.Kind = syntax.ExitFor
		case inlineKeyword(atom(n, s).Text, "Exit Do"):
			out.Kind = syntax.ExitDo
		}
	case "for_statement":
		return normalizeFor(n, s, constants)
	case "do_statement":
		return normalizeDoWhile(n, s, constants)
	case "redim_statement":
		preserve := n.ChildByFieldName("preserve")
		var declarator *sitter.Node
		for _, child := range named(n) {
			if child.Kind() == "redim_declarator" && declarator == nil {
				declarator = child
			} else if child.Kind() != "preserve_modifier" {
				return out
			}
		}
		if declarator == nil {
			return out
		}
		name := declarator.ChildByFieldName("name")
		bounds := directChild(declarator, "array_bounds")
		if name == nil || name.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(name, s).Text) || bounds == nil || bounds.NamedChildCount() != 1 || len(named(declarator)) != 2 {
			return out
		}
		bound := bounds.NamedChild(0)
		lower, upper := bound.ChildByFieldName("lower"), bound.ChildByFieldName("upper")
		if bound.Kind() != "array_bound" || lower == nil || upper == nil || lower.Kind() != "number_literal" || upper.Kind() != "number_literal" || len(named(bound)) != 2 {
			return out
		}
		out.Kind, out.Name, out.Preserve = syntax.ReDim, atom(name, s), preserve != nil
		out.ArrayDimensions = []syntax.ArrayBound{{Lower: atom(lower, s), Upper: atom(upper, s)}}
		return out
	case "label_statement":
		name := n.ChildByFieldName("name")
		if name == nil || name.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(name, s).Text) || strings.EqualFold(atom(name, s).Text, "Randomize") || len(named(n)) != 1 || n.ChildCount() != 2 || n.Child(1).Kind() != ":" {
			return out
		}
		// VBA's pinned grammar does not enforce LINE-START for this node.
		// Confirm only whitespace precedes this exact CST node on its line.
		line := strings.LastIndexByte(s.Text()[:n.StartByte()], '\n') + 1
		if strings.Trim(s.Text()[line:n.StartByte()], " \t") != "" {
			return out
		}
		out.Kind, out.Name = syntax.Label, atom(name, s)
	case "goto_statement":
		target := n.ChildByFieldName("target")
		if target == nil || target.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(target, s).Text) || strings.EqualFold(atom(target, s).Text, "Randomize") || len(named(n)) != 1 || target.EndByte() != n.EndByte() || !keywordPrefix(s.Text()[n.StartByte():target.StartByte()], "GoTo") {
			return out
		}
		out.Kind, out.Name = syntax.GoTo, atom(target, s)
	case "option_statement":
		// The pinned grammar hides keyword regex tokens. Decode only this exact
		// CST leaf spelling, rather than searching arbitrary source for directives.
		if strings.EqualFold(strings.Join(strings.Fields(atom(n, s).Text), " "), "Option Explicit") && len(named(n)) == 0 {
			out.Kind = syntax.Explicit
		}
	case "sub_declaration", "function_declaration":
		procedureWord := "Sub"
		if n.Kind() == "function_declaration" {
			procedureWord = "Function"
			typ := n.ChildByFieldName("type")
			if typ == nil {
				return out
			}
			t := typ.ChildByFieldName("type")
			if t == nil || len(named(typ)) != 1 || !keywordPrefix(s.Text()[typ.StartByte():t.StartByte()], "As") || !strings.EqualFold(atom(t, s).Text, "Long") && !strings.EqualFold(atom(t, s).Text, "String") && !strings.EqualFold(atom(t, s).Text, "Double") && !strings.EqualFold(atom(t, s).Text, "Boolean") {
				return out
			}
			out.Type = atom(t, s)
		}
		name := n.ChildByFieldName("name")
		end := n.ChildByFieldName("end")
		if name == nil || name.Kind() != "identifier" || end == nil || !syntax.IsPlainIdentifier(atom(name, s).Text) {
			return out
		}
		header := s.Text()[n.StartByte():name.StartByte()]
		words := strings.Join(strings.Fields(header), " ")
		if !(strings.EqualFold(words, procedureWord) || strings.EqualFold(words, "Public "+procedureWord) || strings.EqualFold(words, "Private "+procedureWord)) || !strings.HasSuffix(header, " ") && !strings.HasSuffix(header, "\t") {
			return out
		}
		if !strings.EqualFold(strings.Join(strings.Fields(atom(end, s).Text), " "), "End "+procedureWord) {
			return out
		}
		publicDouble := strings.EqualFold(words, "Public Function") && strings.EqualFold(out.Type.Text, "Double")
		for _, c := range named(n) {
			switch c.Kind() {
			case "identifier", "block", "end_sub_statement", "end_function_statement":
			case "as_type_clause":
				if procedureWord != "Function" {
					return out
				}
			case "visibility":
				if !strings.EqualFold(atom(c, s).Text, "Public") && !strings.EqualFold(atom(c, s).Text, "Private") {
					return out
				}
			case "parameter_list":
				parameters, ok := normalizeParameters(c, s, publicDouble)
				if !ok {
					return out
				}
				out.Parameters = parameters
			default:
				return out
			}
		}
		stringPair := runtimeString && moduleLevel && strings.EqualFold(words, "Public Function") &&
			strings.EqualFold(out.Type.Text, "String") && len(out.Parameters) == 2
		doubleEntry := publicDouble && len(out.Parameters) == 2
		mixedEntry := doubleEntry && strings.EqualFold(out.Parameters[0].Type.Text, "Variant") &&
			strings.EqualFold(out.Parameters[1].Type.Text, "Double")
		variantEntry := strings.EqualFold(words, "Public Function") &&
			(strings.EqualFold(out.Type.Text, "Long") || strings.EqualFold(out.Type.Text, "Double")) &&
			len(out.Parameters) == 2 && strings.EqualFold(out.Parameters[0].Type.Text, "Variant") && strings.EqualFold(out.Parameters[1].Type.Text, "Long")
		variantEntry = variantEntry || strings.EqualFold(words, "Public Function") && strings.EqualFold(out.Type.Text, "Double") &&
			len(out.Parameters) == 1 && strings.EqualFold(out.Parameters[0].Type.Text, "Variant")
		for _, parameter := range out.Parameters {
			stringPair = stringPair && strings.EqualFold(parameter.Type.Text, "String") &&
				parameter.PassingMode == syntax.ByVal && parameter.Passing.Span.HasLocation() &&
				parameter.Optional.Text == "" && parameter.ParamArray.Text == "" && parameter.ArrayBounds.Text == ""
			doubleEntry = doubleEntry && strings.EqualFold(parameter.Type.Text, "Double") && parameter.PassingMode == syntax.ByVal &&
				parameter.Optional.Text == "" && parameter.ParamArray.Text == "" && parameter.ArrayBounds.Text == ""
			mixedEntry = mixedEntry && parameter.PassingMode == syntax.ByVal && parameter.Optional.Text == "" &&
				parameter.ParamArray.Text == "" && parameter.ArrayBounds.Text == ""
			variantEntry = variantEntry && parameter.PassingMode == syntax.ByVal && parameter.Optional.Text == "" &&
				parameter.ParamArray.Text == "" && parameter.ArrayBounds.Text == ""
		}
		for i, parameter := range out.Parameters {
			if strings.EqualFold(parameter.Type.Text, "Double") && !doubleEntry && !mixedEntry {
				return syntax.Item{Span: out.Span, Grammar: n.Kind()}
			}
			if strings.EqualFold(parameter.Type.Text, "Variant") && parameter.ParamArray.Text == "" && !variantEntry && !mixedEntry {
				return syntax.Item{Span: out.Span, Grammar: n.Kind()}
			}
			stringEntry := strings.EqualFold(words, "Public Function") && len(out.Parameters) == 1 && i == 0
			stringLongFunction := (strings.EqualFold(words, "Public Function") || strings.EqualFold(words, "Private Function")) &&
				len(out.Parameters) == 2 && i == 0 && strings.EqualFold(out.Type.Text, "Long") &&
				strings.EqualFold(out.Parameters[1].Type.Text, "Long") && out.Parameters[1].PassingMode == syntax.ByVal &&
				out.Parameters[1].Optional.Text == "" && out.Parameters[1].ParamArray.Text == "" && out.Parameters[1].ArrayBounds.Text == ""
			internalStringFunction := strings.EqualFold(words, "Private Function") && len(out.Parameters) == 1 && i == 0 && (strings.EqualFold(out.Type.Text, "Long") || strings.EqualFold(out.Type.Text, "Boolean") || strings.EqualFold(out.Type.Text, "String")) && parameter.PassingMode == syntax.ByVal && parameter.Optional.Text == "" && parameter.ParamArray.Text == "" && parameter.ArrayBounds.Text == ""
			if strings.EqualFold(parameter.Type.Text, "String") &&
				(!(stringEntry || stringLongFunction || internalStringFunction || stringPair) || parameter.PassingMode != syntax.ByVal || parameter.Optional.Text != "" || parameter.ParamArray.Text != "" || parameter.ArrayBounds.Text != "") {
				return syntax.Item{Span: out.Span, Grammar: n.Kind()}
			}
		}
		if len(out.Parameters) > 2 {
			// Normalize the declaration for binding. Execution preparation
			// checks whether it is the selected entry or an internal callee.
			threeLongFunction := (strings.EqualFold(words, "Public Function") || strings.EqualFold(words, "Private Function")) && len(out.Parameters) == 3 && strings.EqualFold(out.Type.Text, "Long")
			for _, parameter := range out.Parameters {
				threeLongFunction = threeLongFunction && strings.EqualFold(parameter.Type.Text, "Long") && parameter.PassingMode == syntax.ByVal && parameter.Optional.Text == "" && parameter.ParamArray.Text == "" && parameter.ArrayBounds.Text == ""
			}
			if !threeLongFunction {
				return syntax.Item{Span: out.Span, Grammar: n.Kind()}
			}
		}
		if strings.EqualFold(out.Type.Text, "String") && !stringPair && ((!strings.EqualFold(words, "Public Function") && !strings.EqualFold(words, "Private Function")) || len(out.Parameters) != 1 || !strings.EqualFold(out.Parameters[0].Type.Text, "String") || out.Parameters[0].PassingMode != syntax.ByVal || out.Parameters[0].Optional.Text != "" || out.Parameters[0].ParamArray.Text != "" || out.Parameters[0].ArrayBounds.Text != "") {
			return syntax.Item{Span: out.Span, Grammar: n.Kind()}
		}
		out.Kind = syntax.Sub
		if procedureWord == "Function" {
			out.Kind = syntax.Function
		}
		out.Private = strings.EqualFold(words, "Private "+procedureWord)
		out.Name = atom(name, s)
		headerEnd := int(name.EndByte())
		if mixedEntry {
			_, headerEnd = out.Type.Span.Bounds()
		}
		if body := n.ChildByFieldName("body"); body != nil {
			// Header/body/end must have physical-line boundaries in this slice.
			bodyChildren := named(body)
			last := body.StartByte()
			if len(bodyChildren) > 0 {
				last = bodyChildren[len(bodyChildren)-1].EndByte()
			}
			if !strings.Contains(s.Text()[headerEnd:body.StartByte()], "\n") || !strings.Contains(s.Text()[last:end.StartByte()], "\n") {
				out.Kind = syntax.Unknown
				return out
			}
			enableString := runtimeString && moduleLevel && strings.EqualFold(words, "Public Function") &&
				strings.EqualFold(out.Type.Text, "String") && runtimeStringBody(bodyChildren, out, s)
			out.Body = normalizeListContext(body, s, false, constants, enableString)
			normalizeProcedureCases(body, out.Body, s)
		} else if !strings.Contains(s.Text()[headerEnd:end.StartByte()], "\n") {
			out.Kind = syntax.Unknown
		}
	case "call_statement":
		callee := n.ChildByFieldName("callee")
		args := n.ChildByFieldName("arguments")
		if implicit, ok := normalizeImplicitArrayAssignment(n, s); ok {
			return implicit
		}
		if callee == nil || callee.Kind() != "qualified_member_expression" && callee.Kind() != "identifier" || len(named(n)) != 1 && (args == nil || len(named(n)) != 2) {
			return out
		}
		// Decode only the hidden Call token within this CST prefix. The
		// binder receives copied atoms and never interprets source text.
		if !keywordPrefix(s.Text()[n.StartByte():callee.StartByte()], "Call") {
			return out
		}
		out.Kind = syntax.QualifiedCall
		if callee.Kind() == "identifier" {
			if !syntax.IsPlainIdentifier(atom(callee, s).Text) {
				return syntax.Item{Span: out.Span, Grammar: n.Kind()}
			}
			out.Name = atom(callee, s)
		} else {
			receiver, member := callee.ChildByFieldName("receiver"), callee.ChildByFieldName("member")
			if receiver == nil || member == nil || receiver.Kind() != "identifier" || member.Kind() != "identifier" || len(named(callee)) != 2 {
				return syntax.Item{Span: out.Span, Grammar: n.Kind()}
			}
			if !syntax.IsPlainIdentifier(atom(receiver, s).Text) || !syntax.IsPlainIdentifier(atom(member, s).Text) || s.Text()[receiver.EndByte():member.StartByte()] != "." {
				return syntax.Item{Span: out.Span, Grammar: n.Kind()}
			}
			out.Qualifier, out.Name = atom(receiver, s), atom(member, s)
		}
		if args == nil && callee.EndByte() != n.EndByte() {
			return syntax.Item{Span: out.Span, Grammar: n.Kind()}
		}
		out.ArgumentsKnown = true
		if args != nil {
			out.Arguments, out.ArgumentsKnown = normalizeArgumentsWithArrayAccess(args, s)
		}
	case "variable_declaration":
		children := named(n)
		if moduleLevel && len(children) == 2 && children[0].Kind() == "visibility" && (strings.EqualFold(atom(children[0], s).Text, "Private") || strings.EqualFold(atom(children[0], s).Text, "Public")) {
			children = children[1:]
		}
		if len(children) != 1 || children[0].Kind() != "variable_declarator" {
			return out
		}
		decl := children[0]
		name := decl.ChildByFieldName("name")
		typ := decl.ChildByFieldName("type")
		if name == nil || name.Kind() != "identifier" || typ == nil || !syntax.IsPlainIdentifier(atom(name, s).Text) {
			return out
		}
		// Hidden Dim/As tokens require exact decoding within their CST ranges.
		// No binder or VM reparses source, and no unsupported declaration is guessed.
		prefix := s.Text()[n.StartByte():decl.StartByte()]
		if !(keywordPrefix(prefix, "Dim") || moduleLevel && (keywordPrefix(prefix, "Private") || keywordPrefix(prefix, "Public"))) || len(named(decl)) < 2 || len(named(decl)) > 3 {
			return out
		}
		t := typ.ChildByFieldName("type")
		if t == nil || t.Kind() != "type_expression" || len(named(typ)) != 1 {
			return out
		}
		asPrefix := s.Text()[typ.StartByte():t.StartByte()]
		if !keywordPrefix(asPrefix, "As") {
			return out
		}
		out.Kind = syntax.Local
		out.Name = atom(name, s)
		out.Type = atom(t, s)
		if bounds := decl.ChildByFieldName("bounds"); bounds != nil {
			if bounds.Kind() != "array_bounds" || bounds.HasError() || bounds.IsMissing() {
				return syntax.Item{Span: out.Span, Grammar: n.Kind()}
			}
			if len(named(bounds)) == 0 {
				if moduleLevel || !emptyArrayBounds(bounds) || !strings.EqualFold(out.Type.Text, "String") ||
					len(named(decl)) != 3 || !stringTypeNode(t, out.Type.Text) {
					return syntax.Item{Span: out.Span, Grammar: n.Kind()}
				}
				out.Kind = syntax.Local
				out.ArrayBounds = atom(bounds, s)
				out.DynamicArrayDeclaration = true
				out.SimpleType = true
				return out
			}
			for _, dim := range named(bounds) {
				if dim.Kind() != "array_bound" || len(named(dim)) < 1 || len(named(dim)) > 2 {
					return syntax.Item{Span: out.Span, Grammar: n.Kind()}
				}
				lower, upper := dim.ChildByFieldName("lower"), dim.ChildByFieldName("upper")
				if upper == nil || upper.Kind() != "number_literal" || lower != nil && lower.Kind() != "number_literal" {
					return syntax.Item{Span: out.Span, Grammar: n.Kind()}
				}
				b := syntax.ArrayBound{Upper: atom(upper, s)}
				if lower != nil {
					b.Lower = atom(lower, s)
				}
				out.ArrayDimensions = append(out.ArrayDimensions, b)
			}
		}
		if len(named(decl)) == 3 && decl.ChildByFieldName("bounds") == nil || moduleLevel && len(out.ArrayDimensions) != 0 {
			return syntax.Item{Span: out.Span, Grammar: n.Kind()}
		}
		if moduleLevel {
			if !strings.EqualFold(out.Type.Text, "Long") {
				out.Kind = syntax.Unknown
				return out
			}
			out.Kind, out.Private = syntax.ModuleVariable, !keywordPrefix(prefix, "Public")
		}
		out.SimpleType = simpleIdentifierType(t, out.Type.Text)
	case "assignment_statement", "let_statement":
		left, right := n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if left == nil || right == nil || len(named(n)) != 2 {
			return out
		}
		if left.Kind() == "call_expression" {
			callee, args := left.ChildByFieldName("function"), left.ChildByFieldName("arguments")
			if callee == nil || callee.Kind() != "identifier" || args == nil || len(named(left)) != 2 || !syntax.IsPlainIdentifier(atom(callee, s).Text) {
				return out
			}
			indices, ok := normalizeArrayIndices(args, s)
			if !ok {
				return out
			}
			out.Name, out.Indices = atom(callee, s), indices
			out.ArrayAccessSpan = atom(left, s).Span
		} else if left.Kind() == "qualified_member_expression" {
			var ok bool
			out.Qualifier, out.Member, ok = normalizeQualifiedName(left, s)
			if !ok {
				return out
			}
		} else if left.Kind() != "identifier" || !syntax.IsPlainIdentifier(atom(left, s).Text) {
			return out
		}
		out.Kind = syntax.Assignment
		if len(out.Indices) == 0 {
			out.Name = atom(left, s)
		}
		out.Value = atom(right, s)
		if (out.Qualifier.Span.HasLocation() && right.Kind() != "call_expression") || right.Kind() == "qualified_member_expression" {
			out.Arithmetic = normalizeArithmetic(right, s)
			out.Kind = syntax.ArithmeticAssignment
			if out.Arithmetic == nil {
				out.Kind = syntax.Unknown
			}
			return out
		}
		if comparison := normalizeComparison(right, s); comparison != nil {
			out.Kind, out.Comparison = syntax.ComparisonAssignment, comparison
			return out
		}
		if expression := normalizeBooleanExpression(right, s); hasBooleanBinary(expression) {
			out.Kind, out.Comparison = syntax.ComparisonAssignment, expression
			return out
		} else if len(out.Indices) == 0 && expression != nil && expression.Kind == syntax.UnaryExpression && strings.EqualFold(expression.Operator.Text, "Not") {
			// Preserve the unary tree for the target-specific expression check.
			// A standalone Not has no And/Or and is not a literal assignment.
			out.Kind, out.Arithmetic = syntax.ArithmeticAssignment, expression
			return out
		}
		switch right.Kind() {
		case "unary_expression":
			// The pinned CST uses an anonymous '-' child plus one operand child.
			if right.ChildCount() == 2 && right.Child(0).Kind() == "-" && !right.Child(0).IsMissing() {
				out.Arithmetic = normalizeArithmetic(right, s)
				out.Kind = syntax.ArithmeticAssignment
				if out.Arithmetic == nil {
					out.Kind = syntax.Unknown
				}
			}
		case "binary_expression", "parenthesized_expression":
			out.Arithmetic = normalizeArithmeticContext(right, s, true, runtimeString && !moduleLevel)
			out.Kind = syntax.ArithmeticAssignment
			if out.Arithmetic == nil {
				out.Kind = syntax.Unknown
			}
		case "number_literal":
			if strings.HasPrefix(out.Value.Text, "-") {
				out.Arithmetic = normalizeArithmetic(right, s)
				out.Kind = syntax.ArithmeticAssignment
				if out.Arithmetic == nil {
					out.Kind = syntax.Unknown
				}
			}
		case "boolean_literal":
			out.LiteralKind = syntax.BooleanExpression
		case "string_literal":
			out.LiteralKind = syntax.StringExpression
		case "null_literal":
			out.LiteralKind = syntax.NullExpression
		case "identifier":
			if strings.EqualFold(out.Value.Text, "Null") {
				out.LiteralKind = syntax.NullExpression
			} else if !syntax.IsPlainIdentifier(out.Value.Text) {
				out.Kind = syntax.Unknown
			}
		case "call_expression":
			out.Kind = syntax.ValueAssignment
			out.Expression = normalizeValueCallContext(right, s, false, runtimeString && !moduleLevel)
			if out.Expression != nil && out.Expression.Kind == syntax.SimpleValueCall && !out.Expression.ArgumentsKnown {
				out.Expression = normalizeValueCallContext(right, s, true, runtimeString && !moduleLevel)
			}
			if out.Expression == nil {
				out.Kind = syntax.Unknown
			}
		default:
			out.Kind = syntax.Unknown
		}
	}
	return out
}

func directChild(node *sitter.Node, kind string) *sitter.Node {
	for i := range node.ChildCount() {
		if child := node.Child(i); child.Kind() == kind {
			return child
		}
	}
	return nil
}

func emptyArrayBounds(n *sitter.Node) bool {
	return n.ChildCount() == 2 && n.Child(0).Kind() == "(" && n.Child(1).Kind() == ")"
}

func simpleIdentifierType(n *sitter.Node, name string) bool {
	children := named(n)
	return len(children) == 1 && children[0].Kind() == "identifier" &&
		children[0].StartByte() == n.StartByte() && children[0].EndByte() == n.EndByte() && syntax.IsPlainIdentifier(name)
}

func stringTypeNode(n *sitter.Node, name string) bool {
	return n != nil && n.Kind() == "type_expression" && !n.HasError() && !n.IsMissing() && strings.EqualFold(name, "String")
}

// The pinned grammar represents the common implicit-Let spelling a(i) = rhs
// as a call_statement whose sole argument is the comparison (i) = rhs. Treat
// only this exact CST shape as an indexed assignment; all ordinary calls remain
// calls and all other ambiguous shapes remain unknown.
func normalizeImplicitArrayAssignment(n *sitter.Node, s source.Snapshot) (syntax.Item, bool) {
	callee, args := n.ChildByFieldName("callee"), n.ChildByFieldName("arguments")
	if callee == nil || args == nil || callee.Kind() != "identifier" || callee.StartByte() != n.StartByte() || !syntax.IsPlainIdentifier(atom(callee, s).Text) || args.Kind() != "unparenthesized_argument_list" || len(named(args)) != 1 {
		return syntax.Item{}, false
	}
	comparison := args.NamedChild(0)
	if comparison.Kind() != "comparison_expression" || len(named(comparison)) != 3 || comparison.ChildCount() != 3 || comparison.Child(1).Kind() != "comparison_operator" {
		return syntax.Item{}, false
	}
	left, right := comparison.ChildByFieldName("left"), comparison.ChildByFieldName("right")
	if left == nil || left.Kind() != "parenthesized_expression" || len(named(left)) != 1 || left.ChildCount() != 3 || left.Child(0).Kind() != "(" || left.Child(2).Kind() != ")" || right == nil {
		return syntax.Item{}, false
	}
	index := normalizeArithmetic(left.Child(1), s)
	if index == nil {
		return syntax.Item{}, false
	}
	accessSpan, _ := s.Span(int(callee.StartByte()), int(left.EndByte()))
	item := syntax.Item{Kind: syntax.Assignment, Span: atom(n, s).Span, Name: atom(callee, s), Value: atom(right, s), Indices: []*syntax.Expression{index}, ArrayAccessSpan: accessSpan, Grammar: n.Kind()}
	switch right.Kind() {
	case "number_literal":
	case "string_literal":
		item.LiteralKind = syntax.StringExpression
	case "identifier":
		if !syntax.IsPlainIdentifier(item.Value.Text) {
			return syntax.Item{}, false
		}
	case "binary_expression", "parenthesized_expression":
		item.Arithmetic = normalizeArithmetic(right, s)
		if item.Arithmetic == nil {
			return syntax.Item{}, false
		}
		item.Kind = syntax.ArithmeticAssignment
	case "call_expression":
		item.Expression = normalizeValueCallWithArguments(right, s, true)
		if item.Expression == nil || item.Expression.Kind != syntax.SimpleValueCall {
			return syntax.Item{}, false
		}
		item.Kind = syntax.ValueAssignment
	default:
		return syntax.Item{}, false
	}
	return item, true
}

func normalizeValueCallWithArguments(n *sitter.Node, s source.Snapshot, allowExpressions bool) *syntax.Item {
	return normalizeValueCallContext(n, s, allowExpressions, false)
}

func normalizeValueCallContext(n *sitter.Node, s source.Snapshot, allowExpressions, runtimeString bool) *syntax.Item {
	callee, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if callee == nil || args == nil || len(named(n)) != 2 {
		return nil
	}
	if callee.Kind() == "identifier" {
		name := atom(callee, s)
		definition, registered := intrinsic.Lookup(name.Text)
		if !registered && runtimeString {
			definition, registered = intrinsic.LookupDeclaredStringRuntime(name.Text)
		}
		if !syntax.IsPlainIdentifier(name.Text) && !registered {
			return nil
		}
		groupedString := allowExpressions && (definition.ID == intrinsic.TrimString || definition.ID == intrinsic.UCaseString || definition.ID == intrinsic.LCaseString)
		stringOperand := runtimeString && (groupedString || definition.ID == intrinsic.LeftString || definition.ID == intrinsic.RightString)
		arguments, known := normalizeArgumentsContext(args, s, allowExpressions, allowExpressions, groupedString, stringOperand)
		return &syntax.Item{Kind: syntax.SimpleValueCall, Span: atom(n, s).Span, Name: name, Arguments: arguments, ArgumentsKnown: known}
	}
	if callee.Kind() != "qualified_member_expression" {
		return nil
	}
	receiver, member := callee.ChildByFieldName("receiver"), callee.ChildByFieldName("member")
	if receiver == nil || member == nil || receiver.Kind() != "identifier" || member.Kind() != "identifier" || len(named(callee)) != 2 || !syntax.IsPlainIdentifier(atom(receiver, s).Text) || !syntax.IsPlainIdentifier(atom(member, s).Text) || s.Text()[receiver.EndByte():member.StartByte()] != "." {
		return nil
	}
	arguments, known := normalizeArgumentsWithExpressions(args, s, allowExpressions)
	return &syntax.Item{Kind: syntax.QualifiedValueCall, Span: atom(n, s).Span, Qualifier: atom(receiver, s), Name: atom(member, s), Arguments: arguments, ArgumentsKnown: known}
}
