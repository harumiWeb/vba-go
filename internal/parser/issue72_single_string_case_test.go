package parser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/testfixture"
)

func issue72ParserFixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "compile", "testdata", "issue72-single-string-case.bas"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func issue72ClosedSyntax(t *testing.T, text string) (syntax.Module, source.Snapshot) {
	t.Helper()
	doc := parse(t, text)
	snapshot, err := doc.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	module, err := doc.Syntax()
	doc.Close()
	if err != nil {
		t.Fatal(err)
	}
	if module.Source != snapshot || module.Source.Text() != text {
		t.Fatal("normalized module lost original snapshot after Close")
	}
	return module, snapshot
}

func TestIssue72SingleStringCaseClosedSyntax(t *testing.T) {
	original := issue72ParserFixture(t)
	const quoted = "\"日本😀\"\"A\""
	utf := testfixture.ReplaceOnce(t, original, "Case \"A\"", "Case "+quoted)
	utf = testfixture.ReplaceOnce(t, utf, "Select Case mark", "' 日本語😀 \"comment text\"\nSelect Case mark")
	utf = strings.ReplaceAll(utf, "\n", "\r\n")
	empty := testfixture.ReplaceOnce(t, original, "Case \"A\"", "Case \"\"")
	for _, tc := range []struct{ name, text, token string }{
		{"original", original, "\"A\""}, {"utf8-crlf", utf, quoted}, {"empty", empty, "\"\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module, s := issue72ClosedSyntax(t, tc.text)
			if len(module.Recovery) != 0 || !module.TokenInventoryComplete || len(module.StringDateTokens) != 1 ||
				len(module.Items) != 2 || module.Items[1].Kind != syntax.Function {
				t.Fatalf("unexpected recovery, token inventory or procedure: %+v", module)
			}
			from := strings.Index(tc.text, "Select Case mark")
			to := strings.Index(tc.text, "End Select") + len("End Select")
			want, err := s.Span(from, to)
			if err != nil {
				t.Fatal(err)
			}
			body := module.Items[1].Body
			if len(body) != 3 || body[0].Kind != syntax.Local || body[1].Value.Text != "Trim$(row)" ||
				body[2].Span != want || syntax.UnverifiedScope(body[2]) {
				t.Fatalf("expected declaration, initializer and a single closed Select: %+v", body)
			}
			tokenStart := strings.Index(tc.text, "Case "+tc.token) + len("Case ")
			literal, err := s.Span(tokenStart, tokenStart+len(tc.token))
			if err != nil {
				t.Fatal(err)
			}
			if got := module.StringDateTokens[0]; got != (syntax.Atom{Text: tc.token, Span: literal}) {
				t.Fatalf("wrong Case token or source identity: %+v", got)
			}
			site := func(spelling string, at int) syntax.Atom {
				t.Helper()
				span, err := s.Span(at, at+len(spelling))
				if err != nil || tc.text[at:at+len(spelling)] != spelling {
					t.Fatalf("missing %q at %d: %v", spelling, at, err)
				}
				return syntax.Atom{Text: spelling, Span: span}
			}
			stmt := body[2]
			if stmt.Kind != syntax.SingleCase || stmt.Condition != nil || stmt.Case == nil ||
				stmt.Case.Selector != site("mark", from+len("Select Case ")) ||
				stmt.Case.Header != site("Case "+tc.token, tokenStart-len("Case ")) ||
				stmt.Case.Literal != module.StringDateTokens[0] ||
				stmt.Else != site("Case Else", strings.Index(tc.text, "Case Else")) ||
				stmt.End != site("End Select", to-len("End Select")) {
				t.Fatalf("lost original Select sites: %+v", stmt)
			}
			for i, items := range [][]syntax.Item{stmt.Body, stmt.Alternative} {
				rhs := []string{"3", "7"}[i]
				line := "Score = " + rhs
				at := strings.Index(tc.text, line)
				if len(items) != 1 || items[0].Kind != syntax.Assignment || items[0].Span != site(line, at).Span ||
					items[0].Name != site("Score", at) || items[0].Value != site(rhs, at+len("Score = ")) {
					t.Fatalf("branch %d lost original sites: %+v", i, items)
				}
			}
			if tc.name == "original" && (from != 104 || to != 170 || tokenStart != 126) {
				t.Fatalf("original positions drifted: Select [%d,%d), literal at %d", from, to, tokenStart)
			}
		})
	}
}

func TestIssue72SingleStringCaseClosedShapeRejection(t *testing.T) {
	original := issue72ParserFixture(t)
	for _, tc := range []struct{ name, old, replacement string }{
		{"case-list", "Case \"A\"", "Case \"A\", \"L\""},
		{"multiple-case", "Case Else", "Case \"L\"\nScore = 5\nCase Else"},
		{"nonliteral-case", "Case \"A\"", "Case mark"},
		{"numeric-case", "Case \"A\"", "Case 1"},
		{"empty-else-body", "Score = 7\n", ""},
		{"branch-exit", "Score = 3", "Score = 3\nExit Function"},
		{"branch-call", "Score = 3", "Call Touch()\nScore = 3"},
		{"byref-call-case", "Score = 3", "Call Touch(k)\nScore = 3"},
		{"byref-call-else", "Score = 7", "Call Touch(k)\nScore = 7"},
		{"direct-value-call", "Score = 3", "Score = Len(row)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := testfixture.ReplaceOnce(t, original, tc.old, tc.replacement)
			moduleItems, prefixItems := 2, 2
			switch tc.name {
			case "numeric-case":
				text = testfixture.ReplaceOnce(t, text, "Dim mark As String\nmark = Trim$(row)", "Dim mark As Long\nmark = 1")
			case "branch-call":
				text += "Private Sub Touch()\nEnd Sub\n"
				moduleItems++
			case "byref-call-case", "byref-call-else":
				text = testfixture.ReplaceOnce(t, text, "Dim mark As String", "Dim k As Long\nDim mark As String")
				text += "Private Sub Touch(ByRef v As Long)\nv = 8\nEnd Sub\n"
				moduleItems++
				prefixItems++
			}
			module, s := issue72ClosedSyntax(t, text)
			if len(module.Recovery) != 0 || !module.TokenInventoryComplete ||
				len(module.Items) != moduleItems || module.Items[1].Kind != syntax.Function {
				t.Fatalf("negative must exercise closed CST rather than recovery: %+v", module)
			}
			start := strings.Index(text, "Select Case mark")
			end := strings.Index(text, "End Select") + len("End Select")
			span, err := s.Span(start, end)
			if err != nil {
				t.Fatal(err)
			}
			body := module.Items[1].Body
			if len(body) != prefixItems+1 || body[prefixItems].Span != span || !syntax.UnverifiedScope(body[prefixItems]) {
				t.Fatalf("unsupported region lost its scope gap or leaked children: %+v", body)
			}
		})
	}

	t.Run("recovery", func(t *testing.T) {
		text := testfixture.ReplaceOnce(t, original, "Score = 3", "Score =")
		module, _ := issue72ClosedSyntax(t, text)
		if len(module.Recovery) == 0 || module.TokenInventoryComplete {
			t.Fatalf("recovered branch acquired complete token evidence: %+v", module)
		}
	})
}
