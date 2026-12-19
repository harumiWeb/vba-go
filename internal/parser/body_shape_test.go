package parser

import (
	"strings"
	"testing"
)

const shapeBody = "Option Explicit\nPublic Sub Probe()\nDim x As Long\nx = 1\nEnd Sub\n"

func TestBodyShapeOwnsEveryByte(t *testing.T) {
	for _, text := range []string{shapeBody, "\ufeff\n\t" + strings.ReplaceAll(shapeBody, "\n", "\r\n") + "  ", strings.ReplaceAll(shapeBody, "\n", " '日本語\n")} {
		d, err := ParseStandardModule(text)
		if err != nil {
			t.Fatal(err)
		}
		shape, err := d.StandardModuleBodyShape()
		if err != nil {
			t.Fatal(err)
		}
		snapshot, _ := d.Snapshot()
		d.Close()
		if !shape.Complete || len(shape.Pending) != 0 {
			t.Fatalf("complete shape expected for %q: %+v", text, shape)
		}
		cursor := 0
		for _, p := range shape.Parts {
			start, end := p.Span.Bounds()
			if start != cursor || end <= start || p.Span.Source() != snapshot {
				t.Fatalf("byte partition/lifetime: %+v", p)
			}
			cursor = end
		}
		if cursor != len(text) {
			t.Fatal("unclassified original bytes")
		}
		if _, err := d.StandardModuleBodyShape(); err != ErrClosed {
			t.Fatal("closed document accepted")
		}
	}
}

// Closed shape rejects every insertion of a colon, continuation, unclassified
// control byte or extra statement, including tokens the normalizer may drop.
func TestBodyShapeRejectsInsertedTokensAndLayout(t *testing.T) {
	for _, insert := range []string{":", "\v", "\ufeff", " _\n", "Stop\n"} {
		for i := 0; i <= len(shapeBody); i++ {
			text := shapeBody[:i] + insert + shapeBody[i:]
			d, err := ParseStandardModule(text)
			if err != nil {
				t.Fatal(err)
			}
			shape, err := d.StandardModuleBodyShape()
			d.Close()
			if err != nil {
				t.Fatal(err)
			}
			if insert == "\ufeff" && i == 0 {
				continue
			}
			if shape.Complete || len(shape.Pending) == 0 {
				t.Fatalf("insertion %q at %d escaped closed coverage", insert, i)
			}
		}
	}
}
