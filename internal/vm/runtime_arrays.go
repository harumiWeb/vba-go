// Package vm contains private runtime primitives shared within the VM.
package vm

import (
	"errors"
	"slices"

	"github.com/harumiWeb/vba-go/internal/source"
)

func makeDynamicArrays(specs map[Location]source.Span) map[Location]dynamicArray {
	arrays := make(map[Location]dynamicArray, len(specs))
	for location := range specs {
		arrays[location] = dynamicArray{}
	}
	return arrays
}

func (v *interpreter) makeArrays(specs map[Location]ArraySpec, span source.Span) (map[Location][]Value, error) {
	arrays := make(map[Location][]Value, len(specs))
	locations := make([]Location, 0, len(specs))
	for location := range specs {
		locations = append(locations, location)
	}
	slices.Sort(locations)
	for _, location := range locations {
		spec := specs[location]
		site := spec.Span
		if !site.HasLocation() {
			site = span
		}
		size := int64(spec.Upper) - int64(spec.Lower) + 1
		if size <= 0 || size > 1_000_000 {
			return nil, unsupported("array size is invalid", site)
		}
		for range size {
			if err := v.tick(site); err != nil {
				return nil, err
			}
		}
		values := make([]Value, int(size))
		for i := range values {
			values[i] = Value{Kind: ValueKindLong}
		}
		arrays[location] = values
	}
	return arrays, nil
}

func (v *interpreter) arrayPosition(instruction Instruction, index Value) (int64, error) {
	if index.Kind != ValueKindInteger && index.Kind != ValueKindLong {
		return 0, unsupported("array index is not Integer or Long", instruction.Span)
	}
	idx, err := convertInteger(index.Number, index.Kind.Name(), "Long", instruction.Span)
	if err != nil {
		return 0, err
	}
	if idx < int64(instruction.ArrayLower) || idx > int64(instruction.ArrayUpper) {
		return 0, &ExecutionError{Code: ErrorSubscriptOutOfRange, Err: errors.New("VBA runtime error 9: Subscript out of range"), Span: instruction.Span}
	}
	return idx - int64(instruction.ArrayLower), nil
}

func dynamicArrayPosition(instruction Instruction, index Value, array dynamicArray) (int64, error) {
	if index.Kind != ValueKindInteger && index.Kind != ValueKindLong {
		return 0, unsupported("array index is not Integer or Long", instruction.Span)
	}
	idx, err := convertInteger(index.Number, index.Kind.Name(), "Long", instruction.Span)
	if err != nil {
		return 0, err
	}
	if idx < int64(array.Lower) || idx > int64(array.Upper) {
		return 0, &ExecutionError{Code: ErrorSubscriptOutOfRange, Err: errors.New("VBA runtime error 9: Subscript out of range"), Span: instruction.Span}
	}
	return idx - int64(array.Lower), nil
}
