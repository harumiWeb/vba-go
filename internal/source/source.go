// Package source defines Go-owned positions in immutable decoded UTF-8 input.
// It has no parser, filesystem, display-coordinate or compile-result dependency.
package source

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

type snapshotData struct {
	text string
}

// Snapshot is a comparable handle identifying one immutable input revision.
// Copies preserve identity; separate NewSnapshot calls have different identities
// even for identical text. The zero value denotes no source. Paths, module names
// and revision metadata may be associated with this handle by its caller.
type Snapshot struct {
	data *snapshotData
}

// NewSnapshot owns text without normalizing bytes, Unicode or line endings.
// Legacy encoding conversion belongs to the caller.
func NewSnapshot(text string) (Snapshot, error) {
	if !utf8.ValidString(text) {
		return Snapshot{}, errors.New("source: input is not UTF-8")
	}
	return Snapshot{data: &snapshotData{text: text}}, nil
}

// IsValid distinguishes an actual snapshot (including empty input) from none.
func (s Snapshot) IsValid() bool { return s.data != nil }

// Text returns the exact decoded UTF-8 input, or empty text for no source.
func (s Snapshot) Text() string {
	if s.data == nil {
		return ""
	}
	return s.data.text
}

// Span creates a half-open byte range in this snapshot. Zero-width ranges at
// any byte offset, including EOF, are valid. Offsets are bytes, not rune indices,
// rows, UTF-16 columns or offsets in the original legacy-encoded file.
func (s Snapshot) Span(start, end int) (Span, error) {
	if !s.IsValid() {
		return Span{}, errors.New("source: span requires a snapshot")
	}
	if start < 0 || start > end || end > len(s.data.text) {
		return Span{}, fmt.Errorf("source: range [%d,%d) outside [0,%d)", start, end, len(s.data.text))
	}
	return Span{source: s, start: start, end: end}, nil
}

// Span identifies a validated range in exactly one snapshot. The zero value
// explicitly denotes no location, distinct from a located [0,0) range.
// Its private fields prevent unchecked construction or snapshot reassignment.
type Span struct {
	source Snapshot
	start  int
	end    int
}

// HasLocation reports whether the span has a source and validated byte range.
func (s Span) HasLocation() bool { return s.source.IsValid() }

// Source returns the owning snapshot; its identity survives document closure.
func (s Span) Source() Snapshot { return s.source }

// Bounds returns the half-open UTF-8 byte offsets. Call HasLocation to distinguish
// no location (which returns 0,0) from a located zero-width range.
func (s Span) Bounds() (start, end int) { return s.start, s.end }
