package parser

import (
	"fmt"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// These codes describe grammar observations, never definitive VBA errors.
// They are stable internal identifiers, not public or Microsoft diagnostic IDs.
const (
	RecoveryError   diagnostic.Code = "parser.recovery.error"
	RecoveryMissing diagnostic.Code = "parser.recovery.missing"
)

// Snapshot returns the exact immutable input identity for this document.
// The returned Go value remains usable after Close; a reparse gets a new identity.
func (d *Document) Snapshot() (source.Snapshot, error) {
	if d.tree == nil {
		return source.Snapshot{}, ErrClosed
	}
	return d.source, nil
}

// Diagnostics copies ERROR and missing-token observations into Go-owned data.
// All children, including anonymous tokens and nested recovery, are inspected in
// CST preorder. Every observation is Incomplete: the pinned grammar alone cannot
// distinguish an invalid VBA program from a grammar limitation. No compile
// outcome is implied by this method, including when it returns no diagnostics.
// The result and its source snapshots remain usable after Document.Close.
func (d *Document) Diagnostics() ([]diagnostic.Diagnostic, error) {
	var result []diagnostic.Diagnostic
	var rangeErr error
	err := d.Read(func(root *sitter.Node, _ string) {
		pending := []*sitter.Node{root}
		for len(pending) > 0 {
			n := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if n.IsError() || n.IsMissing() {
				span, err := d.source.Span(int(n.StartByte()), int(n.EndByte()))
				if err != nil {
					rangeErr = fmt.Errorf("parser: recovery node: %w", err)
					return
				}
				code, message := RecoveryError, "Grammar recovery; VBA validity is unverified"
				if n.IsMissing() {
					code = RecoveryMissing
					message = fmt.Sprintf("Grammar inserted missing %q; VBA validity is unverified", n.Kind())
				}
				result = append(result, diagnostic.Diagnostic{
					Code: code, Kind: diagnostic.Incomplete, Reason: diagnostic.Unverified, Message: message, Span: span,
				})
			}
			// Reverse insertion preserves CST order without recursive Go calls.
			for i := int(n.ChildCount()) - 1; i >= 0; i-- {
				pending = append(pending, n.Child(uint(i)))
			}
		}
	})
	if err != nil {
		return nil, err
	}
	if rangeErr != nil {
		return nil, rangeErr
	}
	return result, nil
}
