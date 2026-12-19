package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// HeaderAttribute is an owned syntactic observation, not an effective module
// property. The caller must retain duplicates and unknown value forms.
type HeaderAttribute struct {
	Name, Value syntax.Atom
	Span        source.Span
}

// HeaderAttributes reads a limited, physical-line header in the original source.
// complete describes only this syntactic scan, not module validity or defaults.
// Recovery, continued comments, non-line attributes and attributes after the
// body starts make the scan incomplete. Strings/comments are never attributes.
func (d *Document) HeaderAttributes() (attributes []HeaderAttribute, complete bool, err error) {
	err = d.Read(func(root *sitter.Node, text string) {
		if root.HasError() {
			return
		}
		if _, found := continuedComment(root, d.source); found {
			return
		}
		complete = true
		body := false
		for _, n := range named(root) {
			if n.Kind() == "comment" {
				continue
			}
			if n.Kind() != "attribute_statement" {
				body = true
				continue
			}
			if body {
				complete = false
				continue
			}
			start, end := int(n.StartByte()), int(n.EndByte())
			lineStart := strings.LastIndexByte(text[:start], '\n') + 1
			prefix := text[lineStart:start]
			if lineStart == 0 {
				prefix = strings.TrimPrefix(prefix, "\ufeff")
			}
			tail, _, _ := strings.Cut(text[end:], "\n")
			key, value := n.ChildByFieldName("name"), n.ChildByFieldName("value")
			if key == nil || value == nil || key.Kind() != "identifier" || len(named(n)) != 2 ||
				strings.Trim(prefix, " \t") != "" || strings.Trim(tail, " \t\r") != "" ||
				strings.ContainsAny(text[start:end], "\r\n") ||
				!keywordPrefix(text[start:key.StartByte()], "Attribute") ||
				strings.Trim(text[key.EndByte():value.StartByte()], " \t") != "=" {
				complete = false
				continue
			}
			attributes = append(attributes, HeaderAttribute{atom(key, d.source), atom(value, d.source), atom(n, d.source).Span})
		}
	})
	return
}
