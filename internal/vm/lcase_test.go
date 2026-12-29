package vm

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestLowercaseASCIIIntrinsic(t *testing.T) {
	if _, ok := intrinsic.Lookup("LCase$"); ok {
		t.Fatal("LCase$ entered standard name lookup")
	}
	def, ok := intrinsic.LookupDeclaredStringRuntime("lCaSe$")
	byID, byIDOK := intrinsic.ByID(intrinsic.LCaseString)
	if !ok || !byIDOK || def != byID || def.ID != intrinsic.RoundDoubleTwoPlaces+1 ||
		def.Arity != 1 || def.Result != intrinsic.StringType ||
		!intrinsic.Accepts(def, 0, "String") || !intrinsic.AcceptsKind(def, 0, "String") || def.Arguments[0].ConversionLen != 0 {
		t.Fatalf("unexpected runtime LCase$ metadata: %+v", def)
	}
	for _, name := range []string{"LCase", "VBA.LCase$", "LCaſe$"} {
		if _, ok := intrinsic.LookupDeclaredStringRuntime(name); ok {
			t.Errorf("unexpected name %q", name)
		}
	}
	snapshot, err := source.NewSnapshot("LCase$(name)")
	if err != nil {
		t.Fatal(err)
	}
	span, _ := snapshot.Span(0, len(snapshot.Text()))
	instruction := Instruction{Op: CallIntrinsic, Intrinsic: intrinsic.LCaseString, Span: span}
	input := []uint16{0, ' ', '@', 'A', 'Z', '[', 'a', 'z', '0', '-', 0x7f}
	want := []uint16{0, ' ', '@', 'a', 'z', '[', 'a', 'z', '0', '-', 0x7f}
	for _, n := range []int{0, len(input)} {
		runner := interpreter{ctx: t.Context(), budget: uint64(n)}
		stack := []Value{{Kind: ValueKindString, String: input[:n]}}
		got, err := runner.evaluateIntrinsic(instruction, stack)
		if err != nil || len(got) != 1 || got[0].Kind != ValueKindString || !slices.Equal(got[0].String, want[:n]) || runner.used != uint64(n) {
			t.Fatalf("stack=%+v used=%d error=%v", got, runner.used, err)
		}
		if n > 0 {
			got[0].String[3] = '?'
			if input[3] != 'A' {
				t.Fatal("LCase$ aliased its input")
			}
		}
	}
	for _, c := range []struct {
		name, message string
		value         Value
		budget, used  uint64
		cancelAt      int
		code          ErrorCode
	}{
		{"non-String", "argument kind", Value{Kind: ValueKindLong}, 3, 0, 0, ErrorUnsupported},
		{"0x80", "LCase$ supports only ASCII", Value{Kind: ValueKindString, String: []uint16{0x80}}, 1, 1, 0, ErrorUnsupported},
		{"isolated high surrogate", "LCase$ supports only ASCII", Value{Kind: ValueKindString, String: []uint16{'A', 0xd800}}, 2, 2, 0, ErrorUnsupported},
		{"isolated low surrogate", "LCase$ supports only ASCII", Value{Kind: ValueKindString, String: []uint16{0xdc00}}, 1, 1, 0, ErrorUnsupported},
		{"budget before unit", "budget", Value{Kind: ValueKindString, String: []uint16{'A', 0x80}}, 1, 1, 0, ErrorBudget},
		{"cancel before budget and unit", "canceled", Value{Kind: ValueKindString, String: []uint16{'A', 0x80}}, 1, 1, 2, ErrorCancelled},
		{"cancel before paid unit", "canceled", Value{Kind: ValueKindString, String: []uint16{'A', 0x80}}, 2, 1, 2, ErrorCancelled},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var execution context.Context = ctx
			if c.cancelAt > 0 {
				execution = &cancelAfterErrCalls{Context: ctx, cancel: cancel, after: c.cancelAt}
			}
			before := slices.Clone(c.value.String)
			runner := interpreter{ctx: execution, budget: c.budget}
			got, err := runner.evaluateIntrinsic(instruction, []Value{c.value})
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != c.code || failure.Span != span || !strings.Contains(failure.Err.Error(), c.message) ||
				len(got) != 0 || runner.used != c.used || !slices.Equal(before, c.value.String) {
				t.Fatalf("stack=%+v, used=%d, error=%v; want %s at %d ticks", got, runner.used, err, c.code, c.used)
			}
		})
	}
}
