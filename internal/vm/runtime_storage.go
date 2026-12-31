// Package vm contains private runtime primitives shared within the VM.
package vm

import (
	"slices"

	"github.com/harumiWeb/vba-go/internal/source"
)

// Storage maps bound locations to their current runtime values.
type Storage map[Location]Value

func makeCells(slots Storage) map[Location]*Value {
	cells := make(map[Location]*Value, len(slots))
	for location, value := range slots {
		cells[location] = new(value)
	}
	return cells
}

func (v *interpreter) readSlot(location Location) (Value, bool) {
	if cell := v.cells[location]; cell != nil {
		return *cell, true
	}
	value, ok := v.slots[location]
	return value, ok
}

func (v *interpreter) loadTypedCell(location Location, expected ValueKind, span source.Span) (Value, error) {
	value, exists := v.readSlot(location)
	valid := value.Kind == expected
	if expected == ValueKindEmpty {
		valid = value.Kind == ValueKindEmpty || value.Kind == ValueKindLong || value.Kind == ValueKindString || value.Kind == ValueKindBoolean || value.Kind == ValueKindNull || value.Kind == ValueKindDouble || value.Kind == ValueKindArray
	}
	if !exists || !valid || value.Kind == ValueKindArray && value.Array.isExternal() {
		return Value{}, unsupported("local cell is unavailable or has an unexpected value kind", span)
	}
	return value, nil
}

func (v *interpreter) storeTypedCell(location Location, expected ValueKind, value Value, span source.Span) error {
	current, exists := v.readSlot(location)
	if !exists || current.Kind == ValueKindArray && current.Array.isExternal() || value.Kind == ValueKindArray && value.Array.isExternal() {
		return unsupported("assignment target has no local cell", span)
	}
	if expected == ValueKindEmpty {
		if current.Kind != ValueKindEmpty && current.Kind != ValueKindLong && current.Kind != ValueKindString && current.Kind != ValueKindBoolean && current.Kind != ValueKindNull && current.Kind != ValueKindDouble && current.Kind != ValueKindArray {
			return unsupported("Variant target contains an unsupported value kind", span)
		}
		if value.Kind != ValueKindLong && value.Kind != ValueKindString && value.Kind != ValueKindBoolean && value.Kind != ValueKindNull && value.Kind != ValueKindDouble && value.Kind != ValueKindArray {
			return unsupported("Variant assignment source is outside Long/String/Boolean/Null/Double", span)
		}
	} else if current.Kind != expected || value.Kind != expected {
		return unsupported("assignment target or value has an unexpected kind", span)
	}
	if value.Kind == ValueKindString {
		value.String = slices.Clone(value.String)
	}
	v.writeSlot(location, value)
	return nil
}

func (v *interpreter) writeSlot(location Location, value Value) {
	if cell := v.cells[location]; cell != nil {
		*cell = value
		return
	}
	v.slots[location] = value
}
