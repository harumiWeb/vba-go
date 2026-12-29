// Package intrinsic describes the small set of VBA intrinsics executable by
// the current runtime slice. It contains metadata only; execution remains in vm.
package intrinsic

import "strings"

// ID identifies an intrinsic in bound expressions and bytecode.
type ID uint8

const (
	Invalid ID = iota
	Len
	MidString
	VarType
	IsNumeric
	CDbl
	LBound
	UBound
	Split
	CVar
	LeftString
	RightString
	TrimString
	MidStringToEnd
	RTrimString
	LTrimString
	UCaseString
	RoundDoubleTwoPlaces
	LCaseString
)

// DefinitionType names a declared type, runtime kind, or compiler-only operand.
type DefinitionType string

const (
	StringType  DefinitionType = "String"
	IntegerType DefinitionType = "Integer"
	LongType    DefinitionType = "Long"
	VariantType DefinitionType = "Variant"
	BooleanType DefinitionType = "Boolean"
	EmptyType   DefinitionType = "Empty"
	NullType    DefinitionType = "Null"
	DoubleType  DefinitionType = "Double"
	ArrayType   DefinitionType = "Array"
	// ArrayReferenceType is a compiler-owned typed operand, not a runtime ValueKind.
	ArrayReferenceType DefinitionType = "rank-1-dynamic-String-array-reference"
)

// Argument stores the declared types, runtime kinds, and conversion rules for
// one argument position without depending on VM values.
type Argument struct {
	DeclaredTypes   [2]DefinitionType
	DeclaredTypeLen uint8
	RuntimeKinds    [6]DefinitionType
	RuntimeKindLen  uint8
	Conversions     [2]Conversion
	ConversionLen   uint8
}

// Conversion describes a supported source-to-target argument conversion.
type Conversion struct {
	From DefinitionType
	To   DefinitionType
}

// Definition stores the supported call shape without owning runtime values.
type Definition struct {
	ID           ID
	Name         string
	Arity        uint8 // Maximum argument count.
	MinimumArity uint8 // Optional lower bound; zero keeps the existing exact-arity contract.
	Arguments    [3]Argument
	Result       DefinitionType
	RuntimeOnly  bool
}

// Round is exposed by ID and by the closed Double entry's own name lookup.
var roundDoubleTwoPlaces = Definition{ID: RoundDoubleTwoPlaces, Name: "Round", Arity: 2, Arguments: [3]Argument{
	argument([]DefinitionType{DoubleType}, []DefinitionType{DoubleType}),
	argumentWithConversions([]DefinitionType{IntegerType}, []DefinitionType{LongType}, []Conversion{{From: IntegerType, To: LongType}}),
}, Result: DoubleType, RuntimeOnly: true}

var definitions = [...]Definition{
	{ID: Len, Name: "Len", Arity: 1, Arguments: [3]Argument{argument([]DefinitionType{StringType}, []DefinitionType{StringType})}, Result: LongType},
	{ID: MidString, Name: "Mid$", Arity: 3, Arguments: [3]Argument{
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
		argumentWithConversions([]DefinitionType{IntegerType, LongType}, []DefinitionType{LongType}, []Conversion{{From: IntegerType, To: LongType}}),
		argumentWithConversions([]DefinitionType{IntegerType, LongType}, []DefinitionType{LongType}, []Conversion{{From: IntegerType, To: LongType}}),
	}, Result: StringType},
	{ID: VarType, Name: "VarType", Arity: 1, Arguments: [3]Argument{argument([]DefinitionType{VariantType}, []DefinitionType{EmptyType, LongType, StringType, BooleanType, NullType, DoubleType})}, Result: IntegerType, RuntimeOnly: true},
	{ID: IsNumeric, Name: "IsNumeric", Arity: 1, Arguments: [3]Argument{argument([]DefinitionType{VariantType}, []DefinitionType{EmptyType, LongType, StringType, BooleanType, NullType, DoubleType})}, Result: BooleanType, RuntimeOnly: true},
	{ID: CDbl, Name: "CDbl", Arity: 1, Arguments: [3]Argument{argument([]DefinitionType{VariantType}, []DefinitionType{EmptyType, NullType, LongType, StringType, DoubleType})}, Result: DoubleType, RuntimeOnly: true},
	{ID: LBound, Name: "LBound", Arity: 2, MinimumArity: 1, Arguments: [3]Argument{
		argument([]DefinitionType{ArrayReferenceType}, nil),
		argumentWithConversions([]DefinitionType{IntegerType, LongType}, []DefinitionType{LongType}, []Conversion{{From: IntegerType, To: LongType}}),
	}, Result: LongType},
	{ID: UBound, Name: "UBound", Arity: 2, MinimumArity: 1, Arguments: [3]Argument{
		argument([]DefinitionType{ArrayReferenceType}, nil),
		argumentWithConversions([]DefinitionType{IntegerType, LongType}, []DefinitionType{LongType}, []Conversion{{From: IntegerType, To: LongType}}),
	}, Result: LongType},
	{ID: Split, Name: "Split", Arity: 2, MinimumArity: 1, Arguments: [3]Argument{
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
	}, Result: ArrayType, RuntimeOnly: true},
	{ID: CVar, Name: "CVar", Arity: 1, Arguments: [3]Argument{argument([]DefinitionType{StringType}, []DefinitionType{StringType})}, Result: VariantType, RuntimeOnly: true},
	{ID: LeftString, Name: "Left$", Arity: 2, Arguments: [3]Argument{
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
		argumentWithConversions([]DefinitionType{IntegerType, LongType}, []DefinitionType{LongType}, []Conversion{{From: IntegerType, To: LongType}}),
	}, Result: StringType},
	{ID: RightString, Name: "Right$", Arity: 2, Arguments: [3]Argument{
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
		argumentWithConversions([]DefinitionType{IntegerType, LongType}, []DefinitionType{LongType}, []Conversion{{From: IntegerType, To: LongType}}),
	}, Result: StringType},
	{ID: TrimString, Name: "Trim$", Arity: 1, Arguments: [3]Argument{
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
	}, Result: StringType},
	{ID: MidStringToEnd, Name: "Mid$", Arity: 2, Arguments: [3]Argument{
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
		argumentWithConversions([]DefinitionType{IntegerType, LongType}, []DefinitionType{LongType}, []Conversion{{From: IntegerType, To: LongType}}),
	}, Result: StringType},
	{ID: RTrimString, Name: "RTrim$", Arity: 1, Arguments: [3]Argument{
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
	}, Result: StringType},
	{ID: LTrimString, Name: "LTrim$", Arity: 1, Arguments: [3]Argument{
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
	}, Result: StringType},
	{ID: UCaseString, Name: "UCase$", Arity: 1, Arguments: [3]Argument{
		argument([]DefinitionType{StringType}, []DefinitionType{StringType}),
	}, Result: StringType},
}

func argument(declared, runtime []DefinitionType) Argument {
	var result Argument
	result.DeclaredTypeLen = uint8(copy(result.DeclaredTypes[:], declared))
	result.RuntimeKindLen = uint8(copy(result.RuntimeKinds[:], runtime))
	return result
}

func argumentWithConversions(declared, runtime []DefinitionType, conversions []Conversion) Argument {
	result := argument(declared, runtime)
	result.ConversionLen = uint8(copy(result.Conversions[:], conversions))
	return result
}

// Lookup resolves an intrinsic name using VBA's case-insensitive name rule.
func Lookup(name string) (Definition, bool) {
	for _, definition := range definitions {
		if strings.EqualFold(name, definition.Name) {
			return definition, true
		}
	}
	return Definition{}, false
}

var lowerASCIIString = Definition{
	ID: LCaseString, Name: "LCase$", Arity: 1, MinimumArity: 1, Result: StringType,
	Arguments: [3]Argument{argument([]DefinitionType{StringType}, []DefinitionType{StringType})},
}

// LookupDeclaredStringRuntime resolves names reserved for the closed runtime String profile.
func LookupDeclaredStringRuntime(name string) (Definition, bool) {
	if len(name) == len(lowerASCIIString.Name) && strings.EqualFold(name, lowerASCIIString.Name) {
		return lowerASCIIString, true
	}
	return Definition{}, false
}

// ByID returns metadata for a known intrinsic identifier.
func ByID(id ID) (Definition, bool) {
	if id == LCaseString {
		return lowerASCIIString, true
	}
	if id == RoundDoubleTwoPlaces {
		return roundDoubleTwoPlaces, true
	}
	for _, definition := range definitions {
		if id == definition.ID {
			return definition, true
		}
	}
	return Definition{}, false
}

// Accepts reports whether a declared type is accepted at an argument position.
func Accepts(definition Definition, position int, typ string) bool {
	if position < 0 || position >= int(definition.Arity) || position >= len(definition.Arguments) {
		return false
	}
	argument := definition.Arguments[position]
	for _, accepted := range argument.DeclaredTypes[:argument.DeclaredTypeLen] {
		if string(accepted) == typ {
			return true
		}
	}
	return false
}

// DeclaredType returns the canonical declared type accepted at a position.
func DeclaredType(definition Definition, position int, typ string) (DefinitionType, bool) {
	if position < 0 || position >= int(definition.Arity) || position >= len(definition.Arguments) {
		return "", false
	}
	argument := definition.Arguments[position]
	for _, accepted := range argument.DeclaredTypes[:argument.DeclaredTypeLen] {
		if strings.EqualFold(string(accepted), typ) {
			return accepted, true
		}
	}
	return "", false
}

// AcceptsKind reports whether a runtime argument kind is valid at a position.
func AcceptsKind(definition Definition, position int, kind string) bool {
	if position < 0 || position >= int(definition.Arity) || position >= len(definition.Arguments) {
		return false
	}
	argument := definition.Arguments[position]
	for _, accepted := range argument.RuntimeKinds[:argument.RuntimeKindLen] {
		if string(accepted) == kind {
			return true
		}
	}
	return false
}

// ConversionFor returns the conversion declared for a source type at a position.
func ConversionFor(definition Definition, position int, from string) (Conversion, bool) {
	if position < 0 || position >= int(definition.Arity) || position >= len(definition.Arguments) {
		return Conversion{}, false
	}
	argument := definition.Arguments[position]
	for _, conversion := range argument.Conversions[:argument.ConversionLen] {
		if string(conversion.From) == from {
			return conversion, true
		}
	}
	return Conversion{}, false
}
