// Package vm contains the private execution value, storage, bytecode, and
// interpreter primitives shared by compiler-owned lowering and execution.
package vm

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

// Execute runs a lowered program under a positive instruction budget.
func Execute(ctx context.Context, program []Instruction, slots Storage, budget uint64) (Result, error) {
	if ctx == nil || budget == 0 {
		return Result{}, &ExecutionError{Code: ErrorInvalidInput, Err: errors.New("context and positive budget are required")}
	}
	runner := interpreter{ctx: ctx, budget: budget, slots: slots}
	if _, err := runner.execute(program); err != nil {
		return Result{}, err
	}
	return Result{Slots: runner.slots, Used: runner.used}, nil
}

// ExecuteFunction runs a closed set of Long Functions with a shared operation
// budget and cancellation context. Frames own distinct slots.
func ExecuteFunction(ctx context.Context, procedures map[uint32]Procedure, entry uint32, argument int32, budget uint64, maxDepth uint32) (Result, error) {
	return ExecuteFunctionValue(ctx, procedures, entry, Value{Kind: ValueKindLong, Number: int64(argument)}, budget, maxDepth)
}

// ExecuteFunctionValue runs a closed function set with one explicitly tagged argument.
func ExecuteFunctionValue(ctx context.Context, procedures map[uint32]Procedure, entry uint32, argument Value, budget uint64, maxDepth uint32) (Result, error) {
	if ctx == nil || budget == 0 || maxDepth == 0 {
		return Result{}, &ExecutionError{Code: ErrorInvalidInput, Err: errors.New("context, positive budget, and call depth limit are required")}
	}
	runner := interpreter{ctx: ctx, budget: budget, procedures: procedures, maxDepth: maxDepth}
	value, err := runner.call(entry, []Value{argument}, []uint32{0}, source.Span{}, 0)
	if err != nil {
		return Result{}, err
	}
	return Result{Slots: Storage{}, Value: value, ResultSpan: runner.entryResultSpan, Used: runner.used}, nil
}

// ExecuteFunctionValues runs a closed function set with explicitly tagged arguments.
func ExecuteFunctionValues(ctx context.Context, procedures map[uint32]Procedure, entry uint32, arguments []Value, budget uint64, maxDepth uint32) (Result, error) {
	if ctx == nil || budget == 0 || maxDepth == 0 {
		return Result{}, &ExecutionError{Code: ErrorInvalidInput, Err: errors.New("context, positive budget, and call depth limit are required")}
	}
	runner := interpreter{ctx: ctx, budget: budget, procedures: procedures, maxDepth: maxDepth}
	order := make([]uint32, len(arguments))
	for i := range order {
		order[i] = uint32(i)
	}
	value, err := runner.call(entry, arguments, order, source.Span{}, 0)
	if err != nil {
		return Result{}, err
	}
	return Result{Slots: Storage{}, Value: value, ResultSpan: runner.entryResultSpan, Used: runner.used}, nil
}

// ExecuteSub runs one prepared Sub entry without manufacturing a VBA return value.
func ExecuteSub(ctx context.Context, procedures map[uint32]Procedure, entry uint32, budget uint64, maxDepth uint32) error {
	if ctx == nil || budget == 0 || maxDepth == 0 {
		return &ExecutionError{Code: ErrorInvalidInput, Err: errors.New("context, positive budget, and call depth limit are required")}
	}
	runner := interpreter{ctx: ctx, budget: budget, procedures: procedures, maxDepth: maxDepth}
	return runner.callSub(Instruction{Op: CallSub, CallTarget: entry})
}

type interpreter struct {
	ctx              context.Context
	budget           uint64
	used             uint64
	slots            Storage
	cells            map[Location]*Value
	procedures       map[uint32]Procedure
	maxDepth         uint32
	depth            uint32
	roundFrame       bool
	doubleLocalFrame bool
	arrays           map[Location][]Value
	dynamicArrays    map[Location]dynamicArray
	result           Location
	hasResult        bool
	resultSpan       source.Span
	entryResultSpan  source.Span
	exitFor          bool
	exitDo           bool

	externalVariantFrame bool
}

func (v *interpreter) tick(span source.Span) error {
	if err := v.ctx.Err(); err != nil {
		return &ExecutionError{Code: ErrorCancelled, Err: err, Span: span}
	}
	if v.used >= v.budget {
		return &ExecutionError{Code: ErrorBudget, Err: errors.New("instruction budget exhausted"), Span: span}
	}
	v.used++
	return nil
}

func (v *interpreter) execute(program []Instruction) (bool, error) {
	for _, instruction := range program {
		if err := v.tick(instruction.Span); err != nil {
			return false, err
		}
		switch instruction.Op {
		case AssignBoolean:
			value, err := v.evaluate(instruction.Value)
			if err != nil {
				return false, err
			}
			if value.Kind != ValueKindBoolean {
				return false, unsupported("Boolean assignment source is not Boolean", instruction.Span)
			}
			if err := v.storeTypedCell(instruction.Location, ValueKindBoolean, value, instruction.Span); err != nil {
				return false, err
			}
		case AssignString:
			value, err := v.evaluate(instruction.Value)
			if err != nil {
				return false, err
			}
			if value.Kind != ValueKindString {
				return false, unsupported("String assignment source is not String", instruction.Span)
			}
			if _, exists := v.readSlot(instruction.Location); !exists {
				return false, unsupported("assignment target has no String slot", instruction.Span)
			}
			for range value.String {
				if err := v.tick(instruction.Span); err != nil {
					return false, err
				}
			}
			if err := v.storeTypedCell(instruction.Location, ValueKindString, value, instruction.Span); err != nil {
				return false, err
			}
			if v.hasResult && instruction.Location == v.result {
				v.resultSpan = instruction.ValueSpan
			}
		case AssignLong:
			value, err := v.evaluate(instruction.Value)
			if err != nil {
				return false, err
			}
			number, err := convertInteger(value.Number, value.Kind.Name(), instruction.Type, instruction.Span)
			if err != nil {
				return false, err
			}
			if err := v.storeTypedCell(instruction.Location, ValueKindLong, Value{Kind: ValueKindLong, Number: number}, instruction.Span); err != nil {
				return false, err
			}
		case AssignDouble:
			rhs := instruction.Value
			if len(rhs) != 0 {
				last := rhs[len(rhs)-1]
				if last.Op == Convert && last.From == "Integer" && last.To == "Double" &&
					(!v.doubleLocalFrame || instruction.Location == v.result) {
					return false, unsupported("Integer store conversion requires a straight-line Double local", last.Span)
				}
			}
			value, err := v.evaluate(rhs)
			if err != nil {
				return false, err
			}
			if value.Kind != ValueKindDouble {
				return false, unsupported("Double assignment source is not Double", instruction.Span)
			}
			if err := v.storeTypedCell(instruction.Location, ValueKindDouble, value, instruction.Span); err != nil {
				return false, err
			}
		case AssignVariant:
			value, err := v.evaluate(instruction.Value)
			if err != nil {
				return false, err
			}
			if value.Kind != ValueKindLong && value.Kind != ValueKindString && value.Kind != ValueKindBoolean && value.Kind != ValueKindNull && value.Kind != ValueKindDouble && value.Kind != ValueKindArray {
				return false, unsupported("Variant assignment source is outside the supported scalar and array value slice", instruction.Span)
			}
			if err := v.storeTypedCell(instruction.Location, ValueKindEmpty, value, instruction.Span); err != nil {
				return false, err
			}
		case AssignArrayLong:
			value, err := v.evaluate(instruction.Value)
			if err != nil {
				return false, err
			}
			number, err := convertInteger(value.Number, value.Kind.Name(), "Long", instruction.Span)
			if err != nil {
				return false, err
			}
			index, err := v.evaluate(instruction.Condition)
			if err != nil {
				return false, err
			}
			position, err := v.arrayPosition(instruction, index)
			if err != nil {
				return false, err
			}
			array, ok := v.arrays[instruction.Location]
			if !ok || position >= int64(len(array)) {
				return false, unsupported("array storage unavailable", instruction.Span)
			}
			array[position] = Value{Kind: ValueKindLong, Number: number}
			v.arrays[instruction.Location] = array
		case AssignArrayString:
			value, err := v.evaluate(instruction.Value)
			if err != nil {
				return false, err
			}
			if value.Kind != ValueKindString {
				return false, unsupported("dynamic String array assignment requires a String value", instruction.Span)
			}
			array, ok := v.dynamicArrays[instruction.Location]
			if !ok || array.Values == nil {
				return false, &ExecutionError{Code: ErrorSubscriptOutOfRange, Err: errors.New("VBA runtime error 9: Subscript out of range"), Span: instruction.Span}
			}
			index, err := v.evaluate(instruction.Condition)
			if err != nil {
				return false, err
			}
			position, err := dynamicArrayPosition(instruction, index, array)
			if err != nil {
				return false, err
			}
			for range value.String {
				if err := v.tick(instruction.Span); err != nil {
					return false, err
				}
			}
			array.Values[position] = Value{Kind: ValueKindString, String: slices.Clone(value.String)}
			v.dynamicArrays[instruction.Location] = array
		case ReDimArrayString:
			lowerValue, err := v.evaluate(instruction.Start)
			if err != nil {
				return false, err
			}
			upperValue, err := v.evaluate(instruction.End)
			if err != nil {
				return false, err
			}
			lower, err := convertInteger(lowerValue.Number, lowerValue.Kind.Name(), "Long", instruction.Span)
			if err != nil {
				return false, err
			}
			upper, err := convertInteger(upperValue.Number, upperValue.Kind.Name(), "Long", instruction.Span)
			if err != nil {
				return false, err
			}
			if lower < -1<<31 || lower > 1<<31-1 || upper < -1<<31 || upper > 1<<31-1 || lower > upper {
				return false, unsupported("ReDim bounds are outside the supported ordered Long range", instruction.Span)
			}
			size := upper - lower + 1
			if size <= 0 || size > 1_000_000 {
				return false, unsupported("dynamic array size exceeds the supported limit", instruction.Span)
			}
			var previous dynamicArray
			if instruction.ArrayPreserve {
				if v.dynamicArrays == nil {
					return false, engineFailure("dynamic array frame storage is unavailable", instruction.Span)
				}
				var exists bool
				previous, exists = v.dynamicArrays[instruction.Location]
				if !exists {
					return false, unsupported("ReDim Preserve target is not a dynamic String array", instruction.Span)
				}
				if previous.Values != nil {
					previousSize := int64(previous.Upper) - int64(previous.Lower) + 1
					if previous.Lower > previous.Upper || previousSize != int64(len(previous.Values)) {
						return false, engineFailure("dynamic array descriptor bounds do not match its storage", instruction.Span)
					}
					if lower != int64(previous.Lower) {
						return false, &ExecutionError{Code: ErrorSubscriptOutOfRange, Err: errors.New("VBA runtime error 9: Subscript out of range"), Span: instruction.Span}
					}
					for _, value := range previous.Values {
						if value.Kind != ValueKindString {
							return false, engineFailure("dynamic String array contains a non-String value", instruction.Span)
						}
					}
				}
			}
			for range size {
				if err := v.tick(instruction.Span); err != nil {
					return false, err
				}
			}
			if instruction.ArrayPreserve && previous.Values != nil {
				preservedUpper := min(upper, int64(previous.Upper))
				for index := int64(previous.Lower); index <= preservedUpper; index++ {
					for range previous.Values[index-int64(previous.Lower)].String {
						if err := v.tick(instruction.Span); err != nil {
							return false, err
						}
					}
				}
			}
			values := make([]Value, int(size))
			for i := range values {
				values[i] = Value{Kind: ValueKindString}
			}
			if v.dynamicArrays == nil {
				return false, engineFailure("dynamic array frame storage is unavailable", instruction.Span)
			}
			if _, ok := v.dynamicArrays[instruction.Location]; !ok {
				return false, unsupported("ReDim target is not a dynamic String array", instruction.Span)
			}
			if instruction.ArrayPreserve && previous.Values != nil {
				preservedUpper := min(upper, int64(previous.Upper))
				for index := int64(previous.Lower); index <= preservedUpper; index++ {
					values[index-lower] = Value{Kind: ValueKindString, String: slices.Clone(previous.Values[index-int64(previous.Lower)].String)}
				}
			}
			v.dynamicArrays[instruction.Location] = dynamicArray{Lower: int32(lower), Upper: int32(upper), Values: values}
		case For:
			exit, err := v.loop(instruction)
			if err != nil || exit {
				return exit, err
			}
		case DoWhile:
			for {
				if err := v.tick(instruction.Span); err != nil {
					return false, err
				}
				condition, err := v.evaluate(instruction.Condition)
				if err != nil {
					return false, err
				}
				if condition.Kind != ValueKindBoolean {
					return false, unsupported("Do loop condition is not Boolean", instruction.Span)
				}
				if condition.Boolean == instruction.Until {
					break
				}
				exit, err := v.execute(instruction.Body)
				if err != nil {
					return false, err
				}
				if exit {
					if v.exitDo {
						v.exitDo = false
						break
					}
					return true, nil
				}
			}
		case If:
			condition, err := v.evaluate(instruction.Condition)
			if err != nil {
				return false, err
			}
			if condition.Kind != ValueKindBoolean {
				return false, unsupported("If condition is not Boolean", instruction.Span)
			}
			branch := instruction.Else
			if condition.Boolean {
				branch = instruction.Then
			}
			exit, err := v.execute(branch)
			if err != nil || exit {
				return exit, err
			}
		case ExitFunction:
			return true, nil
		case ExitFor:
			v.exitFor = true
			return true, nil
		case ExitDo:
			v.exitDo = true
			return true, nil
		case CallFunction:
			return false, engineFailure("call bytecode is only valid in an expression", instruction.Span)
		case CallSub:
			if err := v.callSub(instruction); err != nil {
				return false, err
			}
		default:
			return false, engineFailure("invalid statement bytecode opcode", instruction.Span)
		}
	}
	return false, nil
}

func (v *interpreter) loop(instruction Instruction) (bool, error) {
	start, err := v.evaluate(instruction.Start)
	if err != nil {
		return false, err
	}
	end, err := v.evaluate(instruction.End)
	if err != nil {
		return false, err
	}
	step, err := v.evaluate(instruction.Step)
	if err != nil {
		return false, err
	}
	startNumber, err := convertInteger(start.Number, start.Kind.Name(), "Long", instruction.Span)
	if err != nil {
		return false, err
	}
	if end.Kind != ValueKindInteger && end.Kind != ValueKindLong {
		return false, unsupported("For end type is not numeric Integer/Long", instruction.Span)
	}
	if step.Kind != ValueKindInteger && step.Kind != ValueKindLong {
		return false, unsupported("For step type is not numeric Integer/Long", instruction.Span)
	}
	if _, exists := v.readSlot(instruction.Counter); !exists {
		return false, unsupported("For counter has no Long slot", instruction.Span)
	}
	v.writeSlot(instruction.Counter, Value{Kind: ValueKindLong, Number: startNumber})
	for {
		if err := v.tick(instruction.Span); err != nil {
			return false, err
		}
		counterValue, _ := v.readSlot(instruction.Counter)
		counter := counterValue.Number
		if step.Number >= 0 && counter > end.Number || step.Number < 0 && counter < end.Number {
			return false, nil
		}
		exit, err := v.execute(instruction.Body)
		if err != nil {
			return exit, err
		}
		if exit {
			if v.exitDo {
				return true, nil
			}
			if !v.exitFor {
				return true, nil
			}
			v.exitFor = false
			return false, nil
		}
		counterValue, _ = v.readSlot(instruction.Counter)
		counter = counterValue.Number
		advanced, err := convertInteger(counter+step.Number, "Long", "Long", instruction.Span)
		if err != nil {
			return false, err
		}
		v.writeSlot(instruction.Counter, Value{Kind: ValueKindLong, Number: advanced})
	}
}

func (v *interpreter) evaluate(program []Instruction) (Value, error) {
	stack := make([]Value, 0, 8)
	lastSpan := source.Span{}
	for _, instruction := range program {
		lastSpan = instruction.Span
		if err := v.tick(instruction.Span); err != nil {
			return Value{}, err
		}
		switch instruction.Op {
		case PushString:
			for range instruction.String {
				if err := v.tick(instruction.Span); err != nil {
					return Value{}, err
				}
			}
			stack = append(stack, Value{Kind: ValueKindString, String: slices.Clone(instruction.String)})
		case PushInteger:
			stack = append(stack, Value{Kind: ValueKindInteger, Number: instruction.Integer})
		case PushLong:
			stack = append(stack, Value{Kind: ValueKindLong, Number: instruction.Integer})
		case PushBoolean:
			stack = append(stack, Value{Kind: ValueKindBoolean, Boolean: instruction.Boolean})
		case PushNull:
			stack = append(stack, Value{Kind: ValueKindNull})
		case LoadLong, LoadString, LoadVariant, LoadDouble:
			kind := ValueKindLong
			if instruction.Op == LoadString {
				kind = ValueKindString
			} else if instruction.Op == LoadVariant {
				kind = ValueKindEmpty
			} else if instruction.Op == LoadDouble {
				kind = ValueKindDouble
			}
			value, err := v.loadTypedCell(instruction.Location, kind, instruction.Span)
			if err != nil {
				return Value{}, err
			}
			stack = append(stack, value)
		case CallIntrinsic:
			var err error
			stack, err = v.evaluateIntrinsic(instruction, stack)
			if err != nil {
				return Value{}, err
			}
		case ArrayBound:
			if instruction.Intrinsic != intrinsic.LBound && instruction.Intrinsic != intrinsic.UBound || instruction.ArrayBoundUpper != (instruction.Intrinsic == intrinsic.UBound) {
				return Value{}, engineFailure("array bounds opcode has inconsistent intrinsic metadata", instruction.Span)
			}
			array, ok := v.dynamicArrays[instruction.Location]
			if !ok {
				return Value{}, engineFailure("array bounds descriptor is unavailable", instruction.Span)
			}
			if array.Values == nil {
				return Value{}, &ExecutionError{Code: ErrorSubscriptOutOfRange, Err: errors.New("VBA runtime error 9: Subscript out of range"), Span: instruction.Span}
			}
			if int64(array.Upper)-int64(array.Lower)+1 != int64(len(array.Values)) {
				return Value{}, engineFailure("dynamic array bounds descriptor is inconsistent", instruction.Span)
			}
			bound := array.Lower
			if instruction.ArrayBoundUpper {
				bound = array.Upper
			}
			stack = append(stack, Value{Kind: ValueKindLong, Number: int64(bound)})
		case ArrayValueBound:
			if instruction.Intrinsic != intrinsic.LBound && instruction.Intrinsic != intrinsic.UBound || instruction.ArrayBoundUpper != (instruction.Intrinsic == intrinsic.UBound) {
				return Value{}, engineFailure("Variant array bounds opcode metadata is inconsistent", instruction.Span)
			}
			value, ok := v.readSlot(instruction.Location)
			if !ok || value.Kind != ValueKindArray || value.Array == nil || value.Array.isExternal() != v.externalVariantFrame {
				return Value{}, unsupported("bounds of non-array Variant values are outside the supported profile", instruction.Span)
			}
			lower, count := value.Array.Lower, len(value.Array.Values)
			if external := value.Array.external; external != nil {
				lower, count = external.lower, len(external.values)
			}
			bound := int64(lower)
			if instruction.ArrayBoundUpper {
				bound += int64(count) - 1
			}
			stack = append(stack, Value{Kind: ValueKindLong, Number: bound})
		case LoadArrayLong:
			index, err := v.evaluate(instruction.Value)
			if err != nil {
				return Value{}, err
			}
			position, err := v.arrayPosition(instruction, index)
			if err != nil {
				return Value{}, err
			}
			array, ok := v.arrays[instruction.Location]
			if !ok || position >= int64(len(array)) {
				return Value{}, unsupported("array storage unavailable", instruction.Span)
			}
			stack = append(stack, array[position])
		case LoadArrayString:
			index, err := v.evaluate(instruction.Value)
			if err != nil {
				return Value{}, err
			}
			array, ok := v.dynamicArrays[instruction.Location]
			if !ok || array.Values == nil {
				return Value{}, &ExecutionError{Code: ErrorSubscriptOutOfRange, Err: errors.New("VBA runtime error 9: Subscript out of range"), Span: instruction.Span}
			}
			position, err := dynamicArrayPosition(instruction, index, array)
			if err != nil {
				return Value{}, err
			}
			stack = append(stack, array.Values[position])
		case LoadArrayValueString, LoadArrayValueVariant:
			value, ok := v.readSlot(instruction.Location)
			external := instruction.Op == LoadArrayValueVariant
			if !ok || value.Kind != ValueKindArray || value.Array == nil || external != value.Array.isExternal() ||
				external && !v.externalVariantFrame {
				return Value{}, unsupported("array element access requires a Variant-held array value", instruction.Span)
			}
			index, err := v.evaluate(instruction.Value)
			if err != nil {
				return Value{}, err
			}
			lower, values := value.Array.Lower, value.Array.Values
			if external {
				lower, values = value.Array.external.lower, value.Array.external.values
			}
			element, err := variantArrayElement(lower, values, index, instruction.Span)
			if err != nil {
				return Value{}, err
			}
			stack = append(stack, element)
		case Convert:
			if len(stack) < 1 {
				return Value{}, engineFailure("bytecode stack underflow at conversion", instruction.Span)
			}
			value := stack[len(stack)-1]
			if value.Kind.Name() != instruction.From {
				return Value{}, unsupported("bytecode conversion source type mismatch", instruction.Span)
			}
			if instruction.From == "Double" && instruction.To == "Double" {
				continue
			}
			if instruction.From == "Integer" && instruction.To == "Double" {
				if value.Number < math.MinInt16 || value.Number > math.MaxInt16 {
					return Value{}, overflow("Integer overflow", instruction.Span)
				}
				stack[len(stack)-1] = Value{Kind: ValueKindDouble, Double: float64(value.Number)}
				continue
			}
			if instruction.From == "Long" && instruction.To == "Double" {
				stack[len(stack)-1] = Value{Kind: ValueKindDouble, Double: float64(value.Number)}
				continue
			}
			number, err := convertInteger(value.Number, instruction.From, instruction.To, instruction.Span)
			if err != nil {
				return Value{}, err
			}
			kind, ok := KindForName(instruction.To)
			if !ok {
				return Value{}, unsupported("conversion target type is unknown", instruction.Span)
			}
			stack[len(stack)-1] = Value{Kind: kind, Number: number}
		case Add, Subtract, Multiply:
			if len(stack) < 2 {
				return Value{}, engineFailure("bytecode stack underflow at arithmetic", instruction.Span)
			}
			right, left := stack[len(stack)-1], stack[len(stack)-2]
			stack = stack[:len(stack)-2]
			if left.Kind.Name() != instruction.Type || right.Kind.Name() != instruction.Type {
				return Value{}, unsupported("bytecode arithmetic operand type mismatch", instruction.Span)
			}
			if instruction.Type == "Double" {
				if left.Kind != ValueKindDouble || right.Kind != ValueKindDouble {
					return Value{}, unsupported("Double arithmetic operand type mismatch", instruction.Span)
				}
				var result float64
				switch instruction.Op {
				case Add:
					result = left.Double + right.Double
				case Subtract:
					result = left.Double - right.Double
				case Multiply:
					result = left.Double * right.Double
				}
				if math.IsInf(result, 0) || math.IsNaN(result) {
					return Value{}, overflow("Double arithmetic overflow", instruction.Span)
				}
				stack = append(stack, Value{Kind: ValueKindDouble, Double: result})
				continue
			}
			var result int64
			switch instruction.Op {
			case Add:
				result = left.Number + right.Number
			case Subtract:
				result = left.Number - right.Number
			case Multiply:
				result = left.Number * right.Number
			}
			result, err := convertInteger(result, instruction.Type, instruction.Type, instruction.Span)
			if err != nil {
				return Value{}, err
			}
			kind, ok := KindForName(instruction.Type)
			if !ok {
				return Value{}, unsupported("arithmetic result type is unknown", instruction.Span)
			}
			stack = append(stack, Value{Kind: kind, Number: result})
		case Compare:
			if len(stack) < 2 {
				return Value{}, engineFailure("bytecode stack underflow at comparison", instruction.Span)
			}
			right, left := stack[len(stack)-1], stack[len(stack)-2]
			stack = stack[:len(stack)-2]
			if left.Kind.Name() != instruction.Type || right.Kind.Name() != instruction.Type {
				return Value{}, unsupported("bytecode comparison operand type mismatch", instruction.Span)
			}
			if instruction.Type == "Double" {
				if instruction.Operator != ">" || math.IsNaN(left.Double) || math.IsNaN(right.Double) ||
					math.IsInf(left.Double, 0) || math.IsInf(right.Double, 0) {
					return Value{}, unsupported("Double comparison requires finite operands and greater-than", instruction.Span)
				}
				stack = append(stack, Value{Kind: ValueKindBoolean, Boolean: left.Double > right.Double})
				continue
			}
			if instruction.Type != "Integer" && instruction.Type != "Long" {
				return Value{}, unsupported("bytecode comparison operand type mismatch", instruction.Span)
			}
			var result bool
			switch instruction.Operator {
			case "=":
				result = left.Number == right.Number
			case "<>":
				result = left.Number != right.Number
			case "<":
				result = left.Number < right.Number
			case ">":
				result = left.Number > right.Number
			case "<=":
				result = left.Number <= right.Number
			case ">=":
				result = left.Number >= right.Number
			default:
				return Value{}, unsupported("unsupported bytecode comparison operator", instruction.Span)
			}
			stack = append(stack, Value{Kind: ValueKindBoolean, Boolean: result})
		case CompareString:
			if len(stack) < 2 {
				return Value{}, engineFailure("bytecode stack underflow at String comparison", instruction.Span)
			}
			right, left := stack[len(stack)-1], stack[len(stack)-2]
			stack = stack[:len(stack)-2]
			if left.Kind != ValueKindString || right.Kind != ValueKindString {
				return Value{}, unsupported("bytecode String comparison operand type mismatch", instruction.Span)
			}
			comparison, err := v.compareStrings(left.String, right.String, instruction.Span)
			if err != nil {
				return Value{}, err
			}
			var result bool
			switch instruction.Operator {
			case "=":
				result = comparison == 0
			case "<>":
				result = comparison != 0
			default:
				return Value{}, unsupported("unsupported bytecode String comparison operator", instruction.Span)
			}
			stack = append(stack, Value{Kind: ValueKindBoolean, Boolean: result})
		case NotBoolean:
			if len(stack) < 1 || stack[len(stack)-1].Kind != ValueKindBoolean {
				return Value{}, unsupported("Not bytecode operand is not Boolean", instruction.Span)
			}
			stack[len(stack)-1].Boolean = !stack[len(stack)-1].Boolean
		case AndBoolean, OrBoolean:
			if len(stack) < 2 {
				return Value{}, engineFailure("bytecode stack underflow at Boolean binary operator", instruction.Span)
			}
			right, left := stack[len(stack)-1], stack[len(stack)-2]
			if left.Kind != ValueKindBoolean || right.Kind != ValueKindBoolean {
				return Value{}, unsupported("Boolean binary opcode operand type mismatch", instruction.Span)
			}
			result := left.Boolean && right.Boolean
			if instruction.Op == OrBoolean {
				result = left.Boolean || right.Boolean
			}
			stack = append(stack[:len(stack)-2], Value{Kind: ValueKindBoolean, Boolean: result})
		case ConcatString:
			if len(stack) < 2 {
				return Value{}, engineFailure("bytecode stack underflow at String concatenation", instruction.Span)
			}
			right, left := stack[len(stack)-1], stack[len(stack)-2]
			if left.Kind != ValueKindString || right.Kind != ValueKindString {
				return Value{}, unsupported("bytecode String concatenation operand type mismatch", instruction.Span)
			}
			maxInt := int(^uint(0) >> 1)
			if len(left.String) > maxInt-len(right.String) || uint64(len(left.String))+uint64(len(right.String)) > v.budget-v.used {
				return Value{}, &ExecutionError{Code: ErrorBudget, Err: errors.New("String concatenation exceeds the available execution budget"), Span: instruction.Span}
			}
			result := make([]uint16, 0, len(left.String)+len(right.String))
			for _, part := range [][]uint16{left.String, right.String} {
				for _, unit := range part {
					if err := v.tick(instruction.Span); err != nil {
						return Value{}, err
					}
					result = append(result, unit)
				}
			}
			stack = append(stack[:len(stack)-2], Value{Kind: ValueKindString, String: result})
		case CallFunction:
			procedure, exists := v.procedures[instruction.CallTarget]
			if !exists || procedure.IsSub || len(instruction.Arguments) != len(instruction.ArgumentParameters) || len(instruction.Arguments) != len(procedure.Parameters) {
				return Value{}, unsupported("call target or required argument mapping is unavailable", instruction.Span)
			}
			actualsByFormal := make([][]Instruction, len(procedure.Parameters))
			mapped := make([]bool, len(procedure.Parameters))
			for i, expression := range instruction.Arguments {
				formal := instruction.ArgumentParameters[i]
				if formal >= uint32(len(actualsByFormal)) || mapped[formal] {
					return Value{}, unsupported("call argument does not map uniquely to a formal", instruction.Span)
				}
				actualsByFormal[formal] = expression
				mapped[formal] = true
			}
			arguments := make([]Value, len(actualsByFormal))
			parameterOrder := make([]uint32, len(actualsByFormal))
			for formal, expression := range actualsByFormal {
				if !mapped[formal] {
					return Value{}, unsupported("call is missing a required formal", instruction.Span)
				}
				parameterSlot := procedure.Parameters[formal]
				formalValue, slotExists := procedure.Slots[parameterSlot]
				if !slotExists || formalValue.Kind != ValueKindLong && formalValue.Kind != ValueKindString {
					return Value{}, unsupported("Function parameter slot has an unsupported type", instruction.Span)
				}
				value, err := v.evaluate(expression)
				if err != nil {
					return Value{}, err
				}
				if formalValue.Kind == ValueKindString {
					if value.Kind != ValueKindString {
						return Value{}, unsupported("String Function parameter received a non-String value", instruction.Span)
					}
					arguments[formal] = value
				} else {
					if value.Kind != ValueKindInteger && value.Kind != ValueKindLong {
						return Value{}, unsupported("Long Function parameter received a non-integer value", instruction.Span)
					}
					converted, err := convertInteger(value.Number, value.Kind.Name(), "Long", instruction.Span)
					if err != nil {
						return Value{}, err
					}
					arguments[formal] = Value{Kind: ValueKindLong, Number: converted}
				}
				parameterOrder[formal] = uint32(formal)
			}
			value, err := v.call(instruction.CallTarget, arguments, parameterOrder, instruction.Span, v.depth)
			if err != nil {
				return Value{}, err
			}
			stack = append(stack, value)
		default:
			return Value{}, engineFailure("invalid expression bytecode opcode", instruction.Span)
		}
	}
	if len(stack) != 1 {
		return Value{}, engineFailure("bytecode expression did not leave exactly one value", lastSpan)
	}
	return stack[0], nil
}

func (v *interpreter) compareStrings(left, right []uint16, span source.Span) (int, error) {
	for i := 0; i < min(len(left), len(right)); i++ {
		if err := v.tick(span); err != nil {
			return 0, err
		}
		if left[i] < right[i] {
			return -1, nil
		}
		if left[i] > right[i] {
			return 1, nil
		}
	}
	if len(left) < len(right) {
		return -1, nil
	}
	if len(left) > len(right) {
		return 1, nil
	}
	return 0, nil
}
