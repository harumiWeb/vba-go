// Package vm contains private runtime primitives shared within the VM.
package vm

import (
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

// Op identifies an instruction in the private typed bytecode.
type Op uint8

const (
	PushInteger Op = iota + 1
	PushString
	LoadLong
	LoadString
	Convert
	Add
	Subtract
	Multiply
	AssignLong
	AssignBoolean
	For
	Compare
	If
	ExitFunction
	CallFunction
	CallSub
	LoadArrayLong
	AssignArrayLong
	AssignString
	CompareString
	CallIntrinsic
	ConcatString
	AssignVariant
	LoadVariant
	PushBoolean
	PushNull
	LoadArrayString
	AssignArrayString
	ReDimArrayString
	PushLong
	ArrayBound
	ArrayValueBound
	LoadArrayValueString
	AssignDouble
	LoadDouble
	ExitFor
	NotBoolean
	AndBoolean
	OrBoolean
	DoWhile
	ExitDo
	LoadArrayValueVariant
)

// Instruction stores operands and the original source span for one bytecode operation.
type Instruction struct {
	Op                     Op
	Type                   string
	From, To               string
	Operator               string
	Integer                int64
	Boolean                bool
	Until                  bool
	String                 []uint16
	Location               Location
	Value                  []Instruction
	Start, End             []Instruction
	Step, Body             []Instruction
	Condition              []Instruction
	Then, Else             []Instruction
	Counter                Location
	CallTarget             uint32
	Intrinsic              intrinsic.ID
	ArrayBoundUpper        bool
	ArrayPreserve          bool
	Arguments              [][]Instruction // Encoded in actual source order; CallFunction maps and evaluates by formal order.
	ArgumentParameters     []uint32        // Source-order actuals mapped to formal declaration ordinals.
	ByRefArguments         []ByRefArgument
	Span                   source.Span
	ValueSpan              source.Span
	ArrayLower, ArrayUpper int32
}

// ByRefArgument describes one source-order actual. Location selects its caller
// storage; ArrayElement, when present, selects an array cell by evaluated index.
type ByRefArgument struct {
	Location     Location
	ArrayElement *ArrayElementReference
	Parameter    uint32
}

// ArrayElementReference retains an index expression and the bounds needed to
// resolve one array cell at the call site.
type ArrayElementReference struct {
	Index        []Instruction
	Lower, Upper int32
	Span         source.Span
}

// Procedure is one already-lowered Function frame in a closed executable module.
type Procedure struct {
	Code          []Instruction
	Slots         Storage
	Parameters    []Location
	Result        Location
	IsSub         bool
	ByRef         []bool
	Arrays        map[Location]ArraySpec
	DynamicArrays map[Location]source.Span
}

// dynamicArray is frame-owned storage for the narrow ReDim String slice.
type dynamicArray struct {
	Lower, Upper int32
	Values       []Value
}

type ArraySpec struct {
	Lower, Upper int32
	Span         source.Span
}

// Result returns the final slots and charged instruction count.
type Result struct {
	Slots      Storage
	Value      Value
	ResultSpan source.Span
	Used       uint64
}
