// Package vm contains private runtime primitives shared within the VM.
package vm

import (
	"errors"
	"math"
	"slices"

	"github.com/harumiWeb/vba-go/internal/source"
)

func (v *interpreter) call(target uint32, arguments []Value, parameterOrder []uint32, callSpan source.Span, depth uint32) (Value, error) {
	if depth >= v.maxDepth {
		return Value{}, &ExecutionError{Code: ErrorCallDepthLimit, Err: errors.New("Function call depth limit exceeded"), Span: callSpan}
	}
	procedure, ok := v.procedures[target]
	if !ok || procedure.IsSub || len(arguments) != len(parameterOrder) || len(arguments) != len(procedure.Parameters) {
		return Value{}, unsupported("call target or required argument mapping is unavailable", callSpan)
	}
	// Depth zero is reserved for the host entry call. Internal Function
	// calls continue to accept only Long and String formals.
	doubleEntry := depth == 0 && len(procedure.Parameters) == 2 &&
		procedure.Slots[procedure.Result].Kind == ValueKindDouble &&
		procedure.Slots[procedure.Parameters[0]].Kind == ValueKindDouble &&
		procedure.Slots[procedure.Parameters[1]].Kind == ValueKindDouble &&
		procedure.Parameters[0] != procedure.Parameters[1] &&
		!slices.Contains(procedure.Parameters, procedure.Result) && !slices.Contains(procedure.ByRef, true)
	mixedEntry := false
	externalEntry := len(procedure.Parameters) != 0 && procedure.Slots[procedure.Parameters[0]].Kind == ValueKindArray
	if externalEntry {
		if err := v.enterExternalVariant(procedure, arguments, parameterOrder, callSpan, depth); err != nil {
			return Value{}, err
		}
		mixedEntry = len(procedure.Parameters) == 2 && procedure.Slots[procedure.Parameters[1]].Kind == ValueKindDouble
	}
	formalArguments := make([]Value, len(procedure.Parameters))
	mapped := make([]bool, len(procedure.Parameters))
	for i, argument := range arguments {
		index := parameterOrder[i]
		if index >= uint32(len(formalArguments)) || mapped[index] {
			return Value{}, unsupported("call argument does not map uniquely to a formal", callSpan)
		}
		formalType := procedure.Slots[procedure.Parameters[index]].Kind
		if argument.Kind != formalType || formalType != ValueKindLong && formalType != ValueKindString && !doubleEntry && !externalEntry {
			return Value{}, unsupported("call argument type does not match the supported formal", callSpan)
		}
		if argument.Kind == ValueKindDouble && (math.IsNaN(argument.Double) || math.IsInf(argument.Double, 0)) {
			return Value{}, &ExecutionError{Code: ErrorInvalidInput, Err: errors.New("Double argument must be finite"), Span: callSpan}
		}
		if argument.Kind == ValueKindString {
			for range argument.String {
				if err := v.tick(callSpan); err != nil {
					return Value{}, err
				}
			}
			argument.String = slices.Clone(argument.String)
		}
		formalArguments[index], mapped[index] = argument, true
	}
	for _, exists := range mapped {
		if !exists {
			return Value{}, unsupported("call is missing a required Long formal", callSpan)
		}
	}
	extendedDouble := doubleEntry && len(procedure.Slots) > 3
	straightDouble := false
	if extendedDouble {
		straightDouble = validDoubleLocalFrame(procedure)
		if len(v.procedures) != 1 || !straightDouble && !validDoubleLocalIfFrame(procedure) {
			return Value{}, unsupported("Double local frame requires proved stores and later reads", callSpan)
		}
	}
	parentSlots := v.slots
	parentCells := v.cells
	parentDepth, parentRoundFrame := v.depth, v.roundFrame
	parentExternalEntry := v.externalVariantFrame
	parentDoubleLocalFrame := v.doubleLocalFrame
	parentArrays := v.arrays
	parentDynamicArrays := v.dynamicArrays
	parentResult, parentHasResult, parentResultSpan := v.result, v.hasResult, v.resultSpan
	frame := make(Storage, len(procedure.Slots))
	for location, value := range procedure.Slots {
		if value.Kind == ValueKindArray && value.Array.isExternal() {
			return Value{}, unsupported("Function storage prototype contains an external payload", callSpan)
		}
		frame[location] = value
	}
	arrays, err := v.makeArrays(procedure.Arrays, callSpan)
	if err != nil {
		return Value{}, err
	}
	for i, location := range procedure.Parameters {
		if _, ok := frame[location]; !ok {
			return Value{}, unsupported("Function parameter slot is unavailable", callSpan)
		}
		frame[location] = formalArguments[i]
	}
	v.slots = frame
	v.arrays = arrays
	v.dynamicArrays = makeDynamicArrays(procedure.DynamicArrays)
	v.cells = makeCells(frame)
	v.depth = depth + 1
	v.roundFrame = mixedEntry || straightDouble || doubleEntry && len(frame) == 3 && len(procedure.Arrays) == 0 &&
		len(procedure.DynamicArrays) == 0 && (len(procedure.ByRef) == 0 || len(procedure.ByRef) == 2)
	v.result, v.hasResult, v.resultSpan = procedure.Result, true, source.Span{}
	v.externalVariantFrame = externalEntry
	v.doubleLocalFrame = straightDouble
	exit, err := v.execute(procedure.Code)
	v.externalVariantFrame = parentExternalEntry
	v.doubleLocalFrame = parentDoubleLocalFrame
	result, resultOK := v.readSlot(procedure.Result)
	resultSpan := v.resultSpan
	if depth == 0 {
		v.entryResultSpan = resultSpan
	}
	v.slots = parentSlots
	v.arrays = parentArrays
	v.dynamicArrays = parentDynamicArrays
	v.cells = parentCells
	v.depth, v.roundFrame = parentDepth, parentRoundFrame
	v.result, v.hasResult, v.resultSpan = parentResult, parentHasResult, parentResultSpan
	if err != nil {
		return Value{}, err
	}
	if !exit {
		// Normal fall-through and Exit Function both return the Function result slot.
	}
	if !resultOK || result.Kind != procedure.Slots[procedure.Result].Kind {
		return Value{}, unsupported("Function result slot is unavailable", callSpan)
	}
	return result, nil
}

func (v *interpreter) callSub(instruction Instruction) error {
	if v.depth >= v.maxDepth {
		return &ExecutionError{Code: ErrorCallDepthLimit, Err: errors.New("procedure call depth limit exceeded"), Span: instruction.Span}
	}
	procedure, ok := v.procedures[instruction.CallTarget]
	if !ok || !procedure.IsSub || len(instruction.ByRefArguments) != len(procedure.Parameters) {
		return unsupported("Sub call target or argument mapping is unavailable", instruction.Span)
	}
	if len(procedure.ByRef) != len(procedure.Parameters) {
		return unsupported("Sub parameter passing metadata is unavailable", instruction.Span)
	}
	parentSlots, parentCells, parentDepth, parentArrays, parentDynamicArrays := v.slots, v.cells, v.depth, v.arrays, v.dynamicArrays
	parentResult, parentHasResult, parentResultSpan := v.result, v.hasResult, v.resultSpan
	frame := make(Storage, len(procedure.Slots))
	for location, value := range procedure.Slots {
		if value.Kind == ValueKindArray && value.Array.isExternal() {
			return unsupported("Sub storage prototype contains an external payload", instruction.Span)
		}
		frame[location] = value
	}
	arrays, err := v.makeArrays(procedure.Arrays, instruction.Span)
	if err != nil {
		return err
	}
	cells := makeCells(frame)
	mapped := make([]bool, len(procedure.Parameters))
	actualByFormal := make([]ByRefArgument, len(procedure.Parameters))
	for _, argument := range instruction.ByRefArguments {
		formal := argument.Parameter
		if formal >= uint32(len(procedure.Parameters)) {
			return unsupported("Sub argument formal ordinal is out of range", instruction.Span)
		}
		if mapped[formal] {
			return unsupported("Sub arguments map to a duplicate formal", instruction.Span)
		}
		if !procedure.ByRef[formal] {
			return unsupported("Sub argument does not map to a ByRef formal", instruction.Span)
		}
		actualByFormal[formal] = argument
		mapped[formal] = true
	}
	for formal, argument := range actualByFormal {
		if !mapped[formal] {
			return unsupported("Sub call is missing a required ByRef formal", instruction.Span)
		}
		var cell *Value
		if arrayRef := argument.ArrayElement; arrayRef != nil {
			indexValue, evalErr := v.evaluate(arrayRef.Index)
			if evalErr != nil {
				return evalErr
			}
			position, posErr := v.arrayPosition(Instruction{ArrayLower: arrayRef.Lower, ArrayUpper: arrayRef.Upper, Span: arrayRef.Span}, indexValue)
			if posErr != nil {
				return posErr
			}
			array, exists := v.arrays[argument.Location]
			if !exists || position >= int64(len(array)) {
				return unsupported("array storage unavailable", arrayRef.Span)
			}
			cell = &array[position]
		} else {
			cell = parentCells[argument.Location]
			if cell == nil {
				value, exists := parentSlots[argument.Location]
				if !exists {
					return unsupported("ByRef actual has no caller storage", instruction.Span)
				}
				cell = new(Value)
				*cell = value
				if parentCells == nil {
					parentCells = make(map[Location]*Value)
				}
				parentCells[argument.Location] = cell
			}
		}
		cells[procedure.Parameters[formal]] = cell
	}
	v.slots, v.cells, v.depth, v.arrays = frame, cells, parentDepth+1, arrays
	v.dynamicArrays = makeDynamicArrays(procedure.DynamicArrays)
	v.hasResult = false
	_, err = v.execute(procedure.Code)
	v.slots, v.cells, v.depth, v.arrays = parentSlots, parentCells, parentDepth, parentArrays
	v.dynamicArrays = parentDynamicArrays
	v.result, v.hasResult, v.resultSpan = parentResult, parentHasResult, parentResultSpan
	return err
}
