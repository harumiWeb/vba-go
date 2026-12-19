package parser

import (
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// StandardExportSyntax consumes only an unambiguous supported VB_Name header
// in an explicitly supplied standard-module export. The source is never edited.
// Additional attributes remain unknown syntax, independently of name evidence.
// An empty name means incomplete evidence, not an invalid VBA module.
func (d *Document) StandardExportSyntax(constants map[string]bool) (syntax.Module, syntax.Atom, error) {
	m, err := d.SyntaxWithProjectConditionalBooleans(constants)
	if err != nil {
		return m, syntax.Atom{}, err
	}
	var name syntax.Atom
	err = d.Read(func(root *sitter.Node, text string) {
		if root.HasError() || len(m.Recovery) != 0 {
			return
		}
		if _, found := continuedComment(root, m.Source); found {
			return
		}
		children := named(root)
		if len(children) == 0 {
			return
		}
		header := children[0]
		// The pinned parser accepts one leading UTF-8 BOM and retains original
		// byte positions. Permit that marker only at offset zero; do not edit
		// the snapshot or treat later U+FEFF characters as header whitespace.
		prefix := strings.TrimPrefix(text[:header.StartByte()], "\ufeff")
		if header.Kind() != "attribute_statement" || strings.Trim(prefix, " \t") != "" {
			return
		}
		key, value := header.ChildByFieldName("name"), header.ChildByFieldName("value")
		if key == nil || value == nil || key.Kind() != "identifier" || value.Kind() != "string_literal" || len(named(header)) != 2 || !strings.EqualFold(atom(key, m.Source).Text, "VB_Name") {
			return
		}
		if !keywordPrefix(text[header.StartByte():key.StartByte()], "Attribute") || strings.Trim(text[key.EndByte():value.StartByte()], " \t") != "=" {
			return
		}
		// The grammar accepts attributes outside headers and does not impose
		// line boundaries. Restrict this experiment to one physical line.
		tail, _, terminated := strings.Cut(text[header.EndByte():], "\n")
		if !terminated || strings.Trim(tail, " \t\r") != "" || strings.ContainsAny(atom(header, m.Source).Text, "\r\n") {
			return
		}
		literal := atom(value, m.Source).Text
		if len(literal) < 2 || literal[0] != '"' || literal[len(literal)-1] != '"' {
			return
		}
		spelling := literal[1 : len(literal)-1]
		// Establish the quoted identifier independently of the module-name
		// length rule. The project checker reports a proved 4.2 length breach
		// at this original token instead of losing its identity as unknown.
		// Above the first slice's 255-character gate, retain only Latin
		// spelling evidence for the independent module length check. No
		// reserved identifier is that long; binding still uses its old gates.
		if !syntax.IsPlainIdentifier(spelling) && !(len(spelling) > 255 && syntax.HasLatinNameSpelling(spelling)) {
			return
		}
		count := 0
		pending := []*sitter.Node{root}
		for len(pending) > 0 {
			n := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if n.Kind() == "attribute_statement" {
				if k := n.ChildByFieldName("name"); k != nil && strings.EqualFold(atom(k, m.Source).Text, "VB_Name") {
					count++
				}
			}
			for i := range n.ChildCount() {
				pending = append(pending, n.Child(i))
			}
		}
		if count != 1 {
			return
		}
		headerSpan := atom(header, m.Source).Span
		// Consume only a separately normalized header. A layout coverage hole
		// must never be repaired by filtering the original source text.
		if !slices.ContainsFunc(m.Items, func(item syntax.Item) bool { return item.Span == headerSpan }) {
			return
		}
		span, _ := m.Source.Span(int(value.StartByte())+1, int(value.EndByte())-1)
		name = syntax.Atom{Text: spelling, Span: span}
		m.Items = slices.DeleteFunc(m.Items, func(item syntax.Item) bool { return item.Span == headerSpan })
	})
	return m, name, err
}
