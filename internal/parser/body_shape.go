package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// StandardModuleBodyShape inspects the entire CST and every byte between its
// children. This is a closed coverage gate for ADR-0004, not another VBA parser:
// each rule requires an existing grammar node and decoding is confined to its
// hidden keyword ranges. Semantic names, literals and conversions remain owned
// by the existing normalizer/binder. Unsupported shapes never prove invalidity.
func (d *Document) StandardModuleBodyShape() (syntax.BodyShape, error) {
	return d.standardModuleShape("")
}

// TwoModuleCheckShape is a separate private-package experiment. It never
// extends the ADR-0004 language or selects a public compile scope.
func (d *Document) TwoModuleCheckShape(provider bool) (syntax.BodyShape, error) {
	mode := "caller"
	if provider {
		mode = "provider"
	}
	return d.standardModuleShape(mode)
}

func (d *Document) standardModuleShape(mode string) (syntax.BodyShape, error) {
	result := syntax.BodyShape{Complete: true}
	err := d.Read(func(root *sitter.Node, text string) {
		span := func(start, end int) source.Span { s, _ := d.source.Span(start, end); return s }
		pending := func(start, end int) {
			result.Complete = false
			result.Pending = append(result.Pending, span(start, end))
		}
		part := func(kind string, start, end int) {
			if start != end {
				result.Parts = append(result.Parts, syntax.BodyPart{Kind: kind, Span: span(start, end)})
			}
		}
		// CR is permitted only as part of CRLF; no Unicode whitespace or hidden
		// continuation is accepted as layout. BOM is allowed at byte zero only.
		layout := func(start, end int, lines bool) {
			v := text[start:end]
			if lines {
				v = strings.ReplaceAll(v, "\r\n", "\n")
				v = strings.ReplaceAll(v, "\n", "")
			}
			if strings.Trim(v, " \t") != "" {
				pending(start, end)
			} else {
				part("layout", start, end)
			}
		}
		var visit func(*sitter.Node)
		visit = func(n *sitter.Node) {
			start, end := int(n.StartByte()), int(n.EndByte())
			if n.IsError() || n.IsMissing() || n.HasError() {
				pending(start, end)
				return
			}
			var kinds, words []string
			lines := false
			switch n.Kind() {
			case "source_file":
				kinds = []string{"option_statement", "sub_declaration"}
				if mode == "provider" {
					kinds[1] = "function_declaration"
				}
				lines = true
			case "function_declaration":
				if mode != "provider" {
					pending(start, end)
					return
				}
				kinds = []string{"visibility", "identifier", "parameter_list", "as_type_clause", "block", "end_function_statement"}
				words = []string{"", "Function", "", "", "", "", ""}
				lines = true
			case "sub_declaration":
				kinds = []string{"visibility", "identifier", "parameter_list", "block", "end_sub_statement"}
				words = []string{"", "Sub", "", "", "", ""}
				lines = true
			case "block":
				kinds = []string{"variable_declaration", "assignment_statement"}
				if mode == "caller" {
					kinds = append(kinds, "assignment_statement")
				} else if mode == "provider" {
					kinds = []string{"assignment_statement"}
				}
				lines = true
			case "variable_declaration":
				kinds = []string{"variable_declarator"}
				words = []string{"Dim", ""}
			case "variable_declarator":
				kinds = []string{"identifier", "as_type_clause"}
			case "as_type_clause":
				kinds = []string{"type_expression"}
				words = []string{"As", ""}
			case "parameter_list":
				kinds = []string{"(", ")"}
				if mode == "provider" {
					kinds = []string{"(", "parameter", ")"}
				}
			case "parameter":
				if mode != "provider" {
					pending(start, end)
					return
				}
				kinds = []string{"byval_modifier", "identifier", "as_type_clause"}
			case "call_expression":
				if mode != "caller" {
					pending(start, end)
					return
				}
				kinds = []string{"qualified_member_expression", "argument_list"}
			case "qualified_member_expression":
				kinds = []string{"identifier", ".", "identifier"}
			case "argument_list":
				kinds = []string{"(", "identifier", ")"}
			case "assignment_statement":
				kinds = []string{"identifier", "=", "number_literal"}
				if mode == "provider" {
					kinds[2] = "identifier"
				} else if mode == "caller" {
					if rhs := n.ChildByFieldName("right"); rhs != nil && rhs.Kind() == "call_expression" {
						kinds[2] = "call_expression"
					}
				}
			case "option_statement", "end_sub_statement", "end_function_statement", "byval_modifier", "visibility", "type_expression", "identifier", "number_literal", "(", ")", "=", ".":
				if n.ChildCount() != 0 {
					pending(start, end)
					return
				}
				want := map[string]string{"option_statement": "Option Explicit", "end_sub_statement": "End Sub", "end_function_statement": "End Function", "byval_modifier": "ByVal", "visibility": "Public", "type_expression": "Long", "(": "(", ")": ")", "=": "=", ".": "."}[n.Kind()]
				v := text[start:end]
				if n.Kind() == "identifier" && !syntax.IsPlainIdentifier(v) {
					pending(start, end)
					return
				}
				if want != "" && !horizontalWords(v, want) {
					pending(start, end)
					return
				}
				part(n.Kind(), start, end)
				return
			default:
				pending(start, end)
				return
			}
			index, cursor := 0, start
			for i := range n.ChildCount() {
				c := n.Child(i)
				cs, ce := int(c.StartByte()), int(c.EndByte())
				if cs < cursor || ce < cs || ce > end {
					pending(start, end)
					return
				}
				if c.Kind() == "comment" || c.Kind() == "newline" {
					if !lines || c.ChildCount() != 0 {
						pending(cs, ce)
						return
					}
					layout(cursor, cs, true)
					v := text[cs:ce]
					if c.Kind() == "newline" {
						if v != "\n" && v != "\r\n" {
							pending(cs, ce)
						} else {
							part("newline", cs, ce)
						}
					} else if !strings.HasPrefix(v, "'") || strings.ContainsAny(strings.TrimSuffix(v, "\r"), "\r\n") || strings.HasSuffix(v, "\r") && (ce == len(text) || text[ce] != '\n') || strings.HasSuffix(strings.TrimRight(v, " \t\r"), "_") {
						pending(cs, ce)
					} else {
						part("comment", cs, ce)
					}
					cursor = ce
					continue
				}
				if index >= len(kinds) || c.Kind() != kinds[index] {
					pending(cursor, end) // The entire unconsumed remainder stays pending.
					return
				}
				word := ""
				if words != nil {
					word = words[index]
				}
				if word != "" {
					if !horizontalWords(text[cursor:cs], word) {
						pending(cursor, cs)
					} else {
						part("keyword", cursor, cs)
					}
				} else {
					layout(cursor, cs, lines)
				}
				visit(c)
				index++
				cursor = ce
			}
			if index != len(kinds) {
				pending(start, end)
			}
			layout(cursor, end, lines)
		}
		start, end := int(root.StartByte()), int(root.EndByte())
		prefix := 0
		if strings.HasPrefix(text, "\ufeff") {
			part("bom", 0, 3)
			prefix = 3
		}
		if start < prefix {
			pending(0, start)
		} else {
			layout(prefix, start, true)
		}
		visit(root)
		layout(end, len(text), true)
	})
	return result, err
}

// Hidden grammar keywords may contain horizontal spacing only. This does not
// tokenize arbitrary source or recognize statements outside their CST node.
func horizontalWords(text, want string) bool {
	if strings.ContainsAny(text, "\r\n") {
		return false
	}
	return strings.EqualFold(strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '\t' }), " "), want)
}
