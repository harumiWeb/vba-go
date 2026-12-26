package compile

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const longResultCopySource = issue5Dim + "delta = 41\nBalance = n\nLet delta = bALANCE\nBalance = 2" + issue5End

func TestLongResultCopyValuesAndOwners(t *testing.T) {
	const initial = issue5Dim + "delta = Balance\nBalance = 2" + issue5End
	const mixed = issue5Dim + "Dim other As Long\nBalance = 19\ndelta = bALANCE\nother = Balance + 0\nBalance = 2\nBalance = delta + other\nEnd Function\n"
	const peer = "Public Function Other(ByVal row As String, ByVal n As Long) As Long\nDim delta As Long\nOther = n\ndelta = oTHER\nOther = 2\nOther = delta\nEnd Function\n"
	for _, tc := range []struct {
		text, entry string
		n, want     int32
	}{
		{longResultCopySource, "Balance", -2147483648, -2147483648},
		{longResultCopySource, "Balance", 2147483647, 2147483647},
		{initial, "Balance", 2147483647, 0},
		{mixed, "Balance", -2147483648, 38},
		{initial + peer, "Balance", 7, 0},
		{initial + peer, "Other", 2147483647, 2147483647},
	} {
		args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: "row"}, {Kind: ExecutionArgumentLong, Long: tc.n}}
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			result, err := ExecuteFunction(t.Context(), issue69Input(tc.text), tc.entry, args, 100000, mode)
			if err != nil || result.Value != (ExecutionValue{Type: "Long", Long: tc.want}) {
				t.Fatalf("%s n=%d: %+v %v, want %d", tc.entry, tc.n, result, err, tc.want)
			}
		}
	}
	for _, r := range issue69Checks(t, mixed) {
		proc := r.ir.procedures[0]
		if len(proc.longLocals) != 2 || !proc.longLocals[0].bare || proc.longLocals[1].bare ||
			proc.longLocals[0].span == proc.longLocals[1].span {
			t.Fatalf("bare and arithmetic records: %+v", proc.longLocals)
		}
	}
}

func TestLongResultCopyExclusions(t *testing.T) {
	const bare = "delta = Balance"
	const tail = "\nEnd Function\n"
	for name, text := range map[string]string{
		"group":       issue5Dim + "delta = (Balance)" + tail,
		"child":       issue5Dim + "If n > 0 Then\ndelta = 1\nElse\n" + bare + "\nEnd If" + tail,
		"later":       issue5Header + bare + "\nDim delta As Long" + tail,
		"collision":   issue5Dim + bare + "\nDim DELTA As Long" + tail,
		"formal":      issue5Dim + bare + "\nDim N As Long" + tail,
		"private":     strings.Replace(issue5Dim, "Public", "Private", 1) + bare + tail,
		"implicit":    strings.Replace(issue5Dim, "Public ", "", 1) + bare + tail,
		"one-formal":  strings.Replace(issue5Dim, "ByVal row As String, ", "", 1) + bare + tail,
		"ref-formal":  strings.Replace(issue5Dim, "ByVal n As Long", "ByRef n As Long", 1) + bare + tail,
		"array":       issue5Header + "Dim delta(1) As Long\n" + bare + tail,
		"result":      issue5Dim + "Balance = Balance" + tail,
		"module":      strings.Replace(issue5Header, "Public", "Private delta As Long\nPublic", 1) + bare + tail,
		"other-owner": issue5Dim + "delta = Other" + tail + "Public Function Other(ByVal row As String, ByVal n As Long) As Long\nOther = n\nEnd Function\n",
	} {
		t.Run(name, func(t *testing.T) {
			for _, r := range issue69Checks(t, text) {
				for _, a := range r.ValueAssignments {
					if a.longResultCopy {
						t.Fatalf("out-of-profile source acquired copy proof: %+v", a)
					}
				}
				for _, proc := range r.ir.procedures {
					if len(proc.longLocals) != 0 {
						t.Fatalf("out-of-profile source acquired retained record: %+v", proc.longLocals)
					}
				}
			}
		})
	}
}

func TestLongResultCopyPreparedLimits(t *testing.T) {
	const stmt = "Let delta = bALANCE"
	text := longResultCopySource
	statementStart := strings.Index(text, stmt)
	rhsStart := statementStart + len("Let delta = ")
	for _, r := range issue69Checks(t, text) {
		m := r.ir
		programs, entry, err := prepareCallableModule(m, "Balance")
		if err != nil {
			t.Fatal(err)
		}
		code, proc, locations, err := prepareLongFunction(m, "Balance")
		if err != nil || len(proc.longLocals) != 1 || len(code) != 5 {
			t.Fatalf("prepare: %v", err)
		}
		proof := proc.longLocals[0]
		operation := proc.operations[proof.index]
		resultLoc, localLoc := locations[proc.result], locations[proof.destination]
		stringLoc, longLoc := locations[proc.parameters[0]], locations[proc.parameters[1]]
		seen := map[vm.Location]bool{resultLoc: true, localLoc: true, stringLoc: true, longLoc: true}
		instruction := code[proof.index]
		if len(seen) != 4 || proof.index != 2 || proof.sourceIndex != 3 || !proof.bare ||
			instruction.Op != vm.AssignLong || instruction.Type != "Long" || instruction.Location != localLoc ||
			len(instruction.Value) != 1 || instruction.Value[0].Op != vm.LoadLong || instruction.Value[0].Location != resultLoc ||
			instruction.ValueSpan != instruction.Value[0].Span || operation.assignment.association.expression == proof.rhs {
			t.Fatal("copy must have one result load and a distinct Long local store with independent evidence")
		}
		issue68RequireExecutionSite(t, instruction.Span, text, statementStart, statementStart+len(stmt))
		issue68RequireExecutionSite(t, instruction.ValueSpan, text, rhsStart, rhsStart+len("bALANCE"))
		slotTemplate := programs[entry].Slots
		if !reflect.DeepEqual(slotTemplate[resultLoc], vm.Value{Kind: vm.ValueKindLong}) {
			t.Fatal("result must start at Long zero")
		}
		for i := range m.original.checks.ValueAssignments {
			a := &m.original.checks.ValueAssignments[i]
			if a.longResultCopy && (a.expression == operation.assignment.association.expression || a.expression == proof.rhs) {
				t.Fatal("retained checked leaf aliases mutable or independent source evidence")
			}
		}
		for _, input := range []int64{-2147483648, 2147483647} {
			for _, tt := range []struct {
				ticks uint64
				site  source.Span
				saved int64
			}{
				{4, instruction.Span, 41},
				{5, instruction.ValueSpan, 41},
				{6, code[3].Span, input},
			} {
				for _, cancel := range []bool{false, true} {
					slots := make(vm.Storage, len(slotTemplate))
					for key, val := range slotTemplate {
						slots[key] = val
					}
					slots[stringLoc] = vm.Value{Kind: vm.ValueKindString, String: []uint16{'r'}}
					slots[longLoc] = vm.Value{Kind: vm.ValueKindLong, Number: input}
					ctx := t.Context()
					budget, wantCode := tt.ticks, vm.ErrorBudget
					if cancel {
						cancellable, stop := context.WithCancel(ctx)
						defer stop()
						ctx, budget, wantCode = &issue69Cancel{cancellable, stop, int(tt.ticks)}, 100000, vm.ErrorCancelled
					}
					_, runErr := vm.Execute(ctx, code, slots, budget)
					vmErr, ok := runErr.(*vm.ExecutionError)
					if !ok || vmErr.Code != wantCode || vmErr.Span != tt.site {
						t.Fatalf("ticks=%d cancel=%t: %v", tt.ticks, cancel, runErr)
					}
					if !reflect.DeepEqual(slots[localLoc], vm.Value{Kind: vm.ValueKindLong, Number: tt.saved}) ||
						!reflect.DeepEqual(slots[resultLoc], slots[longLoc]) ||
						!reflect.DeepEqual(slots[longLoc], vm.Value{Kind: vm.ValueKindLong, Number: input}) ||
						!reflect.DeepEqual(slots[stringLoc], vm.Value{Kind: vm.ValueKindString, String: []uint16{'r'}}) {
						t.Fatalf("ticks=%d cancel=%t: unexpected slots: %+v", tt.ticks, cancel, slots)
					}
					start, end := vmErr.Span.Bounds()
					t.Logf("n=%d ticks=%d cancel=%t span=[%d,%d) local=%d result=%d", input, tt.ticks, cancel, start, end, slots[localLoc].Number, slots[resultLoc].Number)
				}
			}
		}
	}
}
