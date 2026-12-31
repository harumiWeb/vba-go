// Package vm contains private runtime primitives shared within the VM.
package vm

// Location identifies one storage slot within an execution frame.
type Location uint32

// ValueKind identifies a runtime value without allocating a type-name string.
// Unknown is reserved for a missing or invalid tag; Empty is a real Variant value.
type ValueKind uint8

const (
	ValueKindUnknown ValueKind = iota
	ValueKindEmpty
	ValueKindInteger
	ValueKindLong
	ValueKindBoolean
	ValueKindString
	ValueKindNull
	ValueKindDouble
	ValueKindArray
)

// Name returns the established external spelling for a known runtime kind.
func (kind ValueKind) Name() string {
	switch kind {
	case ValueKindEmpty:
		return "Empty"
	case ValueKindInteger:
		return "Integer"
	case ValueKindLong:
		return "Long"
	case ValueKindBoolean:
		return "Boolean"
	case ValueKindString:
		return "String"
	case ValueKindNull:
		return "Null"
	case ValueKindDouble:
		return "Double"
	case ValueKindArray:
		return "Array"
	default:
		return ""
	}
}

// KindForName maps the established internal type spelling to its explicit tag.
func KindForName(name string) (ValueKind, bool) {
	switch name {
	case "Empty":
		return ValueKindEmpty, true
	case "Integer":
		return ValueKindInteger, true
	case "Long":
		return ValueKindLong, true
	case "Boolean":
		return ValueKindBoolean, true
	case "String":
		return ValueKindString, true
	case "Null":
		return ValueKindNull, true
	case "Double":
		return ValueKindDouble, true
	default:
		return ValueKindUnknown, false
	}
}

// Value is a tagged runtime value for the currently implemented VBA value slice.
type Value struct {
	Kind    ValueKind
	Number  int64
	Boolean bool
	String  []uint16
	Double  float64
	Array   *ArrayValue
}

// ArrayValue is an immutable rank-one array value returned by Split and held
// by a scalar Variant. Mutable declared arrays retain their frame storage.
type ArrayValue struct {
	Lower    int32
	Values   []Value
	external *variantArraySnapshot
}
