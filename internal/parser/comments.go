package parser

import (
	"unicode"
	"unicode/utf8"

	"github.com/harumiWeb/vba-go/internal/source"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// continuedComment detects a boundary the pinned grammar does not represent.
// It inspects only CST comment tokens, never searches arbitrary source for code
// or attempts to reconstruct the comment's logical extent. MS-VBAL 3.2.2/3.3.1
// permits whitespace + underscore + line-terminator inside comment-body.
func continuedComment(root *sitter.Node, s source.Snapshot) (source.Span, bool) {
	pending := []*sitter.Node{root}
	for len(pending) > 0 {
		n := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if n.Kind() == "comment" && commentBoundaryIncomplete(atom(n, s).Text, s.Text()[n.EndByte():]) {
			return atom(n, s).Span, true
		}
		for i := int(n.ChildCount()) - 1; i >= 0; i-- {
			pending = append(pending, n.Child(uint(i)))
		}
	}
	return source.Span{}, false
}

func commentBoundaryIncomplete(text, following string) bool {
	start := 0
	for i, r := range text {
		if lineTerminator(r) {
			if continuationSuffix(text[start:i]) {
				return true
			}
			start = i + utf8.RuneLen(r)
		}
	}
	r, _ := utf8.DecodeRuneInString(following)
	return lineTerminator(r) && continuationSuffix(text[start:])
}

func lineTerminator(r rune) bool {
	return r == '\r' || r == '\n' || r == '\u2028' || r == '\u2029'
}

func continuationSuffix(text string) bool {
	if len(text) < 2 || text[len(text)-1] != '_' {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(text[:len(text)-1])
	// Unicode Zs includes the spec's most-Unicode-class-Zs. Without a
	// code-page profile, conservatively retain uncertainty for the CP2 subset
	// too; this is not a claim that every such spelling is a continuation.
	return r == '\t' || r == '\x19' || r == ' ' || unicode.Is(unicode.Zs, r)
}
