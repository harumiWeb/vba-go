package compile

import (
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// A local association view, never a rewrite of the normalized call. The parser
// owns syntax evidence; the ordinary namespace and placement gates still apply.
func mixedLiteralCall(d moduleDeclarations, call syntax.Item) (syntax.Item, syntax.NamedStringCandidate) {
	if call.ArgumentsKnown || call.Kind != syntax.SimpleValueCall || call.Qualifier != (syntax.Atom{}) {
		return call, syntax.NamedStringCandidate{}
	}
	var found syntax.NamedStringCandidate
	for _, c := range d.literalCandidates {
		if c.Call.Span != call.Span {
			continue
		}
		if found.Count != 0 {
			return call, syntax.NamedStringCandidate{}
		}
		found = c
	}
	c := found
	if c.Count < 1 || c.Count > 3 || c.Member != call.Name || !caseSites(call.Span, c.Member, c.Open, c.Close) ||
		c.Open.Text != "(" || c.Close.Text != ")" || strings.ContainsAny(c.Call.Text, "\r\n") {
		return call, syntax.NamedStringCandidate{}
	}
	src := call.Span.Source()
	from, to := call.Span.Bounds()
	if !longLocalToken(src, c.Call, from, to) {
		return call, syntax.NamedStringCandidate{}
	}
	_, cursor := c.Open.Span.Bounds()
	closeStart, closeEnd := c.Close.Span.Bounds()
	if closeEnd != to {
		return call, syntax.NamedStringCandidate{}
	}
	var args []syntax.Argument
	literals := 0
	for i := 0; i < c.Count; i++ {
		a := c.Actuals[i]
		if a.Kind != syntax.NameExpression && a.Kind != syntax.StringExpression ||
			!longLocalToken(src, a.Site, cursor, closeStart) {
			return call, syntax.NamedStringCandidate{}
		}
		start, end := a.Site.Span.Bounds()
		if !candidateSpace(src, cursor, start) {
			return call, syntax.NamedStringCandidate{}
		}
		cursor = start
		if a.Label != (syntax.Atom{}) {
			if !syntax.IsPlainIdentifier(a.Label.Text) || !longLocalToken(src, a.Label, cursor, end) {
				return call, syntax.NamedStringCandidate{}
			}
			_, cursor = a.Label.Span.Bounds()
			assignStart, assignEnd := a.Assign.Span.Bounds()
			if a.Assign.Text != ":=" || !longLocalToken(src, a.Assign, cursor, end) || !candidateSpace(src, cursor, assignStart) {
				return call, syntax.NamedStringCandidate{}
			}
			cursor = assignEnd
		} else if a.Assign != (syntax.Atom{}) {
			return call, syntax.NamedStringCandidate{}
		}
		valueStart, valueEnd := a.Value.Span.Bounds()
		if !longLocalToken(src, a.Value, cursor, end) || !candidateSpace(src, cursor, valueStart) || valueEnd != end {
			return call, syntax.NamedStringCandidate{}
		}
		if a.Kind == syntax.StringExpression {
			if a.Label == (syntax.Atom{}) || !slices.Contains(d.stringTokens, a.Value) {
				return call, syntax.NamedStringCandidate{}
			}
			if _, ok := decodeStringLiteral(a.Value.Text); !ok {
				return call, syntax.NamedStringCandidate{}
			}
			literals++
		} else if !syntax.IsPlainIdentifier(a.Value.Text) {
			return call, syntax.NamedStringCandidate{}
		}
		args = append(args, syntax.Argument{Label: a.Label, Value: a.Value})
		cursor = end
		if i+1 < c.Count {
			separatorStart, separatorEnd := a.Separator.Span.Bounds()
			if a.Separator.Text != "," || !longLocalToken(src, a.Separator, cursor, closeStart) || !candidateSpace(src, cursor, separatorStart) {
				return call, syntax.NamedStringCandidate{}
			}
			cursor = separatorEnd
		} else if a.Separator != (syntax.Atom{}) {
			return call, syntax.NamedStringCandidate{}
		}
	}
	if literals != 1 || !candidateSpace(src, cursor, closeStart) {
		return call, syntax.NamedStringCandidate{}
	}
	call.ArgumentsKnown, call.Arguments = true, args
	return call, c
}

// This checks only gaps between already retained CST tokens. It does not parse
// a call or invent tokens from an opaque source string.
func candidateSpace(src source.Snapshot, from, to int) bool {
	return from <= to && from >= 0 && to <= len(src.Text()) && strings.Trim(src.Text()[from:to], " \t") == ""
}

func mixedLiteralFamily(d moduleDeclarations, call syntax.Item) bool {
	if len(call.Arguments) < 1 || len(call.Arguments) > 3 {
		return false
	}
	count := 0
	for _, a := range call.Arguments {
		if a.Group != nil || a.Expression != nil || a.Omitted != (syntax.Atom{}) {
			return false
		}
		if syntax.IsPlainIdentifier(a.Value.Text) {
			continue
		}
		if _, ok := decodeStringLiteral(a.Value.Text); !ok || strings.ContainsAny(a.Value.Text, "\r\n") || !slices.Contains(d.stringTokens, a.Value) {
			return false
		}
		count++
	}
	return count == 1
}

// Immutable byte string of UTF-16 units, including zero length. Unlike a slice
// this can be independently copied and compared as part of the source witness.
func mixedDecoded(text string) (string, bool) {
	units, ok := decodeStringLiteral(text)
	if !ok {
		return "", false
	}
	b := make([]byte, 0, 2*len(units))
	for _, u := range units {
		b = append(b, byte(u), byte(u>>8))
	}
	return string(b), true
}

func (a mixedActual) sourceType() string {
	if a.kind == syntax.StringExpression {
		return "String"
	}
	return executionTypeName(a.decl.typ.Text)
}

func (a mixedActual) validOrigin() bool {
	if a.kind == syntax.StringExpression {
		decoded, ok := mixedDecoded(a.value.Text)
		return ok && a.decl == (longLocalDeclaration{}) && a.site == a.value.Span && a.decoded == decoded
	}
	return a.kind == syntax.NameExpression && a.decoded == "" &&
		caseSites(a.site, a.decl.name, a.decl.typ) && strings.EqualFold(a.decl.name.Text, a.value.Text)
}
