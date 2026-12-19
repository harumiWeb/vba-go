package parser

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

func fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/Arithmetic.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func parse(t *testing.T, source string) *Document {
	t.Helper()
	doc, err := ParseStandardModule(source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(doc.Close)
	return doc
}

// Walk all children: missing tokens can be anonymous and must not be hidden by
// a traversal restricted to named children.
func walk(node *sitter.Node, fn func(*sitter.Node)) {
	fn(node)
	for i := range node.ChildCount() {
		walk(node.Child(i), fn)
	}
}

func TestStandardModuleCST(t *testing.T) {
	source := fixture(t)
	doc := parse(t, source)
	err := doc.Read(func(root *sitter.Node, text string) {
		if text != source || root.Kind() != "source_file" || root.HasError() {
			t.Fatalf("unexpected source/root: %s", root.ToSexp())
		}
		var top []string
		var function *sitter.Node
		for i := range root.NamedChildCount() {
			child := root.NamedChild(i)
			if child.Kind() != "newline" {
				top = append(top, child.Kind())
			}
			if child.Kind() == "function_declaration" {
				function = child
			}
		}
		want := []string{"attribute_statement", "option_statement", "const_declaration", "sub_declaration", "sub_declaration", "function_declaration"}
		if !slices.Equal(top, want) {
			t.Fatalf("top-level nodes = %v, want %v", top, want)
		}
		counts := map[string]int{}
		walk(root, func(n *sitter.Node) { counts[n.Kind()]++ })
		for kind, count := range map[string]int{"variable_declaration": 2, "assignment_statement": 3, "call_statement": 1, "parameter_list": 3} {
			if counts[kind] != count {
				t.Errorf("%s count = %d, want %d", kind, counts[kind], count)
			}
		}
		name := function.ChildByFieldName("name")
		if name == nil || name.Utf8Text([]byte(text)) != "Add" {
			t.Fatalf("function name field = %v", name)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRecovery(t *testing.T) {
	for _, tc := range []struct{ name, source, missingKind string }{
		{"missing-end", "Sub Broken()\n    Dim value As Long\n", ""},
		{"missing-expression", "Sub Broken()\n    value =\nEnd Sub\n", "identifier"},
		{"missing-parameter-close", "Sub Broken(ByVal value As Long\nEnd Sub\n", ")"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parse(t, tc.source)
			if err := doc.Read(func(root *sitter.Node, source string) {
				t.Log(root.ToSexp())
				if !root.HasError() {
					t.Fatalf("expected recovery: %s", root.ToSexp())
				}
				issues := 0
				foundExpected := false
				walk(root, func(n *sitter.Node) {
					if tc.missingKind == "" && n.IsError() || tc.missingKind != "" && n.IsMissing() && n.Kind() == tc.missingKind {
						foundExpected = true
					}
					if n.IsError() || n.IsMissing() {
						issues++
						if n.StartByte() > n.EndByte() || n.EndByte() > uint(len(source)) {
							t.Errorf("recovery node range [%d,%d) outside source", n.StartByte(), n.EndByte())
						}
					}
				})
				if issues == 0 {
					t.Fatal("HasError without an ERROR or missing node")
				}
				if !foundExpected {
					t.Errorf("expected ERROR (empty kind) or missing token kind %q", tc.missingKind)
				}
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSourcePositionsAndLifetime(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		t.Run(map[string]string{"\n": "LF", "\r\n": "CRLF"}[newline], func(t *testing.T) {
			source := "Sub Main()" + newline + "    value = \"結果😀\": other = 1" + newline + "End Sub" + newline
			doc := parse(t, source)
			var copied string
			var start, end uint
			var point sitter.Point
			if err := doc.Read(func(root *sitter.Node, text string) {
				if root.HasError() || root.StartByte() != 0 || root.EndByte() != uint(len(source)) {
					t.Fatalf("unexpected source range or recovery: %s", root.ToSexp())
				}
				walk(root, func(n *sitter.Node) {
					if n.Kind() == "identifier" && n.Utf8Text([]byte(text)) == "other" {
						start, end = n.StartByte(), n.EndByte()
						point = n.StartPosition()
						copied = text[start:end]
					}
				})
			}); err != nil {
				t.Fatal(err)
			}
			doc.Close()
			doc.Close()
			wantStart := strings.Index(source, "other")
			wantColumn := len("    value = \"結果😀\": ")
			if copied != "other" || start != uint(wantStart) || end != uint(wantStart+len("other")) || point.Row != 1 || point.Column != uint(wantColumn) {
				t.Fatalf("copied=%q range=[%d,%d) point=%+v; want start=%d column=%d", copied, start, end, point, wantStart, wantColumn)
			}
			called := false
			if err := doc.Read(func(*sitter.Node, string) { called = true }); !errors.Is(err, ErrClosed) || called {
				t.Fatalf("Read after Close: err=%v callback called=%v", err, called)
			}
		})
	}
}

func TestEmptyModule(t *testing.T) {
	doc := parse(t, "")
	if err := doc.Read(func(root *sitter.Node, source string) {
		if root.Kind() != "source_file" || root.HasError() || root.EndByte() != 0 || source != "" {
			t.Fatalf("unexpected empty module: %s", root.ToSexp())
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRejectNonUTF8(t *testing.T) {
	if doc, err := ParseStandardModule(string([]byte{0xff})); err == nil || doc != nil {
		t.Fatalf("non-UTF-8 returned doc=%v err=%v", doc, err)
	}
}
