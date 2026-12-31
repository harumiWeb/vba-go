// Package vm contains private runtime primitives shared within the VM.
package vm

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"unicode/utf16"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
)

func (v *interpreter) evaluateIntrinsic(instruction Instruction, stack []Value) ([]Value, error) {
	definition, ok := intrinsic.ByID(instruction.Intrinsic)
	if !ok || len(stack) < int(definition.Arity) {
		return nil, unsupported("bytecode intrinsic metadata or arguments are unavailable", instruction.Span)
	}
	arguments := stack[len(stack)-int(definition.Arity):]
	stack = stack[:len(stack)-int(definition.Arity)]
	for position, argument := range arguments {
		kind := argument.Kind.Name()
		// Keep the original metadata precheck order: Mid$ Integer source kinds
		// pass here, then fail its stricter runtime Long check below.
		if !intrinsic.AcceptsKind(definition, position, kind) && !intrinsic.Accepts(definition, position, kind) {
			return nil, unsupported("bytecode intrinsic argument kind does not match its metadata", instruction.Span)
		}
	}
	var result Value
	switch definition.ID {
	case intrinsic.RoundDoubleTwoPlaces:
		number, places := arguments[0], arguments[1]
		if !v.roundFrame || v.depth != 1 || number.Kind != ValueKindDouble ||
			math.IsNaN(number.Double) || math.IsInf(number.Double, 0) || places.Kind != ValueKindLong || places.Number != 2 {
			return nil, unsupported("Round requires a Double entry frame and finite Double and Long 2 arguments", instruction.Span)
		}
		result = Value{Kind: ValueKindDouble, Double: roundDoubleTwoPlaces(number.Double)}
	case intrinsic.Len:
		if arguments[0].Kind != ValueKindString {
			return nil, unsupported("bytecode Len operand is not String", instruction.Span)
		}
		result = Value{Kind: ValueKindLong, Number: int64(len(arguments[0].String))}
	case intrinsic.VarType:
		var code int64
		switch arguments[0].Kind {
		case ValueKindEmpty:
			code = 0
		case ValueKindLong:
			code = 3
		case ValueKindString:
			code = 8
		case ValueKindDouble:
			code = 5
		case ValueKindNull:
			code = 1
		case ValueKindBoolean:
			code = 11
		default:
			return nil, unsupported("VarType value is outside Empty/Long/String/Double/Boolean/Null", instruction.Span)
		}
		result = Value{Kind: ValueKindInteger, Number: code}
	case intrinsic.CVar:
		if arguments[0].Kind != ValueKindString {
			return nil, unsupported("CVar String operand is outside the implemented slice", instruction.Span)
		}
		result = arguments[0]
	case intrinsic.CDbl:
		switch arguments[0].Kind {
		case ValueKindEmpty:
			result = Value{Kind: ValueKindDouble}
		case ValueKindNull:
			return nil, &ExecutionError{Code: ErrorInvalidUseOfNull, Err: errors.New("VBA runtime error 94: Invalid use of Null"), Span: instruction.Span}
		case ValueKindLong:
			result = Value{Kind: ValueKindDouble, Double: float64(arguments[0].Number)}
		case ValueKindDouble:
			result = arguments[0]
		case ValueKindString:
			for range arguments[0].String {
				if err := v.tick(instruction.Span); err != nil {
					return nil, err
				}
			}
			valid, outside := asciiCDblDecimal(arguments[0].String)
			if outside {
				return nil, unsupported("CDbl String form is outside the supported ASCII decimal and uppercase-E exponent profile", instruction.Span)
			}
			if !valid {
				return nil, typeMismatch(instruction.Span)
			}
			text := string(utf16.Decode(arguments[0].String))
			number, err := strconv.ParseFloat(text, 64)
			if math.IsInf(number, 0) {
				return nil, overflow("Double conversion overflow", instruction.Span)
			}
			if (err != nil && !errors.Is(err, strconv.ErrRange)) || math.IsNaN(number) {
				return nil, unsupported("CDbl String value is outside the supported Double range", instruction.Span)
			}
			result = Value{Kind: ValueKindDouble, Double: number}
		default:
			return nil, unsupported("CDbl Variant subtype is outside the implemented Empty/Null slice", instruction.Span)
		}
	case intrinsic.IsNumeric:
		switch argument := arguments[0]; argument.Kind {
		case ValueKindEmpty, ValueKindLong, ValueKindBoolean, ValueKindDouble:
			result = Value{Kind: ValueKindBoolean, Boolean: true}
		case ValueKindNull:
			result = Value{Kind: ValueKindBoolean}
		case ValueKindString:
			for range argument.String {
				if err := v.tick(instruction.Span); err != nil {
					return nil, err
				}
			}
			valid, outsideProfile := asciiIsNumericDecimal(argument.String)
			if outsideProfile {
				return nil, unsupported("IsNumeric String form is outside the supported decimal-dot and uppercase-E exponent profile", instruction.Span)
			}
			result = Value{Kind: ValueKindBoolean, Boolean: valid}
		default:
			return nil, unsupported("IsNumeric Variant subtype is outside the implemented slice", instruction.Span)
		}
	case intrinsic.MidString, intrinsic.MidStringToEnd:
		textValue, startValue := arguments[0], arguments[1]
		if textValue.Kind != ValueKindString || startValue.Kind != ValueKindLong {
			return nil, unsupported("Mid$ arguments are outside the checked String/Long subset", instruction.Span)
		}
		if startValue.Number < 1 {
			return nil, unsupported("Mid$ start and length values are outside the verified runtime subset", instruction.Span)
		}
		if definition.ID == intrinsic.MidString && arguments[2].Kind != ValueKindLong {
			return nil, unsupported("Mid$ arguments are outside the checked String/Long subset", instruction.Span)
		}
		if definition.ID == intrinsic.MidString && arguments[2].Number < 0 {
			return nil, unsupported("Mid$ start and length values are outside the verified runtime subset", instruction.Span)
		}
		start := min(startValue.Number-1, int64(len(textValue.String)))
		end := int64(len(textValue.String))
		if definition.ID == intrinsic.MidString {
			remaining := end - start
			end = start + min(remaining, arguments[2].Number)
		}
		for range end - start {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
		}
		result = Value{Kind: ValueKindString, String: slices.Clone(textValue.String[start:end])}
	case intrinsic.LeftString, intrinsic.RightString:
		textValue, lengthValue := arguments[0], arguments[1]
		if textValue.Kind != ValueKindString || lengthValue.Kind != ValueKindLong {
			return nil, unsupported(definition.Name+" arguments are outside the checked String/Long subset", instruction.Span)
		}
		if lengthValue.Number < 0 {
			return nil, unsupported(definition.Name+" length is outside the verified runtime subset", instruction.Span)
		}
		count := min(lengthValue.Number, int64(len(textValue.String)))
		start := int64(0)
		if definition.ID == intrinsic.RightString {
			start = int64(len(textValue.String)) - count
		}
		end := start + count
		for range count {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
		}
		result = Value{Kind: ValueKindString, String: slices.Clone(textValue.String[start:end])}
	case intrinsic.TrimString:
		textValue := arguments[0]
		if textValue.Kind != ValueKindString {
			return nil, unsupported("Trim$ argument is outside the checked String subset", instruction.Span)
		}
		start, end := 0, len(textValue.String)
		for start < end {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
			if textValue.String[start] != ' ' {
				break
			}
			start++
		}
		for end-start > 1 {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
			if textValue.String[end-1] != ' ' {
				break
			}
			end--
		}
		for range end - start {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
		}
		result = Value{Kind: ValueKindString, String: slices.Clone(textValue.String[start:end])}
	case intrinsic.UCaseString, intrinsic.LCaseString:
		text := arguments[0].String
		// Charge each UTF-16 unit before allocating, as with the Trim family.
		for _, unit := range text {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
			if unit > 0x7f {
				return nil, unsupported(definition.Name+" supports only ASCII String values", instruction.Span)
			}
		}
		first, last, offset := uint16('a'), uint16('z'), int32(-32)
		if definition.ID == intrinsic.LCaseString {
			first, last, offset = 'A', 'Z', 32
		}
		converted := make([]uint16, len(text))
		for i, unit := range text {
			if unit >= first && unit <= last {
				unit = uint16(int32(unit) + offset)
			}
			converted[i] = unit
		}
		result = Value{Kind: ValueKindString, String: converted}
	case intrinsic.RTrimString:
		textValue := arguments[0]
		if textValue.Kind != ValueKindString {
			return nil, unsupported("RTrim$ argument is outside the checked String subset", instruction.Span)
		}
		end := len(textValue.String)
		for end > 0 {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
			if textValue.String[end-1] != ' ' {
				break
			}
			end--
		}
		for range end {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
		}
		result = Value{Kind: ValueKindString, String: slices.Clone(textValue.String[:end])}
	case intrinsic.LTrimString:
		textValue := arguments[0]
		if textValue.Kind != ValueKindString {
			return nil, unsupported("LTrim$ argument is outside the checked String subset", instruction.Span)
		}
		start := 0
		for start < len(textValue.String) {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
			if textValue.String[start] != ' ' {
				break
			}
			start++
		}
		for range len(textValue.String) - start {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
		}
		result = Value{Kind: ValueKindString, String: slices.Clone(textValue.String[start:])}
	case intrinsic.Split:
		textValue, delimiter := arguments[0], arguments[1]
		if textValue.Kind != ValueKindString || delimiter.Kind != ValueKindString {
			return nil, unsupported("Split requires String expression and delimiter", instruction.Span)
		}
		for range textValue.String {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
		}
		for range delimiter.String {
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
		}
		parts := []Value{}
		cloneSegment := func(segment []uint16) ([]uint16, error) {
			for range segment {
				if err := v.tick(instruction.Span); err != nil {
					return nil, err
				}
			}
			if err := v.tick(instruction.Span); err != nil {
				return nil, err
			}
			return slices.Clone(segment), nil
		}
		if len(textValue.String) == 0 {
			// MS-VBAL §6.1.2.11.1.35: Split of a zero-length Expression is empty.
		} else if len(delimiter.String) == 0 {
			segment, err := cloneSegment(textValue.String)
			if err != nil {
				return nil, err
			}
			parts = append(parts, Value{Kind: ValueKindString, String: segment})
		} else {
			start := 0
			for i := 0; i <= len(textValue.String)-len(delimiter.String); {
				matched := true
				for j, unit := range delimiter.String {
					if err := v.tick(instruction.Span); err != nil {
						return nil, err
					}
					if textValue.String[i+j] != unit {
						matched = false
						break
					}
				}
				if matched {
					segment, err := cloneSegment(textValue.String[start:i])
					if err != nil {
						return nil, err
					}
					parts = append(parts, Value{Kind: ValueKindString, String: segment})
					i += len(delimiter.String)
					start = i
				} else {
					i++
				}
			}
			segment, err := cloneSegment(textValue.String[start:])
			if err != nil {
				return nil, err
			}
			parts = append(parts, Value{Kind: ValueKindString, String: segment})
		}
		if uint64(len(parts)) > v.budget-v.used {
			return nil, &ExecutionError{Code: ErrorBudget, Err: errors.New("Split result exceeds the available execution budget"), Span: instruction.Span}
		}
		result = Value{Kind: ValueKindArray, Array: &ArrayValue{Lower: 0, Values: parts}}
	default:
		return nil, unsupported("unknown bytecode intrinsic", instruction.Span)
	}
	resultMatches := result.Kind.Name() == string(definition.Result)
	if definition.Result == intrinsic.VariantType {
		resultMatches = result.Kind != ValueKindUnknown
	}
	if !resultMatches {
		return nil, unsupported("intrinsic result kind does not match its metadata", instruction.Span)
	}
	return append(stack, result), nil
}

// Round the exact binary64 operand to cents, then round back to binary64.
func roundDoubleTwoPlaces(number float64) float64 {
	magnitude := math.Abs(number)
	if magnitude < 0x1p-8 {
		return math.Copysign(0, number)
	}
	// Above this power of two, changing the exact value by at most half
	// a cent cannot move it to a neighboring Double. The boundary is exact.
	if magnitude >= 0x1p46 {
		return number
	}

	const significandBits = 52
	bits := math.Float64bits(magnitude)
	exponent := int(bits>>significandBits) - 1023
	significand := (bits & (1<<significandBits - 1)) | 1<<significandBits
	// The scaled significand fits in 60 bits and the shift is in [7,60].
	scaled := 100 * significand
	shift := significandBits - exponent
	cents := scaled >> shift
	remainder := scaled - (cents << shift)
	half := uint64(1) << (shift - 1)
	if remainder > half || remainder == half && cents&1 != 0 {
		cents++
	}
	// The cents count fits within 53 bits, so the division is the only
	// floating-point rounding in this calculation.
	return math.Copysign(float64(cents)/100, number)
}
