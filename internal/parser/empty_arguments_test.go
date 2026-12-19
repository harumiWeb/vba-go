package parser

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestEmptyPositionalCSTObservation(t *testing.T) {
	for _, tc := range []struct {
		actuals, children string
		recovery          bool
	}{
		{",2)", "( , number_literal )", false},
		{"1)", "( number_literal )", false},
		{",second:=2)", "( , named_argument )", false},
		{",first:=2)", "( , named_argument )", false},
		{"first:=1,,2)", "( named_argument , , number_literal )", false},
		{"1,)", "( number_literal , )", false},
		{",)", "( , )", false},
		{",,2)", "( , , number_literal )", false},
		{"1,,2)", "( number_literal , , number_literal )", false},
		{",second:=)", "", true},
		{",2", "", true},
	} {
		statement := "Call Provider.Work(" + tc.actuals
		d := parse(t, "Option Explicit\nSub Entry()\n"+statement+"\nEnd Sub\n")
		if err := d.Read(func(root *sitter.Node, text string) {
			t.Logf("%s recovery=%v tree=%s", statement, root.HasError(), root.ToSexp())
			if root.HasError() != tc.recovery {
				t.Fatalf("EP05 recovery=%v, want %v", root.HasError(), tc.recovery)
			}
			found := false
			walk(root, func(n *sitter.Node) {
				if n.Kind() == "argument_list" {
					found = true
					var kinds []string
					for i := range n.ChildCount() {
						c := n.Child(i)
						kinds = append(kinds, c.Kind())
						t.Logf("child %s [%d,%d) missing=%v error=%v text=%q", c.Kind(), c.StartByte(), c.EndByte(), c.IsMissing(), c.IsError(), text[c.StartByte():c.EndByte()])
					}
					if tc.children != "" && !slices.Equal(kinds, strings.Fields(tc.children)) {
						t.Fatalf("EP01/05 CST children=%v, want %s", kinds, tc.children)
					}
				}
			})
			if !found && !tc.recovery {
				t.Fatal("EP01 argument list missing")
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEmptyPositionalDetached(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, actuals := range []string{",2", ",second:=2", " , 2", "1,", ",", ",,2", "1,,2"} {
			text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Entry()\nCall Provider.Work("+actuals+")\nEnd Sub\n", "\n", nl)
			d := parse(t, text)
			m, err := d.Syntax()
			d.Close()
			if err != nil || len(m.Recovery) != 0 || len(m.Items) != 2 || len(m.Items[1].Body) != 1 {
				t.Fatalf("EP07 detached call: %+v %v", m, err)
			}
			call := m.Items[1].Body[0]
			if call.ArgumentsKnown != (actuals != "1," && actuals != ",") {
				t.Fatalf("EP05 trailing comma certainty: %+v", call)
			}
			if !call.ArgumentsKnown {
				continue
			}
			for _, a := range call.Arguments {
				if a.Omitted.Span.HasLocation() && (a.Value.Span.HasLocation() || a.Label.Span.HasLocation() || a.Omitted.Text != ",") {
					t.Fatalf("EP08 omitted expression invented: %+v", a)
				}
				for _, atom := range []syntax.Atom{a.Label, a.Value, a.Omitted} {
					if !atom.Span.HasLocation() {
						continue
					}
					start, end := atom.Span.Bounds()
					if atom.Span.Source() != m.Source || text[start:end] != atom.Text {
						t.Fatalf("EP07 copied original token: %+v", atom)
					}
				}
			}
		}
	}
}
