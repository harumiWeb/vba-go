package syntax

import "github.com/harumiWeb/vba-go/internal/source"

// BodyShape is a Go-owned, closed CST/layout inspection for ADR-0004 only.
// Parts partition the exact original source when Complete is true. It carries
// no binding, type, validity or dependency conclusion.
type BodyShape struct {
	Complete bool
	Parts    []BodyPart
	Pending  []source.Span
}

type BodyPart struct {
	Kind string
	Span source.Span
}
