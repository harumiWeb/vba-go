package compile

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const mixedRouteInput = "  Jp-042-b7X  "

func TestMixedRouteResultAndBudget(t *testing.T) {
	text := readSubstringFixture(t, "mixed-route")
	for _, prefix := range []string{"", "Option Explicit\n"} {
		got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(prefix+text), "MixedRoute", mixedRouteInput, 101)
		if err != nil || got.Value.Type != "String" || got.Value.String != "jp-B7X" || got.Instructions != 101 {
			t.Fatalf("prefix=%q result=%+v error=%v", prefix, got, err)
		}
	}

	boundaries := []int{14, 43, 47, 50, 53, 59, 66, 70, 77, 83, 101}
	for _, end := range boundaries {
		for _, limit := range []int{end - 1, end} {
			t.Run(fmt.Sprint(limit), func(t *testing.T) {
				got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), "MixedRoute", mixedRouteInput, uint64(limit))
				if limit == 101 {
					if err != nil || got.Value.String != "jp-B7X" || got.Instructions != 101 {
						t.Fatalf("result=%+v error=%v", got, err)
					}
					return
				}
				requireMixedRouteFailure(t, got, err, ExecutionBudget)
			})
		}
	}
	got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), "MixedRoute", mixedRouteInput, 0)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
}

func TestMixedRouteCancellation(t *testing.T) {
	text := readSubstringFixture(t, "mixed-route")
	for _, tc := range []struct {
		name       string
		input      string
		tick       int
		budget     uint64
		start, end int
	}{
		{"prefix copy", mixedRouteInput, 49, 48, 127, 141},
		{"lowercase scan", mixedRouteInput, 52, 51, 120, 142},
		{"non-ASCII unit", "  東p-042-b7X  ", 52, 51, 120, 142},
		{"first concatenation", mixedRouteInput, 57, 101, 143, 144},
		{"suffix copy", mixedRouteInput, 64, 63, 158, 173},
		{"uppercase scan", mixedRouteInput, 68, 67, 151, 174},
		{"second concatenation", mixedRouteInput, 72, 101, 149, 150},
		{"result store", mixedRouteInput, 78, 101, 107, 174},
		{"output", mixedRouteInput, 84, 100, 120, 174},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The input wrapper checks cancellation twice before the VM ticks.
			// The first output cancellation check follows the final store tick.
			ctx := &accountCancelAtTick{Context: t.Context(), remaining: tc.tick + 2}
			got, err := ExecuteStringRuntimeFunction(ctx, declaredStringInput(text), "MixedRoute", tc.input, tc.budget)
			failure := requireMixedRouteFailure(t, got, err, ExecutionCancelled)
			lo, hi := failure.Span.Bounds()
			if lo != tc.start || hi != tc.end || failure.Span.Source().Text() != text {
				t.Fatalf("range [%d,%d), want [%d,%d) in original snapshot", lo, hi, tc.start, tc.end)
			}
		})
	}
}

func requireMixedRouteFailure(t *testing.T, got ExecutionResult, err error, code ExecutionErrorCode) *ExecutionError {
	t.Helper()
	failure, ok := errors.AsType[*ExecutionError](err)
	if !ok || failure.Code != code || got != (ExecutionResult{}) {
		t.Fatalf("result=%+v error=%v, want %s without payload", got, err, code)
	}
	if _, guest := failure.Number(); guest {
		t.Fatal("unexpected guest number")
	}
	return failure
}

func TestMixedRouteLowering(t *testing.T) {
	text := readSubstringFixture(t, "mixed-route")
	r := checkRegionCodeForReview(t, text)
	program, _, _, err := prepareLongFunction(r.ir, "MixedRoute")
	if err != nil || len(program) != 2 || program[0].Op != vm.AssignString || program[1].Op != vm.AssignString {
		t.Fatalf("program=%+v error=%v", program, err)
	}
	type instructionSite struct {
		op         vm.Op
		id         intrinsic.ID
		start, end int
	}
	wantCode := [][]instructionSite{
		{
			{vm.LoadString, intrinsic.Invalid, 98, 101}, {vm.CallIntrinsic, intrinsic.TrimString, 92, 102},
		},
		{
			{vm.LoadString, intrinsic.Invalid, 133, 137}, {vm.PushInteger, intrinsic.Invalid, 139, 140},
			{vm.Convert, intrinsic.Invalid, 139, 140}, {vm.CallIntrinsic, intrinsic.LeftString, 127, 141},
			{vm.CallIntrinsic, intrinsic.LCaseString, 120, 142}, {vm.PushString, intrinsic.Invalid, 145, 148},
			{vm.ConcatString, intrinsic.Invalid, 143, 144}, {vm.LoadString, intrinsic.Invalid, 165, 169},
			{vm.PushInteger, intrinsic.Invalid, 171, 172}, {vm.Convert, intrinsic.Invalid, 171, 172},
			{vm.CallIntrinsic, intrinsic.RightString, 158, 173}, {vm.CallIntrinsic, intrinsic.UCaseString, 151, 174},
			{vm.ConcatString, intrinsic.Invalid, 149, 150},
		},
	}
	for i, block := range wantCode {
		stmt := program[i]
		if len(stmt.Value) != len(block) {
			t.Fatalf("statement %d instructions=%+v", i, stmt.Value)
		}
		for j, want := range block {
			got := stmt.Value[j]
			span, _ := r.sourceModule.Source.Span(want.start, want.end)
			if got.Op != want.op || got.Intrinsic != want.id || got.Span != span {
				t.Errorf("statement %d instruction %d=%+v, want %+v", i, j, got, want)
			}
		}
	}
	value := program[1].Value
	if value[0].Location != value[7].Location || value[1].Integer != 2 || value[8].Integer != 3 ||
		value[1].Type != "Integer" || value[8].Type != "Integer" ||
		value[2].From != "Integer" || value[2].To != "Long" || value[9].From != "Integer" || value[9].To != "Long" {
		t.Fatalf("invalid local reads or length conversions: %+v", value)
	}
}

func TestMixedRouteRejectsAlteredLowercaseArgument(t *testing.T) {
	text := strings.Replace(readSubstringFixture(t, "mixed-route"), "Right$(code, 3)", "Right$((code), 2)", 1)
	for _, tc := range []struct {
		name string
		edit func(*syntax.Module)
	}{
		{"same occurrence from another snapshot", func(m *syntax.Module) { m.Source, _ = source.NewSnapshot(m.Source.Text()) }},
		{"group and expression disagree", func(m *syntax.Module) {
			right := m.Items[0].Body[2].Arithmetic.Right.Call.Arguments[0].Expression
			right.Call.Arguments[0].Group = nil
		}},
		{"duplicate argument representation differs", func(m *syntax.Module) {
			rhs := m.Items[0].Body[2].Arithmetic
			l := rhs.Left.Left.Call.Arguments[0].Expression
			r := rhs.Right.Call.Arguments[0].Expression
			l.ArrayIndices = append([]*syntax.Expression(nil), r.ArrayIndices...)
		}},
		{"first argument extends into the comma", func(m *syntax.Module) {
			call := m.Items[0].Body[2].Arithmetic.Left.Left.Call.Arguments[0].Expression.Call
			a := &call.Arguments[0]
			lo, hi := a.Value.Span.Bounds()
			a.Value.Span, _ = m.Source.Span(lo, hi+1)
			a.Value.Text = m.Source.Text()[lo : hi+1]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkRegionCodeForReview(t, text)
			raw := r.sourceModule
			tc.edit(&raw)
			r.declaredString = nil
			requireSubstringAssemblyRejection(t, raw, &r)
			r = checkRegionCodeForReview(t, text)
			m := r.ir
			tc.edit(&m.original.module)
			m.original.checks.declaredString, m.declaredString = nil, boundID{}
			_, _, callable := prepareCallableModule(m, "MixedRoute")
			_, _, _, direct := prepareLongFunction(m, "MixedRoute")
			for _, err := range []error{callable, direct} {
				requireMixedRouteFailure(t, ExecutionResult{}, err, ExecutionUnsupported)
			}
		})
	}
}
