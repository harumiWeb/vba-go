package vm

import (
	"context"
	"errors"
	"math"
	"reflect"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

const (
	MaxVariantArrayElements = 4096
	MaxVariantArrayUTF8     = 65536
	MaxVariantArrayUTF16    = 32768
)

type variantArraySnapshot struct {
	lower  int32
	values []Value
	cost   uint64
}

func (a *ArrayValue) isExternal() bool {
	return a != nil && a.external != nil
}

func ValidVariantArrayBounds(lower int32, count int) bool {
	return count > 0 && count <= MaxVariantArrayElements && int64(lower)+int64(count)-1 <= math.MaxInt32
}

func invalidVariantArray(message string) error {
	return &ExecutionError{Code: ErrorInvalidInput, Err: errors.New(message)}
}

func checkVariantArrayContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return &ExecutionError{Code: ErrorCancelled, Err: err}
	}
	return nil
}

// VariantArrayString checks the remaining allowance and optionally writes
// owned UTF-16 units. A nil destination only counts.
func VariantArrayString(ctx context.Context, text string, bytesLeft, unitsLeft int, dest *[]uint16) (int, error) {
	if len(text) > bytesLeft {
		return 0, invalidVariantArray("Variant array Strings exceed the UTF-8 byte limit")
	}
	nextCheck, units := 256, 0
	for offset := 0; offset < len(text); {
		char, size := utf8.DecodeRuneInString(text[offset:])
		if char == utf8.RuneError && size == 1 {
			return 0, invalidVariantArray("Variant array String must contain valid UTF-8")
		}
		offset += size
		count := 1
		if char > 0xffff {
			count = 2
		}
		if ctx != nil && offset >= nextCheck {
			if err := checkVariantArrayContext(ctx); err != nil {
				return 0, err
			}
			nextCheck += 256
		}
		if count > unitsLeft-units {
			return 0, invalidVariantArray("Variant array Strings exceed the UTF-16 unit limit")
		}
		units += count
		if dest != nil {
			if count == 1 {
				*dest = append(*dest, uint16(char))
			} else {
				high, low := utf16.EncodeRune(char)
				*dest = append(*dest, uint16(high), uint16(low))
			}
		}
	}
	return units, nil
}

// NewVariantArray checks the complete input and cost before owning it.
// It validates again when copying. The callback must remain stable during
// the synchronous call and is never retained.
func NewVariantArray(ctx context.Context, budget uint64, lower int32, count int, at func(int) (ValueKind, int32, float64, string)) (Value, error) {
	if ctx == nil || budget == 0 || at == nil {
		return Value{}, invalidVariantArray("Variant array intake requires context, budget and elements")
	}
	if err := checkVariantArrayContext(ctx); err != nil {
		return Value{}, err
	}
	if !ValidVariantArrayBounds(lower, count) {
		return Value{}, invalidVariantArray("Variant array length or inclusive upper bound is out of range")
	}
	cost, err := scanVariantArray(ctx, count, at, nil, MaxVariantArrayUTF16)
	if err != nil {
		return Value{}, err
	}
	if budget <= cost {
		return Value{}, &ExecutionError{Code: ErrorBudget, Err: errors.New("Variant array intake leaves no instruction budget")}
	}
	values := make([]Value, count)
	ownedCost, err := scanVariantArray(ctx, count, at, values, int(cost)-count)
	if err != nil {
		return Value{}, err
	}
	if ownedCost != cost {
		return Value{}, invalidVariantArray("Variant array cost changed during intake")
	}
	return Value{Kind: ValueKindArray, Array: &ArrayValue{external: &variantArraySnapshot{lower, values, cost}}}, nil
}

func scanVariantArray(ctx context.Context, count int, at func(int) (ValueKind, int32, float64, string), dest []Value, unitsLeft int) (uint64, error) {
	totalUnits, bytesLeft := 0, MaxVariantArrayUTF8
	for i := range count {
		if err := checkVariantArrayContext(ctx); err != nil {
			return 0, err
		}
		kind, long, double, str := at(i)
		value := Value{Kind: kind}
		switch kind {
		case ValueKindLong:
			value.Number = int64(long)
		case ValueKindDouble:
			if math.IsNaN(double) || math.IsInf(double, 0) {
				return 0, invalidVariantArray("Variant array Double must be finite")
			}
			value.Double = double
		case ValueKindString:
			var encoded *[]uint16
			if dest != nil {
				encoded = &value.String
			}
			units, err := VariantArrayString(ctx, str, bytesLeft, unitsLeft-totalUnits, encoded)
			if err != nil {
				return 0, err
			}
			totalUnits += units
			bytesLeft -= len(str)
		default:
			return 0, invalidVariantArray("Variant array elements require Long, String or Double")
		}
		if dest != nil {
			dest[i] = value
		}
	}
	return uint64(count + totalUnits), checkVariantArrayContext(ctx)
}

// Check the four expected instructions without traversing any unexpected edges.
func externalVariantCode(code []Instruction, array, index, result Location, kind ValueKind) bool {
	var op Op
	var id intrinsic.ID
	switch kind {
	case ValueKindLong:
		op, id = AssignLong, intrinsic.VarType
	case ValueKindDouble:
		op, id = AssignDouble, intrinsic.CDbl
	default:
		return false
	}
	if len(code) != 1 || len(code[0].Value) != 2 || len(code[0].Value[0].Value) != 1 {
		return false
	}
	store := code[0]
	read, call := store.Value[0], store.Value[1]
	offset := read.Value[0]
	store.Value, read.Value = nil, nil
	return reflect.DeepEqual(store, Instruction{Op: op, Location: result, Type: kind.Name(), Span: store.Span, ValueSpan: store.ValueSpan}) &&
		reflect.DeepEqual(read, Instruction{Op: LoadArrayValueVariant, Location: array, Span: read.Span}) &&
		reflect.DeepEqual(offset, Instruction{Op: LoadLong, Location: index, Type: "Long", Span: offset.Span}) &&
		reflect.DeepEqual(call, Instruction{Op: CallIntrinsic, Intrinsic: id, Span: call.Span})
}

func (v *interpreter) enterExternalVariant(p Procedure, args []Value, order []uint32, span source.Span, depth uint32) error {
	count := len(p.Parameters)
	if depth != 0 || (count != 1 && count != 2) || len(p.Arrays) != 0 || len(p.DynamicArrays) != 0 ||
		len(p.ByRef) != count || len(args) != count || len(order) != count || order[0] != 0 || p.ByRef[0] {
		return unsupported("external Variant array requires a closed entry frame", span)
	}
	array := p.Parameters[0]
	resultKind := p.Slots[p.Result].Kind
	if array == p.Result || !reflect.DeepEqual(p.Slots[array], Value{Kind: ValueKindArray}) ||
		!reflect.DeepEqual(p.Slots[p.Result], Value{Kind: resultKind}) {
		return unsupported("external Variant array entry storage or bytecode is invalid", span)
	}
	indexed := count == 2 && p.Slots[p.Parameters[1]].Kind == ValueKindLong
	if count == 2 {
		second := p.Parameters[1]
		kind := p.Slots[second].Kind
		if p.ByRef[1] || order[1] != 1 || second == array || second == p.Result ||
			(kind != ValueKindLong && kind != ValueKindDouble) {
			return unsupported("external Variant array entry storage or bytecode is invalid", span)
		}
		if indexed {
			if len(p.Slots) != 3 || !reflect.DeepEqual(p.Slots[second], Value{Kind: ValueKindLong}) ||
				!externalVariantCode(p.Code, array, second, p.Result, resultKind) {
				return unsupported("external Variant array entry storage or bytecode is invalid", span)
			}
			if args[1].Kind != ValueKindLong {
				return unsupported("external Variant array entry requires an array and Long index", span)
			}
		} else if args[1].Kind != ValueKindDouble || math.IsInf(args[1].Double, 0) || math.IsNaN(args[1].Double) {
			return invalidVariantArray("external Variant total requires a finite Double rate")
		}
	}
	if !indexed && !validExternalSubtotal(p, array) {
		return unsupported("external Variant subtotal storage or bytecode is invalid", span)
	}
	if args[0].Kind != ValueKindArray {
		return unsupported("external Variant array entry requires an array", span)
	}
	if err := checkVariantArrayContext(v.ctx); err != nil {
		return err
	}
	a := args[0].Array
	if !a.isExternal() || a.Lower != 0 || a.Values != nil ||
		indexed && (args[1].Number < math.MinInt32 || args[1].Number > math.MaxInt32) {
		return invalidVariantArray("external Variant array or Long index is invalid")
	}
	n := len(a.external.values)
	if !ValidVariantArrayBounds(a.external.lower, n) || a.external.cost < uint64(n) || a.external.cost > uint64(n+MaxVariantArrayUTF16) {
		return engineFailure("external Variant array snapshot is inconsistent", span)
	}
	if a.external.cost >= v.budget-v.used {
		return &ExecutionError{Code: ErrorBudget, Err: errors.New("Variant array intake leaves no instruction budget"), Span: span}
	}
	v.used += a.external.cost
	return nil
}

func variantArrayElement(lower int32, values []Value, index Value, span source.Span) (Value, error) {
	idx, err := convertInteger(index.Number, index.Kind.Name(), "Long", span)
	if err != nil {
		return Value{}, err
	}
	position := idx - int64(lower)
	if position < 0 || position >= int64(len(values)) {
		return Value{}, &ExecutionError{Code: ErrorSubscriptOutOfRange, Err: errors.New("VBA runtime error 9: Subscript out of range"), Span: span}
	}
	return values[position], nil
}
