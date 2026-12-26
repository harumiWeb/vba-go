package compile

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const mixedNamedFixture = `Option Explicit
Public Function RowGap(ByVal row As String, ByVal n As Long) As Long
RowGap = GapFor(QuOtA:=n, ToKeN:=row)
End Function
Private Function GapFor(ByVal token As String, ByVal quota As Long) As Long
GapFor = quota - Len(token)
End Function
`

const mixedNamedCall = "GapFor(QuOtA:=n, ToKeN:=row)"

func mixedNamedInput(text string) Input {
	return Input{ProjectName: "Mixed", ModuleName: "Helpers", Text: text, AttributesKnownEmpty: true}
}

func mixedNamedRun(ctx context.Context, text, row string, n int32, budget uint64, mode ExecutionCheckMode) (ExecutionResult, error) {
	return ExecuteFunction(ctx, mixedNamedInput(text), "RowGap", []ExecutionArgument{
		{Kind: ExecutionArgumentString, String: row}, {Kind: ExecutionArgumentLong, Long: n},
	}, budget, mode)
}

func TestMixedNamedSourceOrderAndFormalIdentity(t *testing.T) {
	for _, tc := range []struct {
		call  string
		order []uint32
	}{
		{mixedNamedCall, []uint32{1, 0}},
		{"GapFor(token:=row, quota:=n)", []uint32{0, 1}},
		{"GapFor(row, QuOtA:=n)", []uint32{0, 1}},
	} {
		t.Run(tc.call, func(t *testing.T) {
			text := strings.Replace(mixedNamedFixture, mixedNamedCall, tc.call, 1)
			for _, check := range []func(Input) (Result, error){Check, checkRuntime} {
				r, err := check(mixedNamedInput(text))
				if err != nil || !r.ir.coverage.complete() || len(r.Calls) != 1 {
					t.Fatalf("normal source: gaps=%+v violations=%+v err=%v", r.Gaps, r.Violations, err)
				}
				c := &r.Calls[0]
				if !c.ArgumentsChecked || !c.argumentsAssociated || len(c.Arguments) != 2 {
					t.Fatalf("incomplete mapping: %+v", c)
				}
				p := &r.ir.procedures[0]
				if len(p.mixedNamed) != 1 || len(p.operations) != 1 || p.mixedNamed[0].index != 0 || p.mixedNamed[0].origin.bodyIndex != 0 {
					t.Fatalf("direct source ordinal: %+v", p)
				}
				b := p.operations[0].assignment.value.call
				var order []uint32
				for i, a := range b.arguments {
					order = append(order, a.formalIndex)
					formal := c.parameters[tc.order[i]]
					if a.parameter.id != (boundID{formal.Name.Span, boundParameterRole}) || a.parameter.site != formal.Name ||
						a.passingMode != syntax.ByVal || c.Arguments[i].Parameter != formal.Name || a.fact.Label != c.Arguments[i].Label ||
						a.value.site != c.Arguments[i].Expression || a.value.declaration.declaration != c.Arguments[i].Declaration.Span ||
						a.value.site.Span.Source() != r.ir.source || a.parameter.id.declaration.Source() != r.ir.source {
						t.Fatalf("source/formal identity: %+v", a)
					}
				}
				if !slices.Equal(order, tc.order) || r.ir.original.checks.ValueAssignments[0].expression == r.ValueAssignments[0].expression ||
					r.ir.original.checks.ValueAssignments[0].expression.call == r.ValueAssignments[0].expression.call {
					t.Fatalf("independent checked call and source order: %v", order)
				}
				programs, entry, err := prepareCallableModule(r.ir, "RowGap")
				if err != nil || len(programs) != 2 {
					t.Fatalf("prepare normal module: %v", err)
				}
				found := false
				for _, ins := range programs[entry].Code {
					if ins.Op == vm.AssignLong {
						for _, call := range ins.Value {
							if call.Op == vm.CallFunction {
								found = slices.Equal(call.ArgumentParameters, tc.order)
								t.Logf("source-order mapping %v; call %v; argument programs %+v", call.ArgumentParameters, call.Span, call.Arguments)
							}
						}
					}
				}
				if !found {
					t.Fatal("lowering lost formal ordinals")
				}
			}
			for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
				got, err := mixedNamedRun(t.Context(), text, "ABC", 9, 100000, mode)
				if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: 6}) {
					t.Fatalf("named value: %+v %v", got, err)
				}
			}
		})
	}
}

func TestMixedNamedKnownAssociationDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, call, prefix string
		code               diagnostic.Code
		primary, previous  string
	}{
		{"order", "GapFor(token:=row, n)", "", "compile.argument-order", "n)", "GapFor(token:=row, n)"},
		{"count", "GapFor(token:=row)", "", "compile.argument-count", "GapFor(token:=row)", "GapFor(ByVal"},
		{"duplicate", "GapFor(row, quota:=n, ToKeN:=row)", "", "compile.argument-duplicate", "ToKeN:=", "row, quota"},
		{"name", "GapFor(token:=row, other:=n)", "", "compile.argument-name", "other:=", "GapFor(ByVal"},
		{"boolean-name", "GapFor(token:=row, other:=flag)", "Dim flag As Boolean\nflag = True\n", "compile.argument-name", "other:=", "GapFor(ByVal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(mixedNamedFixture, "RowGap = "+mixedNamedCall, tc.prefix+"RowGap = "+tc.call, 1)
			for _, check := range []func(Input) (Result, error){Check, checkRuntime} {
				r, err := check(mixedNamedInput(text))
				if err != nil || len(r.Violations) != 1 || r.Violations[0].Code != tc.code || len(r.Gaps) != 0 {
					t.Fatalf("diagnostic: %+v %+v %v", r.Violations, r.Gaps, err)
				}
				v := r.Violations[0]
				lo, hi := v.Span.Bounds()
				pl, ph := v.Previous.Bounds()
				primaryLen := len(tc.primary)
				if tc.name == "order" {
					primaryLen = 1
				}
				if tc.name == "duplicate" {
					primaryLen = 5
				}
				if strings.Contains(tc.name, "name") {
					primaryLen = 5
				}
				previousLen := len(tc.previous)
				if strings.HasPrefix(tc.previous, "GapFor(ByVal") {
					previousLen = 6
				}
				if tc.name == "duplicate" {
					previousLen = 3
				}
				if lo != strings.Index(text, tc.primary) || hi-lo != primaryLen || pl != strings.Index(text, tc.previous) || ph-pl != previousLen {
					t.Fatalf("original diagnostic sites: %+v", v)
				}
				if r.Calls[0].ArgumentsChecked || r.Calls[0].argumentsAssociated {
					t.Fatal("invalid association acquired checked facts")
				}
				t.Logf("%s primary=[%d,%d) previous=[%d,%d)", v.Code, lo, hi, pl, ph)
			}
			for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
				got, err := mixedNamedRun(t.Context(), text, "ABC", 9, 100000, mode)
				ee, ok := errors.AsType[*ExecutionError](err)
				if !ok || ee.Class() != vm.ErrorClassInvalidInput || got != (ExecutionResult{}) {
					t.Fatalf("invalid input: %+v %v", got, err)
				}
			}
		})
	}
}

func TestMixedNamedMappedTypeGap(t *testing.T) {
	for _, tc := range []struct{ call, prefix string }{
		{"GapFor(token:=row, quota:=flag)", "Dim flag As Boolean\nflag = True\n"},
		{"GapFor(token:=n, quota:=row)", ""},
	} {
		text := strings.Replace(mixedNamedFixture, "RowGap = "+mixedNamedCall, tc.prefix+"RowGap = "+tc.call, 1)
		for _, check := range []func(Input) (Result, error){Check, checkRuntime} {
			r, err := check(mixedNamedInput(text))
			if err != nil || len(r.Violations) != 0 || len(r.Gaps) == 0 || !r.Calls[0].argumentsAssociated || r.Calls[0].ArgumentsChecked {
				t.Fatalf("post-association type gap: %+v %v", r, err)
			}
		}
	}
}

func TestMixedNamedByValAndRepeatedEdges(t *testing.T) {
	for _, call := range []string{mixedNamedCall, "GapFor(row, n)"} {
		text := strings.Replace(mixedNamedFixture, "RowGap = "+mixedNamedCall, "Dim part As Long\npart = "+call+"\npart = "+call+"\nRowGap = n - Len(row)", 1)
		text = strings.Replace(text, "GapFor = quota - Len(token)", "token = \"X\"\nquota = 1\nGapFor = quota - Len(token)", 1)
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := mixedNamedRun(t.Context(), text, "ABC", 9, 100000, mode)
			if err != nil || got.Value.Long != 6 {
				t.Fatalf("caller independence after two edges: %+v %v", got, err)
			}
		}
	}
}

func TestMixedNamedNormalSourceBoundaries(t *testing.T) {
	for _, call := range []string{"GapFor(token:=row, quota:=1)", "GapFor(token:=(row), quota:=n)", "GapFor(token:=row, quota:=n + 1)", "GapFor(token:=row, quota:=Len(row))", "GapFor(token:=row, quota:=)", "Helpers.GapFor(token:=row, quota:=n)"} {
		text := strings.Replace(mixedNamedFixture, mixedNamedCall, call, 1)
		got, err := mixedNamedRun(t.Context(), text, "ABC", 9, 100000, ExecutionCheckRuntime)
		if err == nil || got != (ExecutionResult{}) {
			t.Fatalf("excluded ordinary source %s: %+v %v", call, got, err)
		}
	}
	for _, replacement := range []string{"Public Function GapFor", "Private Function GapFor(ByRef"} {
		old := "Private Function GapFor"
		if strings.HasSuffix(replacement, "(ByRef") {
			old += "(ByVal"
		}
		text := strings.Replace(mixedNamedFixture, old, replacement, 1)
		got, err := mixedNamedRun(t.Context(), text, "ABC", 9, 100000, ExecutionCheckRuntime)
		if err == nil || got != (ExecutionResult{}) {
			t.Fatalf("signature boundary: %+v %v", got, err)
		}
	}
	for _, decl := range []string{"Dim RoW As String", "Dim RoW() As String"} {
		text := strings.Replace(mixedNamedFixture, "\nEnd Function", "\n"+decl+"\nEnd Function", 1)
		r, err := Check(mixedNamedInput(text))
		if err != nil || len(r.Violations) == 0 || r.Calls[0].ArgumentsChecked {
			t.Fatalf("later declaration collision: %+v %v", r, err)
		}
	}
	text := strings.Replace(mixedNamedFixture, mixedNamedCall, "GapFor(row, QuOtA:=n)", 1)
	got, err := ExecuteStringLongLongFunction(t.Context(), mixedNamedInput(text), "GapFor", "ABC", 9, 100000)
	if err == nil || got != (ExecutionResult{}) {
		t.Fatalf("Private entry: %+v %v", got, err)
	}
	// Migrate only the existing bare-name suffix exclusion.
	fixture := strings.Replace(issue70Fixture(t), issue70Call, "CharacterCode(row, position:=position)", 1)
	issue70Long(t, fixture, issue70Entry, "A", 1, 1)
}

func TestMixedNamedBudgetCancellationAndOverflow(t *testing.T) {
	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		full, err := mixedNamedRun(t.Context(), mixedNamedFixture, "ABC", 9, 100000, mode)
		if err != nil || full.Value.Long != 6 {
			t.Fatalf("complete: %+v %v", full, err)
		}
		// Three entry-copy ticks, Assign, Call, formal String load, Long
		// load/Convert, then three callee-copy ticks. Pure actuals retain the
		// existing formal evaluation order even when source ordinals reverse.
		for _, tc := range []struct {
			budget uint64
			token  string
			start  int
		}{{5, "row", 118}, {6, "n", 108}, {7, "n", 108}, {8, mixedNamedCall, 94}, {9, mixedNamedCall, 94}, {10, mixedNamedCall, 94}} {
			got, err := mixedNamedRun(t.Context(), mixedNamedFixture, "ABC", 9, tc.budget, mode)
			ee, ok := errors.AsType[*ExecutionError](err)
			if !ok || ee.Class() != vm.ErrorClassResourceLimit || ee.Code != ExecutionBudget || got != (ExecutionResult{}) {
				t.Fatalf("budget %d: %+v %v", tc.budget, got, err)
			}
			lo, hi := ee.Span.Bounds()
			if lo != tc.start || hi-lo != len(tc.token) {
				t.Fatalf("budget %d span: %v", tc.budget, ee.Span)
			}
			ctx, cancel := context.WithCancel(t.Context())
			hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: int(tc.budget) + 3}
			got, err = mixedNamedRun(hook, mixedNamedFixture, "ABC", 9, 100000, mode)
			cancel()
			ee, ok = errors.AsType[*ExecutionError](err)
			if !ok || ee.Class() != vm.ErrorClassCancellation || !errors.Is(err, context.Canceled) || got != (ExecutionResult{}) {
				t.Fatalf("cancel %d: %+v %v", tc.budget, got, err)
			}
			lo, hi = ee.Span.Bounds()
			if lo != tc.start || hi-lo != len(tc.token) {
				t.Fatalf("cancel %d span: %v", tc.budget, ee.Span)
			}
			t.Logf("mode=%d budget=%d/check=%d first=[%d,%d)", mode, tc.budget, tc.budget+3, lo, hi)
		}
		got, err := mixedNamedRun(t.Context(), mixedNamedFixture, "A", -2147483648, 100000, mode)
		ee, ok := errors.AsType[*ExecutionError](err)
		if !ok || ee.Code != ExecutionOverflow || ee.Class() != vm.ErrorClassGuestRuntime || got != (ExecutionResult{}) {
			t.Fatalf("helper overflow: %+v %v", got, err)
		}
		lo, hi := ee.Span.Bounds()
		if lo != 227 || hi != 228 {
			t.Fatalf("helper operator: %v", ee.Span)
		}
		t.Logf("mode=%d complete=%d; helper overflow=[%d,%d)", mode, full.Instructions, lo, hi)
	}
}

func TestMixedNamedPreparedDepthLimit(t *testing.T) {
	r, err := Check(mixedNamedInput(mixedNamedFixture))
	if err != nil {
		t.Fatal(err)
	}
	procedures, entry, err := prepareCallableModule(r.ir, "RowGap")
	if err != nil {
		t.Fatal(err)
	}
	arguments := []vm.Value{{Kind: vm.ValueKindString, String: []uint16{'A', 'B', 'C'}}, {Kind: vm.ValueKindLong, Number: 9}}
	got, err := vm.ExecuteFunctionValues(t.Context(), procedures, entry, arguments, 100000, 1)
	ee, ok := errors.AsType[*ExecutionError](err)
	if !ok || ee.Code != ExecutionCallDepthLimit || ee.Class() != vm.ErrorClassResourceLimit || got.Used != 0 {
		t.Fatalf("prepared normal-call depth: %+v %v", got, err)
	}
	lo, hi := ee.Span.Bounds()
	if lo != 94 || hi != 122 {
		t.Fatalf("depth limit lost call site: %v", ee.Span)
	}
	t.Logf("normal lowered call with depth=1 rejected at [%d,%d)", lo, hi)
}
