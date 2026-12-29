package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func (v *subtotalVerification) read(site syntax.Atom, declaration longLocalDeclaration, typ string, checked *checkedExpression, bound *boundValue) bool {
	read := declaredRead{use: site, declaration: declaration, owner: v.owner, typ: typ}
	return read.matchesCheckedName(checked, boundID{}) && (!v.bound || bound != nil && read.matchesBoundLeaf(*bound))
}

func subtotalCheckedNode(actual, expected checkedExpression) bool {
	return actual.site == expected.site && actual.operator == expected.operator && reflect.DeepEqual(actual, expected)
}

func subtotalBoundNode(actual, expected boundValue) bool {
	return actual.site == expected.site && actual.declaration == expected.declaration && reflect.DeepEqual(actual, expected)
}

// Each comparison consumes one raw occurrence. Clear only its permitted
// children before comparing the node's remaining fields, then follow those
// children in source order. A live subtree never drives the traversal.
func (v *subtotalVerification) double(raw *syntax.Expression, checked *checkedExpression, bound *boundValue, counter longLocalDeclaration, mode resultReadMode) bool {
	if raw == nil || checked == nil || v.bound && bound == nil {
		return false
	}
	if mode.allowsSubtotalRound() && raw.Kind == syntax.FunctionCallExpression && raw.Call != nil &&
		strings.EqualFold(raw.Call.Name.Text, "Round") {
		return v.roundTerm(raw, checked, bound, counter)
	}
	if !mode.validSubtotalOperand(raw) {
		return false
	}
	switch raw.Kind {
	case syntax.NameExpression:
		decl := v.local(raw.Site)
		return (decl.id.role == boundLocalRole || mode == subtotalRoundFactor && decl.id.role == boundParameterRole) &&
			v.read(raw.Site, decl, "Double", checked, bound)
	case syntax.FunctionCallExpression:
		return v.elementCall(raw, checked, bound, counter, intrinsic.CDbl, "Double")
	case syntax.GroupExpression:
		head := *checked
		head.left = nil
		if !subtotalCheckedNode(head, checkedExpression{site: raw.Site, kind: raw.Kind, typ: "Double"}) {
			return false
		}
		var child *boundValue
		if bound != nil {
			node := *bound
			child, node.group = node.group, nil
			if child == nil || !subtotalBoundNode(node, boundValue{site: raw.Site, typ: "Double"}) {
				return false
			}
		}
		return v.double(raw.Left, checked.left, child, counter, mode)
	case syntax.BinaryExpression:
		head := *checked
		head.left, head.right = nil, nil
		if !subtotalCheckedNode(head, checkedExpression{site: raw.Site, kind: raw.Kind, operator: raw.Operator, typ: "Double"}) {
			return false
		}
		var left, right *boundValue
		if bound != nil {
			node := *bound
			binary := node.binary
			node.binary = nil
			if binary == nil || !subtotalBoundNode(node, boundValue{site: raw.Site, typ: "Double"}) ||
				binary.operator != raw.Operator || binary.stringComparison != "" ||
				binary.leftConversion != subtotalDoubleLet || binary.rightConversion != subtotalDoubleLet {
				return false
			}
			left, right = &binary.left, &binary.right
		}
		childMode := mode.binary(raw.Operator.Text)
		return v.double(raw.Left, checked.left, left, counter, childMode) &&
			v.double(raw.Right, checked.right, right, counter, childMode)
	default:
		return false
	}
}

func (v *subtotalVerification) roundTerm(raw *syntax.Expression, checked *checkedExpression, bound *boundValue, counter longLocalDeclaration) bool {
	if !mixedVariantFormals(v.procedure) || counter.id.role != boundLocalRole || len(checked.arguments) != 2 {
		return false
	}
	head := *checked
	head.arguments = nil
	id := intrinsic.RoundDoubleTwoPlaces
	if !subtotalCheckedNode(head, checkedExpression{kind: raw.Kind, site: raw.Site, typ: "Double", intrinsic: id}) {
		return false
	}
	var factor, places *boundValue
	if bound != nil {
		node := *bound
		node.arguments = nil
		if len(bound.arguments) != 2 || !subtotalBoundNode(node, boundValue{site: raw.Site, typ: "Double", intrinsic: id}) {
			return false
		}
		factor, places = &bound.arguments[0], &bound.arguments[1]
	}
	actuals, ok := roundActuals(v.procedure, raw, false, true)
	digits := checked.arguments[1]
	if !ok || digits == nil || !subtotalCheckedNode(*digits, checkedExpression{kind: syntax.NumberExpression, site: actuals[1].Site, typ: "Integer"}) ||
		places != nil && !subtotalBoundNode(*places, boundValue{site: actuals[1].Site, typ: "Integer"}) {
		return false
	}
	// Both raw argument views were compared to the same source occurrence by
	// validSubtotalBody, before either the checked or Bound tree is consulted.
	return v.double(actuals[0], checked.arguments[0], factor, counter, subtotalRoundFactor)
}

func (v *subtotalVerification) arrayBound(raw *syntax.Expression, checked *checkedExpression, bound *boundValue, id intrinsic.ID) bool {
	if checked == nil || checked.arrayBound == nil {
		return false
	}
	upper := id == intrinsic.UBound
	if *checked.arrayBound != (checkedArrayBound{declaration: v.array.name, upper: upper, variant: true}) {
		return false
	}
	head := *checked
	head.arrayBound = nil
	return subtotalCheckedNode(head, checkedExpression{site: raw.Site, kind: raw.Kind, typ: "Long", intrinsic: id}) &&
		(!v.bound || bound != nil && subtotalBoundNode(*bound, boundValue{
			site: raw.Site, typ: "Long", intrinsic: id, declaration: v.array.id,
			arrayBound: true, arrayBoundUpper: upper, arrayBoundVariant: true,
		}))
}

func (v *subtotalVerification) elementCall(raw *syntax.Expression, checked *checkedExpression, bound *boundValue, counter longLocalDeclaration, id intrinsic.ID, typ string) bool {
	if checked == nil || len(checked.arguments) != 1 {
		return false
	}
	head := *checked
	head.arguments = nil
	if !subtotalCheckedNode(head, checkedExpression{site: raw.Site, kind: raw.Kind, typ: typ, intrinsic: id}) {
		return false
	}
	var element *boundValue
	if v.bound {
		if bound == nil || len(bound.arguments) != 1 {
			return false
		}
		node := *bound
		node.arguments = nil
		if !subtotalBoundNode(node, boundValue{site: raw.Site, typ: typ, intrinsic: id}) {
			return false
		}
		element = &bound.arguments[0]
	}
	return v.element(raw.Call.Arguments[0].Expression, checked.arguments[0], element, counter)
}

func (v *subtotalVerification) element(raw *syntax.Expression, checked *checkedExpression, bound *boundValue, counter longLocalDeclaration) bool {
	if checked == nil || checked.array == nil {
		return false
	}
	head, access := *checked, *checked.array
	head.array, access.index = nil, nil
	if !subtotalCheckedNode(head, checkedExpression{site: raw.Site, kind: raw.Kind, typ: "Variant"}) ||
		access != (checkedArrayElement{declaration: v.array.name, span: raw.Site.Span, external: true}) {
		return false
	}
	var index *boundValue
	if v.bound {
		if bound == nil || bound.array == nil {
			return false
		}
		node, array := *bound, *bound.array
		node.array, array.index = nil, boundValue{}
		if !subtotalBoundNode(node, boundValue{site: raw.Site, typ: "Variant", declaration: v.array.id}) ||
			array.span != raw.Site.Span ||
			!reflect.DeepEqual(array, boundArrayElement{span: raw.Site.Span, external: true}) {
			return false
		}
		index = &bound.array.index
	}
	return v.read(raw.ArrayIndices[0].Site, counter, "Long", checked.array.index, index)
}
