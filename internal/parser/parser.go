// Package parser connects the pinned VBA grammar to tree-sitter. It exposes a
// borrowed CST internally, not compile validity or an executable representation.
package parser

import (
	"errors"
	"fmt"
	"math"

	vba "github.com/harumiWeb/tree-sitter-vba/bindings/go"
	"github.com/harumiWeb/vba-go/internal/source"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// ErrClosed means the document's native tree has already been released.
var ErrClosed = errors.New("parser: document closed")

// ErrSourceTooLarge identifies the existing tree-sitter byte-range capacity
// boundary. It does not indicate a VBA language violation or a general budget.
var ErrSourceTooLarge = errors.New("parser: source exceeds tree-sitter's 32-bit byte range")

func checkSourceSize(size uint64) error {
	if size > math.MaxUint32 {
		return ErrSourceTooLarge
	}
	return nil
}

// Document owns one native tree and the exact UTF-8 source used to create it.
// It must not be copied or accessed concurrently. The caller must call Close.
// No node obtained from it may escape a Read callback into IR or runtime state.
type Document struct {
	tree   *sitter.Tree
	source source.Snapshot
}

// ParseStandardModule parses source without changing bytes or line endings.
// Input must already be UTF-8; decoding exported ANSI modules is a separate step.
// The parser is local to this call and is always closed before return. The caller
// owns the returned document independently of that parser's lifetime.
//
// Grammar recovery (ERROR or missing nodes) returns a document, not a Go error.
// Inspect the root's HasError and individual IsError/IsMissing flags in Read.
// Neither a clean tree nor a recovered tree establishes VBA compile validity.
// The grammar itself does not enforce the standard-module context.
func ParseStandardModule(text string) (*Document, error) {
	snapshot, err := source.NewSnapshot(text)
	if err != nil {
		return nil, fmt.Errorf("parser: %w", err)
	}
	return ParseStandardModuleSnapshot(snapshot)
}

// ParseStandardModuleSnapshot preserves a project-owned source identity in all
// copied positions. The returned document borrows no project or native lifetime.
func ParseStandardModuleSnapshot(snapshot source.Snapshot) (*Document, error) {
	if !snapshot.IsValid() {
		return nil, errors.New("parser: source snapshot required")
	}
	if err := checkSourceSize(uint64(len(snapshot.Text()))); err != nil {
		return nil, err
	}
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(sitter.NewLanguage(vba.Language())); err != nil {
		return nil, fmt.Errorf("parser: load VBA grammar: %w", err)
	}
	tree := p.Parse([]byte(snapshot.Text()), nil)
	if tree == nil {
		return nil, errors.New("parser: tree-sitter returned no tree")
	}
	return &Document{tree: tree, source: snapshot}, nil
}

// Read borrows the root and immutable source for the duration of fn. Nodes and
// any native cursors must not escape fn; do not Close the document within fn.
// Copy needed text, byte ranges and positions into Go values before returning.
// Byte ranges are half-open; rows and UTF-8 byte columns are zero-based, not
// UTF-16 columns. No source normalization or position conversion is performed.
func (d *Document) Read(fn func(root *sitter.Node, source string)) error {
	if d.tree == nil {
		return ErrClosed
	}
	fn(d.tree.RootNode(), d.source.Text())
	return nil
}

// Close releases the native tree. Repeated calls are harmless. Go values copied
// out during Read remain usable; borrowed tree-sitter nodes do not.
func (d *Document) Close() {
	if d.tree != nil {
		d.tree.Close()
		d.tree = nil
		d.source = source.Snapshot{}
	}
}
