package vm

import (
	"context"
	"errors"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

func TestExecutionErrorSharedClassificationAndNumbers(t *testing.T) {
	tests := []struct {
		code  ErrorCode
		class ErrorClass
		num   int
		known bool
	}{
		{ErrorInvalidInput, ErrorClassInvalidInput, 0, false},
		{ErrorOverflow, ErrorClassGuestRuntime, 6, true},
		{ErrorSubscriptOutOfRange, ErrorClassGuestRuntime, 9, true},
		{ErrorInvalidUseOfNull, ErrorClassGuestRuntime, 94, true},
		{ErrorUnsupported, ErrorClassUnsupported, 0, false},
		{ErrorBudget, ErrorClassResourceLimit, 0, false},
		{ErrorCallDepthLimit, ErrorClassResourceLimit, 0, false},
		{ErrorCancelled, ErrorClassCancellation, 0, false},
		{ErrorEngineFailure, ErrorClassEngineFailure, 0, false},
		{ErrorCode("unknown"), ErrorClassEngineFailure, 0, false},
	}
	for _, test := range tests {
		err := &ExecutionError{Code: test.code, Err: errors.New("detail")}
		if got := err.Class(); got != test.class {
			t.Errorf("%q class = %q, want %q", test.code, got, test.class)
		}
		if number, ok := err.Number(); number != test.num || ok != test.known {
			t.Errorf("%q Number() = (%d, %t), want (%d, %t)", test.code, number, ok, test.num, test.known)
		}
	}
}

func TestMalformedBytecodeIsEngineFailureWithSourceAndCause(t *testing.T) {
	snapshot, err := source.NewSnapshot("?")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Execute(t.Context(), []Instruction{{Op: Op(255), Span: span}}, Storage{}, 1)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorEngineFailure || executionErr.Class() != ErrorClassEngineFailure {
		t.Fatalf("malformed bytecode error = %v, want engine failure", err)
	}
	if !executionErr.Span.HasLocation() || executionErr.Span.Source() != snapshot {
		t.Fatalf("malformed bytecode lost its source span: %+v", executionErr.Span)
	}
	if !errors.Is(err, executionErr.Err) {
		t.Fatalf("wrapped execution cause is not reachable with errors.Is: %v", err)
	}

	_, err = Execute(t.Context(), []Instruction{{Op: AssignLong, Location: 0, Span: span, Value: []Instruction{{Op: Add, Span: span}}}}, Storage{0: {Kind: ValueKindLong}}, 10)
	executionErr, ok = errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Class() != ErrorClassEngineFailure || !executionErr.Span.HasLocation() || executionErr.Span.Source() != snapshot {
		t.Fatalf("malformed expression bytecode error = %v, want engine failure with source span", err)
	}
}

func TestCancellationExecutionErrorKeepsContextCauseAndLocation(t *testing.T) {
	snapshot, _ := source.NewSnapshot("x")
	span, _ := snapshot.Span(0, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Execute(ctx, []Instruction{{Op: AssignLong, Span: span}}, Storage{}, 1)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Class() != ErrorClassCancellation || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v, want wrapped context.Canceled", err)
	}
	if !executionErr.Span.HasLocation() || executionErr.Span.Source() != snapshot {
		t.Fatalf("cancellation lost its source span: %+v", executionErr.Span)
	}
}

type cancelAfterErrCalls struct {
	context.Context
	cancel context.CancelFunc
	calls  int
	after  int
}

func (c *cancelAfterErrCalls) Err() error {
	c.calls++
	if c.calls >= c.after {
		c.cancel()
	}
	return c.Context.Err()
}

func TestExitDoCancellationAtExitKeepsExitSpan(t *testing.T) {
	text := "Do While True\nExit Do\nLoop"
	snapshot, err := source.NewSnapshot(text)
	if err != nil {
		t.Fatal(err)
	}
	loopSpan, _ := snapshot.Span(0, len(text))
	exitStart := len("Do While True\n")
	exitSpan, _ := snapshot.Span(exitStart, exitStart+len("Exit Do"))
	base, cancel := context.WithCancel(t.Context())
	ctx := &cancelAfterErrCalls{Context: base, cancel: cancel, after: 4}
	_, err = Execute(ctx, []Instruction{{
		Op:        DoWhile,
		Condition: []Instruction{{Op: PushBoolean, Boolean: true, Span: loopSpan}},
		Body:      []Instruction{{Op: ExitDo, Span: exitSpan}},
		Span:      loopSpan,
	}}, Storage{}, 10)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorCancelled || !errors.Is(err, context.Canceled) || executionErr.Span != exitSpan {
		t.Fatalf("Exit Do cancellation = %v at %+v, want cancelled at %q", err, executionErr.Span, text[exitStart:exitStart+len("Exit Do")])
	}
}

func TestCallFunctionInStatementPositionClassification(t *testing.T) {
	snapshot, err := source.NewSnapshot("CallFunction")
	if err != nil {
		t.Fatal(err)
	}
	span, err := snapshot.Span(0, len(snapshot.Text()))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Execute(t.Context(), []Instruction{{Op: CallFunction, Span: span}}, Storage{}, 10)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorEngineFailure || executionErr.Class() != ErrorClassEngineFailure {
		t.Fatalf("statement CallFunction = %v, want engine failure", err)
	}
	if executionErr.Err.Error() != "call bytecode is only valid in an expression" {
		t.Fatalf("CallFunction error message = %q", executionErr.Err.Error())
	}
	if !executionErr.Span.HasLocation() || executionErr.Span.Source() != snapshot {
		t.Fatalf("CallFunction error lost its source span: %+v", executionErr.Span)
	}
	start, end := executionErr.Span.Bounds()
	if start != 0 || end != len(snapshot.Text()) {
		t.Fatalf("CallFunction error span = [%d,%d), want [0,%d)", start, end, len(snapshot.Text()))
	}
	if number, ok := executionErr.Number(); number != 0 || ok {
		t.Fatalf("CallFunction error Number() = (%d, %t), want no number", number, ok)
	}
}

func TestValueKindDistinguishesUnknownFromVariantEmpty(t *testing.T) {
	if ValueKindUnknown == ValueKindEmpty || ValueKindUnknown.Name() != "" || ValueKindEmpty.Name() != "Empty" {
		t.Fatalf("unknown and Empty tags must remain distinct: unknown=%q empty=%q", ValueKindUnknown.Name(), ValueKindEmpty.Name())
	}
	for name, want := range map[string]ValueKind{"Integer": ValueKindInteger, "Long": ValueKindLong, "Boolean": ValueKindBoolean, "String": ValueKindString} {
		got, ok := KindForName(name)
		if !ok || got != want || got.Name() != name {
			t.Errorf("kind mapping for %q = (%v, %t), want %v", name, got, ok, want)
		}
	}
	if _, ok := KindForName("Variant"); ok {
		t.Fatal("Variant is a declared storage type, not a runtime value kind")
	}
}

func TestTypedCellStoreUsesSharedAliasedCell(t *testing.T) {
	cell := &Value{Kind: ValueKindLong, Number: 1}
	runner := interpreter{slots: Storage{1: {Kind: ValueKindLong, Number: 1}}, cells: map[Location]*Value{1: cell, 2: cell}}
	if err := runner.storeTypedCell(1, ValueKindLong, Value{Kind: ValueKindLong, Number: 9}, source.Span{}); err != nil {
		t.Fatal(err)
	}
	got, err := runner.loadTypedCell(2, ValueKindLong, source.Span{})
	if err != nil || got.Number != 9 {
		t.Fatalf("aliased cell load = (%v, %v), want Long 9", got, err)
	}
}

func TestInvalidSubCallTargetFails(t *testing.T) {
	procedures := map[uint32]Procedure{
		1: {
			Code:       []Instruction{{Op: CallSub, CallTarget: 2}},
			Slots:      Storage{0: {Kind: ValueKindLong}},
			Parameters: []Location{0},
			Result:     0,
		},
	}
	_, err := ExecuteFunction(t.Context(), procedures, 1, 0, 10, 4)
	executionErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || executionErr.Code != ErrorUnsupported {
		t.Fatalf("missing Sub target must fail explicitly: %v", err)
	}
}
