package vm

import (
	"math"
	"reflect"
	"slices"

	"github.com/harumiWeb/vba-go/internal/source"
)

// Prove that every additional slot is owned by this frame and participates
// in an explicit store followed by a read. A frame's zero-valued prototypes
// are allocation details, not initialized operands in this profile.
func validDoubleLocalFrame(p Procedure) bool {
	if !validDoubleLocalStorage(p) {
		return false
	}
	first, second := p.Parameters[0], p.Parameters[1]
	stored := map[Location]bool{}
	read := map[Location]bool{}
	result, resultRead, round := false, false, false
	for _, in := range p.Code {
		value := in.Value
		load := func(operand Instruction) bool {
			location := operand.Location
			if !reflect.DeepEqual(operand, Instruction{Op: LoadDouble, Location: location, Type: "Double"}) {
				return false
			}
			if location == first || location == second {
				return true
			}
			if location == p.Result {
				last := value[len(value)-1].Op
				resultRead = true
				return result && in.Location == p.Result && (last == Add || last == Subtract || last == Multiply)
			}
			if !stored[location] {
				return false
			}
			read[location] = true
			return true
		}
		assignmentSpan, valueSpan := in.Span, in.ValueSpan
		in.Value = nil
		in.Span, in.ValueSpan = source.Span{}, source.Span{}
		if !reflect.DeepEqual(in, Instruction{Op: AssignDouble, Location: in.Location, Type: "Double"}) ||
			in.Location == first || in.Location == second || p.Slots[in.Location].Kind != ValueKindDouble {
			return false
		}
		if !validDoubleExpression(value, load) &&
			(in.Location == p.Result || !validCompletedIntegerStore(value, assignmentSpan, valueSpan)) {
			return false
		}
		round = round || slices.ContainsFunc(value, func(operand Instruction) bool { return operand.Op == CallIntrinsic })
		if in.Location == p.Result {
			result = true
		} else {
			stored[in.Location] = true
		}
	}
	locals := len(p.Slots) - 3
	return result && !(resultRead && round) && len(stored) == locals && len(read) == locals
}

func validCompletedIntegerStore(code []Instruction, assignment, rhs source.Span) bool {
	if len(code) < 2 || !doubleIfSpanContains(assignment, rhs) {
		return false
	}
	last := len(code) - 1
	if !reflect.DeepEqual(code[last], Instruction{Op: Convert, From: "Integer", To: "Double", Span: rhs}) {
		return false
	}
	root := code[last-1]
	return (root.Op == Add || root.Op == Subtract || root.Op == Multiply) && root.Type == "Integer" &&
		validNumericExpression(code[:last], nil, "Integer")
}

func validDoubleLocalStorage(p Procedure) bool {
	if len(p.Arrays) != 0 || len(p.DynamicArrays) != 0 ||
		(len(p.ByRef) != 0 && len(p.ByRef) != len(p.Parameters)) {
		return false
	}
	for _, value := range p.Slots {
		if !reflect.DeepEqual(value, Value{Kind: ValueKindDouble}) || math.Signbit(value.Double) {
			return false
		}
	}
	return true
}

// Prove the local store and both result arms independently of the compiler's
// source proof. The store can load only parameters. The branch sees the store,
// and neither arm can read the other arm's result or assign another slot.
func validDoubleLocalIfFrame(p Procedure) bool {
	if len(p.Slots) != 4 || len(p.Parameters) != 2 || len(p.Code) != 2 ||
		!validDoubleLocalStorage(p) || slices.Contains(p.ByRef, true) {
		return false
	}
	first, second, result := p.Parameters[0], p.Parameters[1], p.Result
	store, branch := p.Code[0], p.Code[1]
	local := store.Location
	if first == second || first == result || second == result || local == result ||
		local == first || local == second || p.Slots[first].Kind != ValueKindDouble ||
		p.Slots[second].Kind != ValueKindDouble || p.Slots[result].Kind != ValueKindDouble ||
		p.Slots[local].Kind != ValueKindDouble || !validDoubleIfStore(store, local) || len(store.Value) != 5 ||
		!reflect.DeepEqual(branch, Instruction{Op: If, Span: branch.Span,
			Condition: branch.Condition, Then: branch.Then, Else: branch.Else}) ||
		len(branch.Condition) != 5 || len(branch.Then) != 1 || len(branch.Else) != 1 ||
		!doubleIfSpanBefore(store.Span, branch.Span) {
		return false
	}
	parameter := func(slot Location) bool { return slot == first || slot == second }
	a, z := store.Value[0].Location, store.Value[2].Location
	arith := store.Value[4].Op
	if !parameter(a) || !parameter(z) || (arith != Add && arith != Subtract && arith != Multiply) ||
		!validDoubleIfBinary(store.Value, store.ValueSpan, arith, "") {
		return false
	}
	c := branch.Condition
	left, right := c[0].Location, c[2].Location
	if !(left == local && parameter(right) || right == local && parameter(left)) ||
		!validDoubleIfBinary(c, branch.Span, Compare, ">") {
		return false
	}
	then, otherwise := branch.Then[0], branch.Else[0]
	if !validDoubleIfStore(then, result) || !validDoubleIfStore(otherwise, result) ||
		len(then.Value) != len(otherwise.Value) ||
		!doubleIfSpanBefore(c[2].Span, then.Span) || !doubleIfSpanBefore(then.Span, otherwise.Span) ||
		!doubleIfSpanContains(branch.Span, then.Span) || !doubleIfSpanContains(branch.Span, otherwise.Span) {
		return false
	}
	switch len(then.Value) {
	case 1:
		t, f := then.Value[0], otherwise.Value[0]
		return doubleIfSlotPair(t.Location, f.Location, left, right) &&
			validDoubleIfLoad(t) && validDoubleIfLoad(f) && t.Span == then.ValueSpan && f.Span == otherwise.ValueSpan
	case 5:
		return validDoubleIfSubtractionArm(then, left, right) &&
			validDoubleIfSubtractionArm(otherwise, left, right)
	default:
		return false
	}
}

func doubleIfSlotPair(a, b, left, right Location) bool {
	return a == left && b == right || a == right && b == left
}

func validDoubleIfSubtractionArm(in Instruction, left, right Location) bool {
	first, second := in.Value[0], in.Value[2]
	lo, hi := in.ValueSpan.Bounds()
	start, _ := first.Span.Bounds()
	_, end := second.Span.Bounds()
	return lo == start && hi == end &&
		doubleIfSlotPair(first.Location, second.Location, left, right) &&
		validDoubleIfBinary(in.Value, in.ValueSpan, Subtract, "")
}

func validDoubleIfStore(in Instruction, slot Location) bool {
	return doubleIfSpanContains(in.Span, in.ValueSpan) &&
		reflect.DeepEqual(in, Instruction{Op: AssignDouble, Type: "Double", Location: slot,
			Value: in.Value, Span: in.Span, ValueSpan: in.ValueSpan})
}

func validDoubleIfLoad(in Instruction) bool {
	return reflect.DeepEqual(in, Instruction{Op: LoadDouble, Type: "Double", Location: in.Location, Span: in.Span})
}

func validDoubleIfBinary(code []Instruction, enclosing source.Span, op Op, operator string) bool {
	left, right, site := code[0], code[2], code[4].Span
	convert := Instruction{Op: Convert, From: "Double", To: "Double", Span: site}
	return validDoubleIfLoad(left) && validDoubleIfLoad(right) &&
		reflect.DeepEqual(code[1], convert) && reflect.DeepEqual(code[3], convert) &&
		reflect.DeepEqual(code[4], Instruction{Op: op, Operator: operator, Type: "Double", Span: site}) &&
		doubleIfSpanContains(enclosing, left.Span) && doubleIfSpanContains(enclosing, right.Span) &&
		doubleIfSpanContains(enclosing, site) &&
		doubleIfSpanBefore(left.Span, site) && doubleIfSpanBefore(site, right.Span)
}

func doubleIfSpanContains(outer, inner source.Span) bool {
	start, end := outer.Bounds()
	lo, hi := inner.Bounds()
	return outer.HasLocation() && inner.HasLocation() && outer.Source() == inner.Source() &&
		start <= lo && lo < hi && hi <= end
}

func doubleIfSpanBefore(left, right source.Span) bool {
	_, end := left.Bounds()
	start, _ := right.Bounds()
	return left.HasLocation() && right.HasLocation() && left.Source() == right.Source() && end <= start
}
