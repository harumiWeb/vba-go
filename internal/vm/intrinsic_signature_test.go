package vm

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestIntrinsicSignatureRuntimeKindsKeepNarrowImplementations(t *testing.T) {
	snapshot, err := source.NewSnapshot("VarType(value)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	runner := interpreter{ctx: context.Background(), budget: 100}
	for _, test := range []struct {
		kind    ValueKind
		want    int64
		wantErr bool
	}{
		{ValueKindEmpty, 0, false},
		{ValueKindLong, 3, false},
		{ValueKindString, 8, false},
		{ValueKindDouble, 5, false},
		{ValueKindBoolean, 11, false},
		{ValueKindNull, 1, false},
		{ValueKindInteger, 0, true},
		{ValueKindArray, 0, true},
	} {
		values, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.VarType, Span: span}, []Value{{Kind: test.kind}})
		if test.wantErr {
			executionErr, ok := errors.AsType[*ExecutionError](callErr)
			if !ok || executionErr.Code != ErrorUnsupported || executionErr.Span != span {
				t.Errorf("VarType(%s) error = %v, want source-located unsupported", test.kind.Name(), callErr)
			}
			continue
		}
		if callErr != nil || len(values) != 1 || values[0].Kind != ValueKindInteger || values[0].Number != test.want {
			t.Errorf("VarType(%s) = %v, %v; want Integer %d", test.kind.Name(), values, callErr, test.want)
		}
	}
	_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.ID(255), Span: span}, []Value{{Kind: ValueKindEmpty}})
	executionErr, ok := errors.AsType[*ExecutionError](callErr)
	if !ok || executionErr.Code != ErrorUnsupported || executionErr.Err.Error() != "bytecode intrinsic metadata or arguments are unavailable" {
		t.Fatalf("invalid intrinsic ID error = %v", callErr)
	}
}

func TestMidIntrinsicPreservesMetadataDiagnosticOrder(t *testing.T) {
	snapshot, err := source.NewSnapshot("Mid$(text, start, length)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	instruction := Instruction{Intrinsic: intrinsic.MidString, Span: span}

	validRunner := interpreter{ctx: t.Context(), budget: 100}
	result, err := validRunner.evaluateIntrinsic(instruction, []Value{
		{Kind: ValueKindString, String: []uint16{'a', 'b'}},
		{Kind: ValueKindLong, Number: 2},
		{Kind: ValueKindLong, Number: 1},
	})
	if err != nil || len(result) != 1 || result[0].Kind != ValueKindString || len(result[0].String) != 1 || result[0].String[0] != 'b' || validRunner.used != 1 {
		t.Fatalf("canonical Mid$(String, Long, Long) = %v, err=%v, used=%d", result, err, validRunner.used)
	}

	for _, test := range []struct {
		name      string
		arguments []Value
		message   string
	}{
		{
			name:      "unconverted Integer alone reaches strict Mid check",
			arguments: []Value{{Kind: ValueKindString}, {Kind: ValueKindInteger, Number: 1}, {Kind: ValueKindLong, Number: 1}},
			message:   "Mid$ arguments are outside the checked String/Long subset",
		},
		{
			name:      "later generic mismatch precedes strict Mid check",
			arguments: []Value{{Kind: ValueKindString}, {Kind: ValueKindInteger, Number: 1}, {Kind: ValueKindBoolean}},
			message:   "bytecode intrinsic argument kind does not match its metadata",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			runner := interpreter{ctx: t.Context(), budget: 100}
			_, callErr := runner.evaluateIntrinsic(instruction, test.arguments)
			executionErr, ok := errors.AsType[*ExecutionError](callErr)
			if !ok || executionErr.Code != ErrorUnsupported || executionErr.Class() != ErrorClassUnsupported || executionErr.Err.Error() != test.message || executionErr.Span != span || runner.used != 0 {
				t.Fatalf("Mid$ malformed bytecode error = %v, used=%d; want Unsupported %q at original span without execution ticks", callErr, runner.used, test.message)
			}
		})
	}
}

func TestLeftRightIntrinsicsUseUTF16LengthsAndPreserveRuntimeFailures(t *testing.T) {
	snapshot, err := source.NewSnapshot("Left$(text, length)")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		id     intrinsic.ID
		text   []uint16
		length int64
		want   []uint16
	}{
		{"left zero", intrinsic.LeftString, []uint16{'A', 'B'}, 0, nil},
		{"right zero", intrinsic.RightString, []uint16{'A', 'B'}, 0, nil},
		{"left one code unit", intrinsic.LeftString, []uint16{'A', 0xd83d, 0xde00, 'B'}, 1, []uint16{'A'}},
		{"right one code unit", intrinsic.RightString, []uint16{'A', 0xd83d, 0xde00, 'B'}, 1, []uint16{'B'}},
		{"left exact width", intrinsic.LeftString, []uint16{'A', 'B'}, 2, []uint16{'A', 'B'}},
		{"right exact width", intrinsic.RightString, []uint16{'A', 'B'}, 2, []uint16{'A', 'B'}},
		{"left over width", intrinsic.LeftString, []uint16{'A', 'B'}, 3, []uint16{'A', 'B'}},
		{"right over width", intrinsic.RightString, []uint16{'A', 'B'}, 3, []uint16{'A', 'B'}},
		{"left splits surrogate pair", intrinsic.LeftString, []uint16{0xd83d, 0xde00}, 1, []uint16{0xd83d}},
		{"right splits surrogate pair", intrinsic.RightString, []uint16{0xd83d, 0xde00}, 1, []uint16{0xde00}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := interpreter{ctx: t.Context(), budget: 100}
			got, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: tc.id, Span: span}, []Value{
				{Kind: ValueKindString, String: tc.text}, {Kind: ValueKindLong, Number: tc.length},
			})
			if callErr != nil || len(got) != 1 || got[0].Kind != ValueKindString || !slices.Equal(got[0].String, tc.want) || runner.used != uint64(len(tc.want)) {
				t.Fatalf("intrinsic result = %v, %v, used=%d; want String %v, used=%d", got, callErr, runner.used, tc.want, len(tc.want))
			}
		})
	}

	for _, tc := range []struct {
		name      string
		arguments []Value
		ctx       context.Context
		budget    uint64
		want      ErrorCode
	}{
		{"negative length", []Value{{Kind: ValueKindString}, {Kind: ValueKindLong, Number: -1}}, t.Context(), 10, ErrorUnsupported},
		{"wrong runtime length kind", []Value{{Kind: ValueKindString}, {Kind: ValueKindInteger, Number: 1}}, t.Context(), 10, ErrorUnsupported},
		{"missing operand", []Value{{Kind: ValueKindString}}, t.Context(), 10, ErrorUnsupported},
		{"budget exhausted while copying", []Value{{Kind: ValueKindString, String: []uint16{'A'}}, {Kind: ValueKindLong, Number: 1}}, t.Context(), 0, ErrorBudget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := interpreter{ctx: tc.ctx, budget: tc.budget}
			_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.LeftString, Span: span}, tc.arguments)
			executionErr, ok := errors.AsType[*ExecutionError](callErr)
			if !ok || executionErr.Code != tc.want || executionErr.Span != span || runner.used != 0 {
				t.Fatalf("malformed/limited intrinsic = %v, used=%d; want %s at source span", callErr, runner.used, tc.want)
			}
		})
	}

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	runner := interpreter{ctx: cancelled, budget: 10}
	_, callErr := runner.evaluateIntrinsic(Instruction{Intrinsic: intrinsic.RightString, Span: span}, []Value{
		{Kind: ValueKindString, String: []uint16{'A'}}, {Kind: ValueKindLong, Number: 1},
	})
	executionErr, ok := errors.AsType[*ExecutionError](callErr)
	if !ok || executionErr.Code != ErrorCancelled || executionErr.Span != span || runner.used != 0 {
		t.Fatalf("cancelled intrinsic = %v, used=%d; want source-located cancellation", callErr, runner.used)
	}
}
