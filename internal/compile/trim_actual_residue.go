package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type trimSourceOwner struct {
	id   boundID
	span source.Span
}

type trimCheckedResidue struct {
	diagnostic source.Span
	position   source.Span // Original location for ordering, even if the diagnostic needs a fallback.
}

func trimContains(outer, inner source.Span) bool {
	if !outer.HasLocation() || inner.Source() != outer.Source() {
		return false
	}
	from, to := outer.Bounds()
	start, end := inner.Bounds()
	return from <= start && start < end && end <= to
}

// This inventory supplements exact-span counts. The broader expression
// guard also gates unrelated or unsupported call shapes during assembly.
func unmatchedTrimCheckedCall(c *Call) bool {
	if c == nil {
		return false
	}
	if c.trimStatement.HasLocation() {
		return true
	}
	if c.ProcedureKind != syntax.Function || c.Qualifier != (syntax.Atom{}) ||
		!strings.EqualFold(c.ReturnType.Text, "Long") || len(c.parameters) != 1 ||
		!requiredScalarByVal(c.parameters[0]) || !strings.EqualFold(c.parameters[0].Type.Text, "String") {
		return false
	}
	if len(c.Arguments) == 1 {
		a := c.Arguments[0]
		e := a.expression
		if a.Label == (syntax.Atom{}) && a.SourceType == "String" && e != nil &&
			e.kind == syntax.FunctionCallExpression && len(e.arguments) == 1 {
			switch e.intrinsic {
			case intrinsic.TrimString, intrinsic.RTrimString, intrinsic.LTrimString:
				return true
			}
		}
	}
	if len(c.associations) != 1 {
		return false
	}
	a := c.associations[0].actual
	if a.Label != (syntax.Atom{}) || a.Omitted != (syntax.Atom{}) || a.Group != nil ||
		a.Expression == nil || a.Expression.Kind != syntax.FunctionCallExpression || a.Expression.Call == nil {
		return false
	}
	call := a.Expression.Call
	if call.Kind != syntax.SimpleValueCall || call.Qualifier != (syntax.Atom{}) || call.Member != (syntax.Atom{}) ||
		!call.ArgumentsKnown || len(call.Arguments) != 1 || trimActualIntrinsic(call.Name.Text) == intrinsic.Invalid {
		return false
	}
	leaf := call.Arguments[0]
	if leaf.Label != (syntax.Atom{}) || leaf.Omitted != (syntax.Atom{}) || leaf.Group != nil {
		return false
	}
	kind := expressionForStringCallArgument(leaf).Kind
	return kind == syntax.NameExpression || kind == syntax.StringExpression
}

// Use original procedure ranges in the same snapshot to attribute a checked
// residue. Conflicting or absent owners are kept for the module-level fallback.
func (dst *boundSourceEvidence) recordTrimCheckedResidue(owners []trimSourceOwner, diagnostic source.Span, related ...source.Span) {
	var owner boundID
	residue := trimCheckedResidue{diagnostic: diagnostic}
	for _, original := range owners {
		position := diagnostic
		if !trimContains(original.span, position) {
			position = source.Span{}
			for _, span := range related {
				if trimContains(original.span, span) &&
					(!position.HasLocation() || earlierArithmeticSpan(span, position)) {
					position = span
				}
			}
			if !position.HasLocation() {
				continue
			}
		}
		if owner != (boundID{}) {
			owner, residue.position = boundID{}, source.Span{}
			break
		}
		owner, residue.position = original.id, position
	}
	if dst.trimCheckedResidue == nil {
		dst.trimCheckedResidue = make(map[boundID][]trimCheckedResidue)
	}
	dst.trimCheckedResidue[owner] = append(dst.trimCheckedResidue[owner], residue)
}
