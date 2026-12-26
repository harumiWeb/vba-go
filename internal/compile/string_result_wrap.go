package compile

import (
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// stringResultWrapEvidence proves a direct local store of (&(literal, result)) & literal.
// Its five nodes are values in evaluation order, with no checked or Bound pointers.
type stringResultWrapEvidence struct {
	stringLocalDestination
	owner   boundID
	grammar string
	nodes   [5]stringChainNode
}

func (r *Result) stringResultWrapSource(proc, item syntax.Item) (stringResultWrapEvidence, bool) {
	decision := r.stringLocalAssignmentSource(proc, item)
	if decision.kind != stringLocalProven || decision.shape != stringLocalFixedWrap {
		return stringResultWrapEvidence{}, false
	}
	return stringLocalWrapEvidenceFromProof(decision.proof), true
}

func (p stringResultWrapEvidence) assignment() ValueAssignment {
	return stringLocalProofFromNodes(p.stringLocalDestination, stringLocalFixedWrap, p.grammar, p.nodes[:]).assignment()
}

// A matching fact cannot witness a statement that has any second fact at its span.
func checkedStringAssignment(r *Result, span source.Span) *ValueAssignment {
	var found *ValueAssignment
	for i := range r.ValueAssignments {
		a := &r.ValueAssignments[i]
		if a.Span == span {
			if found != nil {
				return nil
			}
			found = a
		}
	}
	return found
}

