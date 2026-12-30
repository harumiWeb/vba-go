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
	if len(p.Arrays) != 0 || len(p.DynamicArrays) != 0 ||
		(len(p.ByRef) != 0 && len(p.ByRef) != len(p.Parameters)) {
		return false
	}
	for _, value := range p.Slots {
		if !reflect.DeepEqual(value, Value{Kind: ValueKindDouble}) || math.Signbit(value.Double) {
			return false
		}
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
		in.Value = nil
		in.Span, in.ValueSpan = source.Span{}, source.Span{}
		if !reflect.DeepEqual(in, Instruction{Op: AssignDouble, Location: in.Location, Type: "Double"}) ||
			in.Location == first || in.Location == second || p.Slots[in.Location].Kind != ValueKindDouble ||
			!validDoubleExpression(value, load) {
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
