package compile

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const rawRouteExpression = `Left$(code, 2) & "-" & Right$(code, 3)`

func TestRawRouteResultAndBudget(t *testing.T) {
	text := readSubstringFixture(t, "raw-route")
	for _, prefix := range []string{"", "Option Explicit\n"} {
		for _, limit := range []uint64{0, 93, 94, 95} {
			got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(prefix+text), "RawRoute", mixedRouteInput, limit)
			switch limit {
			case 0:
				requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
			case 93:
				requireMixedRouteFailure(t, got, err, ExecutionBudget)
			default:
				if err != nil || got.Value.Type != "String" || got.Value.String != "Jp-b7X" || got.Instructions != 94 {
					t.Fatalf("prefix=%q limit=%d result=%+v error=%v", prefix, limit, got, err)
				}
			}
		}
	}
}

func TestRawRouteUTF16(t *testing.T) {
	text := readSubstringFixture(t, "raw-route")
	for _, tc := range []struct{ input, want string }{
		{"", "-"},
		{"A", "A-A"},
		{"東p-042-b7X", "東p-b7X"},
		{"😀-042-b7X", "😀-b7X"},
	} {
		got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), "RawRoute", tc.input, 1000)
		if err != nil || got.Value.Type != "String" || got.Value.String != tc.want {
			t.Fatalf("input=%q result=%+v error=%v, want %q", tc.input, got, err, tc.want)
		}
	}
	got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), "RawRoute", "A😀-042-b7X", 1000)
	failure := requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
	start, end := failure.Span.Bounds()
	if failure.Span.Source().Text() != text || start != 116 || end != 154 {
		t.Fatalf("surrogate diagnostic at [%d,%d), want original result expression", start, end)
	}
}

func TestRawRouteSelectionBoundaries(t *testing.T) {
	text := readSubstringFixture(t, "raw-route")
	for _, tc := range []struct{ expression, want string }{
		{"Left$(cOdE, 0)", ""},
		{"Right$(code, 1)", "X"},
		{"Right$(code, 32767)", "Jp-042-b7X"},
		{"(Left$(code, 2))", "Jp"},
		{"Trim$(Left$(code, 2))", "Jp"},
		{"Left$(raw, 2)", "  "},
	} {
		src := strings.Replace(text, rawRouteExpression, tc.expression, 1)
		got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(src), "RawRoute", mixedRouteInput, 1000)
		if err != nil || got.Value.Type != "String" || got.Value.String != tc.want {
			t.Fatalf("expression=%q result=%+v error=%v, want %q", tc.expression, got, err, tc.want)
		}
	}
	for _, actuals := range []string{"Trim$(raw), 2", "(code), 2", `"abc", 2`, `code & "x", 2`, "RawRoute, 2",
		"missing, 2", "code, -1", "code, +2", "code, 32768", "code, 2&", "code, (2)", "code, 1+1",
		"code, Len(code)", ", 2", "code", "code,", "code, 2, 3", "2, code", "String:=code, Length:=2"} {
		t.Run(actuals, func(t *testing.T) {
			src := strings.Replace(text, "Left$(code, 2)", "Left$("+actuals+")", 1)
			got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(src), "RawRoute", mixedRouteInput, 1000)
			requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
		})
	}
	for _, tc := range []struct{ name, old, new string }{
		{"qualified", "Left$(code, 2)", "VBA.Left$(code, 2)"},
		{"no suffix", "Left$(code, 2)", "Left(code, 2)"},
		{"shadowed", "Dim code As String", "Dim code As String\n    Dim left As String"},
		{"duplicate", "Dim code As String", "Dim code As String\n    Dim CODE As String"},
		{"right operand is independent", "Right$(code, 3)", "Right$((code), 3)"},
		{"unassigned", "    code = Trim$(raw)\n", ""},
		{"self-store", "code = Trim$(raw)", "code = Left$(code, 2)"},
		{"second store reads first", "code = Trim$(raw)", "code = Trim$(raw)\n    code = Left$(code, 2)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(text, tc.old, tc.new, 1)
			got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(src), "RawRoute", mixedRouteInput, 1000)
			if tc.name == "second store reads first" {
				if err != nil || got.Value.String != "Jp-Jp" {
					t.Fatalf("result=%+v error=%v, want Jp-Jp", got, err)
				}
			} else if tc.name == "duplicate" {
				failure := requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
				if failure.Class() != vm.ErrorClassInvalidInput || failure.Err.Error() != "source has proved compile violations" || failure.Span.HasLocation() {
					t.Fatalf("duplicate declaration returned %+v with span %v", failure, failure.Span)
				}
			} else {
				requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
			}
		})
	}
	t.Run("length variable", func(t *testing.T) {
		src := strings.Replace(text, "    code = Trim$(raw)", "    Dim count As Long\n    count = 2\n    code = Trim$(raw)", 1)
		src = strings.Replace(src, "Left$(code, 2)", "Left$(code, count)", 1)
		got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(src), "RawRoute", mixedRouteInput, 1000)
		requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
	})
}

func TestRawRouteCancellation(t *testing.T) {
	text := readSubstringFixture(t, "raw-route")
	for _, stage := range []struct {
		name             string
		tick, start, end int
		concat           bool
	}{
		{"left copy", 49, 116, 130, false},
		{"first concatenation", 54, 131, 132, true},
		{"right copy", 61, 139, 154, false},
		{"second concatenation", 65, 137, 138, true},
		{"result store", 71, 105, 154, false},
		{"output", 77, 116, 154, false},
	} {
		t.Run(stage.name, func(t *testing.T) {
			budget := uint64(stage.tick - 1)
			got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), "RawRoute", mixedRouteInput, budget)
			failure := requireMixedRouteFailure(t, got, err, ExecutionBudget)
			cancelBudget := budget
			if stage.concat {
				if failure.Class() != vm.ErrorClassResourceLimit || failure.Err.Error() != "String concatenation exceeds the available execution budget" {
					t.Fatalf("concatenation budget failure: %v", failure)
				}
				requireRouteFailureSpan(t, failure, text, stage.start, stage.end)
				// Concatenation checks the complete copy cost before its first copy tick.
				cancelBudget = 94
			}
			ctx := &accountCancelAtTick{Context: t.Context(), remaining: stage.tick + 2}
			got, err = ExecuteStringRuntimeFunction(ctx, declaredStringInput(text), "RawRoute", mixedRouteInput, cancelBudget)
			failure = requireMixedRouteFailure(t, got, err, ExecutionCancelled)
			if failure.Class() != vm.ErrorClassCancellation {
				t.Fatalf("cancellation class: %s", failure.Class())
			}
			requireRouteFailureSpan(t, failure, text, stage.start, stage.end)
		})
	}
}

func requireRouteFailureSpan(t *testing.T, failure *ExecutionError, text string, start, end int) {
	t.Helper()
	lo, hi := failure.Span.Bounds()
	if lo != start || hi != end || failure.Span.Source().Text() != text {
		t.Fatalf("range [%d,%d), want [%d,%d) in original snapshot", lo, hi, start, end)
	}
}

func requireRouteBudgetEdges(t *testing.T, text, entry, input, want string, ticks uint64, start, end int) {
	t.Helper()
	for _, limit := range []uint64{0, ticks - 1, ticks, ticks + 1} {
		got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), entry, input, limit)
		switch limit {
		case 0:
			failure := requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
			if failure.Class() != vm.ErrorClassInvalidInput || failure.Span.HasLocation() ||
				failure.Err.Error() != "context, function name, and positive budget are required" {
				t.Fatalf("zero budget returned %+v with span %v", failure, failure.Span)
			}
		case ticks - 1:
			failure := requireMixedRouteFailure(t, got, err, ExecutionBudget)
			if failure.Class() != vm.ErrorClassResourceLimit ||
				failure.Err.Error() != "String result conversion exceeds the available execution budget" {
				t.Fatalf("budget %d: %v", limit, failure)
			}
			requireRouteFailureSpan(t, failure, text, start, end)
		default:
			if err != nil || got.Value.Type != "String" || got.Value.String != want || got.Instructions != ticks {
				t.Fatalf("budget %d: result=%+v error=%v, want %q / %d ticks", limit, got, err, want, ticks)
			}
		}
	}
}

func TestRawRouteLowering(t *testing.T) {
	text := readSubstringFixture(t, "raw-route")
	r := checkRegionCodeForReview(t, text)
	program, proc, locations, err := prepareLongFunction(r.ir, "RawRoute")
	if err != nil || len(program) != 2 || program[0].Op != vm.AssignString || program[1].Op != vm.AssignString {
		t.Fatalf("program=%+v error=%v", program, err)
	}
	type operation struct {
		op         vm.Op
		id         intrinsic.ID
		start, end int
	}
	want := [][]operation{
		{
			{vm.LoadString, intrinsic.Invalid, 96, 99},
			{vm.CallIntrinsic, intrinsic.TrimString, 90, 100},
		},
		{
			{vm.LoadString, intrinsic.Invalid, 122, 126},
			{vm.PushInteger, intrinsic.Invalid, 128, 129},
			{vm.Convert, intrinsic.Invalid, 128, 129},
			{vm.CallIntrinsic, intrinsic.LeftString, 116, 130},
			{vm.PushString, intrinsic.Invalid, 133, 136},
			{vm.ConcatString, intrinsic.Invalid, 131, 132},
			{vm.LoadString, intrinsic.Invalid, 146, 150},
			{vm.PushInteger, intrinsic.Invalid, 152, 153},
			{vm.Convert, intrinsic.Invalid, 152, 153},
			{vm.CallIntrinsic, intrinsic.RightString, 139, 154},
			{vm.ConcatString, intrinsic.Invalid, 137, 138},
		},
	}
	for i, stmt := range program {
		if len(stmt.Value) != len(want[i]) {
			t.Fatalf("statement %d instructions=%+v", i, stmt.Value)
		}
		for j, expected := range want[i] {
			got := stmt.Value[j]
			span, _ := r.sourceModule.Source.Span(expected.start, expected.end)
			if got.Op != expected.op || got.Intrinsic != expected.id || got.Span != span {
				t.Errorf("statement %d instruction %d=%+v, want %+v", i, j, got, expected)
			}
		}
	}
	value := program[1].Value
	if local := program[0].Location; value[0].Location != local || value[6].Location != local ||
		program[1].Location != locations[proc.result] || program[0].Value[0].Location != locations[proc.parameters[0]] ||
		program[1].Location == local || program[0].Value[0].Location == local ||
		program[0].Value[0].Location == program[1].Location ||
		value[1].Type != "Integer" || value[1].Integer != 2 || value[7].Type != "Integer" || value[7].Integer != 3 ||
		value[2].From != "Integer" || value[2].To != "Long" || value[8].From != "Integer" || value[8].To != "Long" {
		t.Fatalf("locations or conversions do not match declared String selection: %+v", program)
	}
}

func TestRawRouteRetainsIndependentCheckedOperands(t *testing.T) {
	text := readSubstringFixture(t, "raw-route")
	r := checkRegionCodeForReview(t, text)
	m := r.ir
	body := m.procedures[0].operations
	for i, op := range body {
		live := op.assignment.association.expression
		saved := m.original.checks.ValueAssignments[i].expression
		if live == saved {
			t.Fatalf("assignment %d shares the checked root", i)
		}
	}
	live := body[1].assignment.association.expression
	saved := m.original.checks.ValueAssignments[1].expression
	if live.left.left.arguments[0] == saved.left.left.arguments[0] ||
		live.right.arguments[0] == saved.right.arguments[0] {
		t.Fatal("repeated local reads share storage with their retained checked evidence")
	}
}
