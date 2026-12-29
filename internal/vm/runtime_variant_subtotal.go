package vm

import (
	"math"
	"reflect"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

type externalSubtotalFrame struct {
	slots         Storage
	array, result Location
	rate          *Location
	active        map[*Instruction]bool
}

func validExternalSubtotal(p Procedure, array Location) bool {
	if p.Slots[p.Result].Kind != ValueKindDouble {
		return false
	}
	for location, prototype := range p.Slots {
		if location != array && prototype.Kind != ValueKindLong && prototype.Kind != ValueKindDouble {
			return false
		}
		if math.Signbit(prototype.Double) || !reflect.DeepEqual(prototype, Value{Kind: prototype.Kind}) {
			return false
		}
	}
	f := externalSubtotalFrame{slots: p.Slots, array: array, result: p.Result, active: make(map[*Instruction]bool)}
	if len(p.Parameters) == 2 {
		f.rate = &p.Parameters[1]
	}
	return f.statements(p.Code, nil, false)
}

// Validate typed child programs before the shared interpreter can enter any
// of them, including an unselected branch.
func (f externalSubtotalFrame) statements(code []Instruction, counter *Location, conditional bool) bool {
	assigned := false
	for i := range code {
		node := &code[i]
		if f.active[node] {
			return false
		}
		f.active[node] = true
		valid := false
		in := *node
		in.Span = source.Span{}
		switch in.Op {
		case For:
			start, end, step, body := in.Start, in.End, in.Step, in.Body
			in.Start, in.End, in.Step, in.Body = nil, nil, nil, nil
			valid = counter == nil && reflect.DeepEqual(in, Instruction{Op: For, Counter: in.Counter}) &&
				f.slots[in.Counter].Kind == ValueKindLong && f.bound(start, intrinsic.LBound) &&
				f.bound(end, intrinsic.UBound) && subtotalLeafCode(step, Instruction{Op: PushInteger, Integer: 1, Type: "Integer"}) &&
				f.statements(body, &in.Counter, false)
		case If:
			condition, yes, no := in.Condition, in.Then, in.Else
			in.Condition, in.Then, in.Else = nil, nil, nil
			valid = counter != nil && !conditional && reflect.DeepEqual(in, Instruction{Op: If}) &&
				f.expression(condition, counter, subtotalBoolean) &&
				f.statements(yes, counter, true) && f.statements(no, counter, true)
		case AssignDouble:
			rhs := in.Value
			in.Value, in.ValueSpan = nil, source.Span{}
			if !reflect.DeepEqual(in, Instruction{Op: AssignDouble, Location: in.Location, Type: "Double"}) ||
				f.slots[in.Location].Kind != ValueKindDouble {
				break
			}
			if in.Location == f.result {
				valid = counter == nil && len(rhs) == 1 && f.doubleLoad(rhs[0])
				if f.rate != nil {
					valid = counter == nil && f.resultExpression(rhs)
				}
				assigned = assigned || valid
			} else {
				valid = (f.rate == nil || in.Location != *f.rate) && f.expression(rhs, counter, subtotalSum)
			}
		}
		delete(f.active, node)
		if !valid {
			return false
		}
	}
	return counter != nil || assigned
}

func subtotalLeafCode(code []Instruction, expected Instruction) bool {
	if len(code) != 1 {
		return false
	}
	in := code[0]
	in.Span = source.Span{}
	return reflect.DeepEqual(in, expected)
}

func (f externalSubtotalFrame) bound(code []Instruction, id intrinsic.ID) bool {
	return subtotalLeafCode(code, Instruction{Op: ArrayValueBound, Location: f.array, Intrinsic: id, ArrayBoundUpper: id == intrinsic.UBound})
}

func (f externalSubtotalFrame) doubleLoad(in Instruction) bool {
	in.Span = source.Span{}
	return in.Location != f.result && f.slots[in.Location].Kind == ValueKindDouble &&
		reflect.DeepEqual(in, Instruction{Op: LoadDouble, Location: in.Location, Type: "Double"})
}

type subtotalStackKind uint8

const (
	subtotalVariant subtotalStackKind = iota + 1
	subtotalDouble
	subtotalBoolean
	subtotalSum // Double produced by Add, as required at the root of an update.
)

func (f externalSubtotalFrame) expression(code []Instruction, counter *Location, result subtotalStackKind) bool {
	stack := make([]subtotalStackKind, 0, 4)
	for _, in := range code {
		in.Span = source.Span{}
		top := len(stack) - 1
		switch in.Op {
		case LoadDouble:
			if (f.rate != nil && in.Location == *f.rate) || !f.doubleLoad(in) {
				return false
			}
			stack = append(stack, subtotalDouble)
		case LoadArrayValueVariant:
			index := in.Value
			in.Value = nil
			if counter == nil || !reflect.DeepEqual(in, Instruction{Op: LoadArrayValueVariant, Location: f.array}) ||
				!subtotalLeafCode(index, Instruction{Op: LoadLong, Location: *counter, Type: "Long"}) {
				return false
			}
			stack = append(stack, subtotalVariant)
		case CallIntrinsic:
			if top < 0 || stack[top] != subtotalVariant || !reflect.DeepEqual(in, Instruction{Op: CallIntrinsic, Intrinsic: in.Intrinsic}) {
				return false
			}
			switch in.Intrinsic {
			case intrinsic.IsNumeric:
				stack[top] = subtotalBoolean
			case intrinsic.CDbl:
				stack[top] = subtotalDouble
			default:
				return false
			}
		case Convert:
			if top < 0 || !subtotalDoubleType(stack[top]) || !reflect.DeepEqual(in, Instruction{Op: Convert, From: "Double", To: "Double"}) {
				return false
			}
		case Add:
			if top < 1 || !subtotalDoubleType(stack[top]) || !subtotalDoubleType(stack[top-1]) ||
				!reflect.DeepEqual(in, Instruction{Op: Add, Type: "Double"}) {
				return false
			}
			stack = stack[:top]
			stack[top-1] = subtotalSum
		default:
			return false
		}
	}
	return len(stack) == 1 && stack[0] == result
}

func subtotalDoubleType(kind subtotalStackKind) bool {
	return kind == subtotalDouble || kind == subtotalSum
}
