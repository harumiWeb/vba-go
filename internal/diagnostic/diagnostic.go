// Package diagnostic contains internal Go-owned diagnostic data, independently
// of tree-sitter, display protocols, compile results, profiles and the runtime.
package diagnostic

import "github.com/harumiWeb/vba-go/internal/source"

// Code is an internal identifier independent of message wording or VBA numbers.
// Generating packages define only codes they actually emit.
type Code string

// Kind describes the evidence represented by a diagnostic, not its severity.
type Kind string

// Incomplete records an observation that prevents complete verification.
// It does not assert a proven VBA language violation.
const Incomplete Kind = "incomplete"

// Reason describes why an incomplete observation blocks verification. It is
// internal evidence, not a compile verdict, severity or public diagnostic code.
type Reason string

const (
	// Unclassified preserves legacy observations whose cause has not been
	// audited. It must not be inferred from Code or Message, or treated as success.
	Unclassified Reason = ""
	// Unsupported records a known implementation boundary.
	Unsupported Reason = "unsupported"
	// Unverified records insufficient evidence to complete a check (including
	// grammar recovery, which alone proves neither invalidity nor lack of support).
	Unverified Reason = "unverified"
)

// Diagnostic is detached from native resources. A zero Span means explicitly no
// location. An empty diagnostic list is not evidence of compile validity.
// Reason qualifies Kind without replacing it. Consumers must preserve separate
// observations even at the same source site: different blockers can coexist
// with each other and with independently proved violations. Unclassified is
// incomplete evidence, not a reason to omit an observation.
// Display severity and related positions are not part of this internal shape.
type Diagnostic struct {
	Code    Code
	Kind    Kind
	Reason  Reason
	Message string
	Span    source.Span
}
