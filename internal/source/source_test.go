package source_test

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

func TestSnapshotIdentity(t *testing.T) {
	a, err := source.NewSnapshot("same")
	if err != nil {
		t.Fatal(err)
	}
	b, err := source.NewSnapshot("same")
	if err != nil {
		t.Fatal(err)
	}
	copyOfA := a
	if a == b || copyOfA != a || !a.IsValid() {
		t.Fatal("identity must distinguish equal inputs and survive handle copies")
	}
	first, _ := a.Span(0, 4)
	second, _ := b.Span(0, 4)
	if first == second || first.Source() != a || second.Source() != b {
		t.Fatal("equal offsets from different snapshots must remain distinct")
	}
}

func TestByteRanges(t *testing.T) {
	for _, text := range []string{"", "a", "結果😀\r\nx"} {
		snapshot, err := source.NewSnapshot(text)
		if err != nil {
			t.Fatal(err)
		}
		// Enumerate every byte boundary, including inside multibyte UTF-8 and
		// CRLF: this contract validates raw byte ranges, not character indices.
		for start := range len(text) + 1 {
			for end := start; end <= len(text); end++ {
				span, err := snapshot.Span(start, end)
				if err != nil {
					t.Fatal(err)
				}
				a, b := span.Bounds()
				if !span.HasLocation() || span.Source() != snapshot || a != start || b != end {
					t.Fatalf("range [%d,%d): %+v", start, end, span)
				}
			}
		}
		for _, bounds := range [][2]int{{-1, 0}, {0, -1}, {1, 0}, {0, len(text) + 1}, {len(text) + 1, len(text) + 1}} {
			if span, err := snapshot.Span(bounds[0], bounds[1]); err == nil || span.HasLocation() {
				t.Fatalf("accepted invalid bounds %v for %q", bounds, text)
			}
		}
		if snapshot.Text() != text {
			t.Fatal("snapshot text was normalized")
		}
	}
}

func TestNoLocationAndInvalidInput(t *testing.T) {
	var absent source.Span
	var noSource source.Snapshot
	if absent.HasLocation() || absent.Source().IsValid() || noSource.Text() != "" {
		t.Fatal("zero values must explicitly denote absence")
	}
	if span, err := noSource.Span(0, 0); err == nil || span.HasLocation() {
		t.Fatal("missing source must not manufacture a located zero-width span")
	}
	empty, err := source.NewSnapshot("")
	if err != nil {
		t.Fatal(err)
	}
	located, err := empty.Span(0, 0)
	if err != nil || !located.HasLocation() || located == absent {
		t.Fatal("empty input EOF must have a real location")
	}
	if snapshot, err := source.NewSnapshot(string([]byte{0xff})); err == nil || snapshot.IsValid() {
		t.Fatal("invalid UTF-8 must not produce a snapshot")
	}
}
