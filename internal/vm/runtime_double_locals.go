package vm

import (
	"math"
	"reflect"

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
	load := func(in Instruction) bool {
		if !reflect.DeepEqual(in, Instruction{Op: LoadDouble, Location: in.Location, Type: "Double"}) {
			return false
		}
		if in.Location == first || in.Location == second {
			return true
		}
		if !stored[in.Location] {
			return false
		}
		read[in.Location] = true
		return true
	}
	result := false
	for _, in := range p.Code {
		value := in.Value
		in.Value = nil
		in.Span, in.ValueSpan = source.Span{}, source.Span{}
		if !reflect.DeepEqual(in, Instruction{Op: AssignDouble, Location: in.Location, Type: "Double"}) ||
			in.Location == first || in.Location == second || p.Slots[in.Location].Kind != ValueKindDouble ||
			!validDoubleExpression(value, load) {
			return false
		}
		if in.Location == p.Result {
			result = true
		} else {
			stored[in.Location] = true
		}
	}
	locals := len(p.Slots) - 3
	return result && len(stored) == locals && len(read) == locals
}
