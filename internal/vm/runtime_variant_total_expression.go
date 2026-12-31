package vm

import (
	"math"
	"reflect"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

// Retain the input type of each edge conversion to distinguish mixed
// arithmetic from premature widening of two Integer operands.
type totalOperand struct {
	typ, from           string
	literalTwo, rounded bool
}

func validDoubleExpression(code []Instruction, doubleLoad func(Instruction) bool) bool {
	return validNumericExpression(code, doubleLoad, "Double")
}

func validNumericExpression(code []Instruction, doubleLoad func(Instruction) bool, resultType string) bool {
	stack := make([]totalOperand, 0, 4)
	for _, in := range code {
		in.Span = source.Span{}
		top := len(stack) - 1
		switch in.Op {
		case PushInteger:
			if in.Integer < 0 || in.Integer > math.MaxInt16 ||
				!reflect.DeepEqual(in, Instruction{Op: PushInteger, Integer: in.Integer, Type: "Integer"}) {
				return false
			}
			stack = append(stack, totalOperand{typ: "Integer", literalTwo: in.Integer == 2})
		case LoadDouble:
			if doubleLoad == nil || !doubleLoad(in) {
				return false
			}
			stack = append(stack, totalOperand{typ: "Double"})
		case Convert:
			if top < 0 || !reflect.DeepEqual(in, Instruction{Op: Convert, From: in.From, To: in.To}) {
				return false
			}
			x := &stack[top]
			if x.from != "" || x.typ != in.From ||
				!(in.To == "Double" || in.From == "Integer" && (in.To == "Integer" || in.To == "Long" && x.literalTwo)) {
				return false
			}
			x.typ, x.from = in.To, in.From
		case Add, Subtract, Multiply:
			if top < 1 || !reflect.DeepEqual(in, Instruction{Op: in.Op, Type: in.Type}) {
				return false
			}
			left, right := stack[top-1], stack[top]
			if left.typ != in.Type || right.typ != in.Type ||
				!totalBinaryInputs(in.Type, left.from, right.from) {
				return false
			}
			stack = stack[:top]
			stack[top-1] = totalOperand{typ: in.Type, rounded: left.rounded || right.rounded}
		case CallIntrinsic:
			if top < 1 || !reflect.DeepEqual(in, Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.RoundDoubleTwoPlaces}) {
				return false
			}
			number, places := stack[top-1], stack[top]
			if number.typ != "Double" || number.from != "" || number.rounded ||
				places != (totalOperand{typ: "Long", from: "Integer", literalTwo: true}) {
				return false
			}
			stack = stack[:top]
			stack[top-1] = totalOperand{typ: "Double", rounded: true}
		default:
			return false
		}
	}
	return len(stack) == 1 && stack[0].typ == resultType && stack[0].from == ""
}

func totalBinaryInputs(typ, left, right string) bool {
	switch typ {
	case "Integer":
		return left == "Integer" && right == "Integer"
	case "Double":
		return left == "Double" && (right == "Double" || right == "Integer") ||
			left == "Integer" && right == "Double"
	default:
		return false
	}
}
