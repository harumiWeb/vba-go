package parser

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// The pinned grammar's unqualified identifier branch, rather than a binder
// source-text heuristic, bounds the single type-expression form in ET01/13.
func TestSimpleTypeIdentifierShape(t *testing.T) {
	for _, tc := range []struct {
		typ    string
		simple bool
	}{
		{"ExternalType", true}, {"eXternalType", true},
		{"Library.ExternalType", false}, {"ExternalType()", false},
		{"ExternalType * 8", false}, {"New ExternalType", false},
		{"外部型", false}, {"Long", false}, {"Object", false},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			doc := parse(t, "Option Explicit\nSub Calculate()\nDim x As "+tc.typ+"\nEnd Sub\n")
			var shape bool
			if err := doc.Read(func(root *sitter.Node, _ string) {
				walk(root, func(n *sitter.Node) {
					if n.Kind() == "type_expression" && n.NamedChildCount() == 1 && n.NamedChild(0).Kind() == "identifier" && n.StartByte() == n.NamedChild(0).StartByte() && n.EndByte() == n.NamedChild(0).EndByte() {
						shape = true
					}
				})
			}); err != nil {
				t.Fatal(err)
			}
			module, err := doc.Syntax()
			if err != nil {
				t.Fatal(err)
			}
			doc.Close()
			var simple bool
			for _, proc := range module.Items {
				for _, local := range proc.Body {
					if local.Kind == syntax.Local && local.SimpleType {
						simple = true
						start, end := local.Type.Span.Bounds()
						if local.Type.Text != tc.typ || local.Type.Span.Source() != module.Source || module.Source.Text()[start:end] != tc.typ {
							t.Fatal("Type atom lost exact spelling or snapshot ownership after Close")
						}
					}
				}
			}
			if simple != tc.simple || simple && !shape {
				t.Fatalf("copied simple=%v, CST identifier branch=%v; expected simple=%v", simple, shape, tc.simple)
			}
		})
	}
}
