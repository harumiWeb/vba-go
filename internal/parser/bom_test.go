package parser

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

func TestLeadingBOMOriginalSnapshot(t *testing.T) {
	// Independent byte expectations: EF BB BF occupies [0,3), Option has
	// 15 bytes, LF one byte. The marker is retained even though CST skips it.
	const text = "\ufeffOption Explicit\nSub Work()\nEnd Sub\n"
	snapshot, err := source.NewSnapshot(text)
	if err != nil {
		t.Fatal(err)
	}
	d, err := ParseStandardModuleSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	err = d.Read(func(root *sitter.Node, original string) {
		first := root.NamedChild(0)
		point := first.StartPosition()
		if original != text || root.HasError() || first.Kind() != "option_statement" || first.StartByte() != 3 || first.EndByte() != 18 || point.Row != 0 || point.Column != 3 {
			t.Fatalf("BM01 CST: %q %s bytes[%d,%d) point=%+v", original, root.ToSexp(), first.StartByte(), first.EndByte(), point)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	m, err := d.Syntax()
	if err != nil || m.Source != snapshot || m.Source.Text() != text || len(m.Recovery) != 0 {
		t.Fatalf("BM01 source ownership: %+v %v", m, err)
	}
}

func TestBOMIsNotGeneralWhitespace(t *testing.T) {
	for _, text := range []string{"\ufeff\ufeffOption Explicit\n", "Option\ufeff Explicit\n", " \ufeffOption Explicit\n"} {
		d, err := ParseStandardModule(text)
		if err != nil {
			t.Fatal(err)
		}
		m, err := d.Syntax()
		d.Close()
		if err != nil || len(m.Recovery) == 0 || m.Source.Text() != text {
			t.Fatalf("BM05 marker was erased or repaired: %+v %v", m, err)
		}
	}
}
