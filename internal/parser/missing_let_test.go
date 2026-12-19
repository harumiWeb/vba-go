package parser

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestMissingLetExpressionEvidence(t *testing.T) {
	for _, marker := range []string{"Let ", ""} {
		for _, nl := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\ufeff"} {
				text := bom + strings.ReplaceAll("' 日本語😀\nOption Explicit\nPublic Sub Work()\nDim x As Long\n"+marker+"x =\nEnd Sub\n", "\n", nl)
				doc := parse(t, text)
				err := doc.Read(func(root *sitter.Node, _ string) {
					proc := named(root)[1]
					body := proc.ChildByFieldName("body")
					let := named(body)[1]
					rhs := let.ChildByFieldName("right")
					wantKind := "assignment_statement"
					if marker != "" {
						wantKind = "let_statement"
					}
					if let.Kind() != wantKind || rhs == nil || !rhs.IsMissing() || let.Child(1).Kind() != "=" || atom(let, doc.source).Text != marker+"x =" {
						t.Fatalf("pinned recovery shape changed: %s", root.ToSexp())
					}
				})
				if err != nil {
					t.Fatal(err)
				}
				m, err := doc.Syntax()
				doc.Close()
				if err != nil {
					t.Fatal(err)
				}
				if len(m.MissingLetExpressions) != 1 || len(m.Recovery) != 1 || len(m.Items) != 2 || m.Items[1].Kind != syntax.Unknown {
					t.Fatalf("fact/recovery/Unknown separation lost: %+v", m)
				}
				a, b := m.MissingLetExpressions[0].Bounds()
				want := strings.Index(text, marker+"x =") + len(marker+"x =")
				if a != want || b != want || m.MissingLetExpressions[0].Source() != m.Source || m.Source.Text() != text || m.Recovery[0].Code != RecoveryMissing || m.Recovery[0].Kind != diagnostic.Incomplete || m.Recovery[0].Reason != diagnostic.Unverified || m.Recovery[0].Span != m.MissingLetExpressions[0] {
					t.Fatalf("original missing site after Close lost: %+v", m)
				}
			}
		}
	}
}
