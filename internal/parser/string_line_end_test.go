package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// ST01: this is a pinned CST discrepancy, not a VBA rejection expectation.
// MS-VBAL 3.3.4 explicitly includes LINE-END as a STRING terminator.
// See docs/design/m1-string-line-end-study.md for independent expectations.
func TestStringLineEndRecoveryEvidence(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, prefix := range []string{"", "\ufeff' 日本語😀\n"} {
			text := strings.ReplaceAll(prefix+"Option Explicit\nSub Main()\nDim s As String\ns = \"open\nEnd Sub\n", "\n", nl)
			doc := parse(t, text)
			snapshot, err := doc.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			var token syntax.Atom
			err = doc.Read(func(root *sitter.Node, _ string) {
				pending := []*sitter.Node{root}
				for len(pending) > 0 {
					n := pending[len(pending)-1]
					pending = pending[:len(pending)-1]
					if n.Kind() == "frm_quoted_property_text" {
						token = atom(n, snapshot)
					}
					for i := range n.ChildCount() {
						pending = append(pending, n.Child(i))
					}
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			module, err := doc.Syntax()
			doc.Close()
			if err != nil {
				t.Fatal(err)
			}
			start, end := token.Span.Bounds()
			want := strings.Index(text, `"open`)
			if token.Text != `"open` || start != want || end != want+5 || token.Span.Source() != snapshot || snapshot.Text() != text {
				t.Fatalf("original recovery token after Close: %+v [%d,%d)", token, start, end)
			}
			if len(module.Recovery) != 1 || len(module.Items) != 2 || module.Items[1].Kind != syntax.Unknown {
				t.Fatalf("recovered procedure became known: %+v", module)
			}
			g := module.Recovery[0]
			a, b := g.Span.Bounds()
			if g.Code != RecoveryError || g.Kind != diagnostic.Incomplete || g.Reason != diagnostic.Unverified || g.Span.Source() != snapshot || text[a:b] != `s = "open` {
				t.Fatalf("recovery gained violation evidence or lost original span: %+v", g)
			}
		}
	}
}
