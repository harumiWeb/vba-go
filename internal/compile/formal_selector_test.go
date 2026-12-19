package compile

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func formalSelectorText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/formal-string-selector.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func formalSelectorRun(t *testing.T, text, entry, row string, budget uint64, mode ExecutionCheckMode) (ExecutionResult, error) {
	t.Helper()
	return ExecuteFunction(t.Context(), issue72Input(text), entry, issue72Args(row), budget, mode)
}

func TestFormalSelectorOriginalProofAndExecution(t *testing.T) {
	bare := formalSelectorText(t)
	trimRaw := strings.Replace(bare, "Select Case row", "Dim mark As String\nmark = Trim$(row)\nSelect Case row", 1)
	trimLocal := strings.Replace(trimRaw, "Select Case row", "Select Case mark", 1)
	for _, tc := range []struct {
		name, text string
		formal     bool
	}{
		{"bare", bare, true}, {"trim-raw", trimRaw, true}, {"trim-local", trimLocal, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range issue72Modes {
				r := issue72Checked(t, mode.check, tc.text)
				if !r.ir.coverage.complete() || len(r.ir.procedures) != 1 {
					t.Fatalf("normal source: gaps=%+v violations=%+v", r.Gaps, r.Violations)
				}
				p := &r.ir.procedures[0]
				if len(p.cases) != 1 {
					t.Fatalf("Case proof: %+v", p)
				}
				proof := p.cases[0]
				if tc.formal {
					f := proof.formal
					if f.ordinal != 0 || f.id != p.parameters[0] || f.id.role != boundParameterRole || f.owner != p.id || f.variable.Text != "row" || f.typ.Text != "String" || f.passing.Text != "ByVal" || f.mode != syntax.ByVal ||
						f.variable.Span.Source() != r.ir.source || f.clause.Selector != proof.clause.Selector || r.ir.symbols[f.id].owner != p.id {
						t.Fatalf("original formal identity: %+v", f)
					}
					original := r.ir.original.formalCases[p.id]
					if len(original) != 1 || !proof.sameSource(&original[0]) || &original[0] == &p.cases[0] || !r.ir.hasFormalSelector(p.id) {
						t.Fatal("independent original Case witness")
					}
					other := issue72Checked(t, mode.check, tc.text)
					if other.ir.source == r.ir.source || other.ir.procedures[0].parameters[0] == f.id {
						t.Fatal("same bytes are not the same snapshot")
					}
				} else if proof.formal != (selectorFormal{}) || proof.local.role != boundLocalRole || r.ir.hasFormalSelector(p.id) {
					t.Fatal("local path acquired entry-only formal identity")
				}
				programs, entry, err := prepareCallableModule(r.ir, "RateRow")
				if err != nil {
					t.Fatal(err)
				}
				ins := programs[entry].Code[proof.index]
				if ins.Op != vm.If || len(ins.Condition) != 3 || len(ins.Then) != 1 || len(ins.Else) != 1 || ins.Span != proof.span {
					t.Fatalf("one prepared condition and both branches: %+v", ins)
				}
				load, push, compare := ins.Condition[0], ins.Condition[1], ins.Condition[2]
				if load.Op != vm.LoadString || load.Span != proof.clause.Selector.Span || push.Op != vm.PushString || push.Span != proof.clause.Literal.Span || compare.Op != vm.CompareString || compare.Span != proof.clause.Header.Span || compare.Operator != "=" || p.operations[proof.index].branch.condition.binary.operator != (syntax.Atom{}) {
					t.Fatalf("tokenless comparison origin: %+v", ins.Condition)
				}
				if tc.formal && load.Location != programs[entry].Parameters[0] {
					t.Fatal("selector loaded a different slot")
				}
				t.Logf("mode=%s form=%s formal=%v selector=%v Case=%v one-load=%+v", mode.name, tc.name, proof.formal, proof.clause.Selector.Span, proof.clause.Header.Span, ins.Condition)
				for _, row := range []string{"A", "a", "", " A ", "Ａ", "😀"} {
					want := int32(7)
					if row == "A" || !tc.formal && row == " A " {
						want = 3
					}
					got, err := formalSelectorRun(t, tc.text, "RateRow", row, 100000, mode.mode)
					if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: want}) {
						t.Fatalf("raw/local %q: %+v %v", row, got, err)
					}
				}
			}
		})
	}
}

func TestFormalSelectorOrdinaryHeaders(t *testing.T) {
	for _, tc := range []struct {
		name, header, typ string
		end               int
		function          bool
	}{
		{"implicit-byref", "row As String", "", 145, false},
		{"byref", "ByRef row As String", "", 151, false},
		{"optional", "Optional ByVal row As String", "Long", 160, false},
		{"optional-default", "Optional ByVal row As String = \"A\"", "Long", 166, false},
		{"array", "ByRef row() As String", "Long", 153, false},
		{"paramarray", "ParamArray row() As Variant", "Long", 159, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(formalSelectorText(t), "ByVal row As String", tc.header, 1)
			for _, mode := range issue72Modes {
				r := issue72Checked(t, mode.check, text)
				module, err := parseSource(r.ir.source)
				if err != nil {
					t.Fatal(err)
				}
				p := module.Items[1]
				lo, hi := p.Span.Bounds()
				if lo != 16 || hi != tc.end || p.Type.Text != tc.typ || len(r.Violations) != 0 || r.ir.coverage.complete() {
					t.Fatalf("header atoms: %+v gaps=%+v", p, r.Gaps)
				}
				if tc.function {
					if p.Kind != syntax.Function || p.Name.Text != "RateRow" || len(p.Parameters) != 1 || len(p.Body) != 1 || p.Body[0].Kind != syntax.SingleCase || len(r.Gaps) != 2 || r.Gaps[0].Code != "compile.paramarray-parameter-unverified" || r.Gaps[1].Code != "compile.case-condition-unverified" {
						t.Fatalf("ParamArray boundary: %+v %+v", p, r.Gaps)
					}
				} else if p.Kind != syntax.Unknown || p.Name != (syntax.Atom{}) || len(p.Parameters) != 0 || len(p.Body) != 0 || len(r.Gaps) != 1 || r.Gaps[0].Code != "compile.unsupported" || r.Gaps[0].Span != p.Span || !slices.Contains(r.ir.coverage.holes, p.Span) {
					t.Fatalf("opaque declaration: %+v %+v", p, r.Gaps)
				}
				programs, entry, err := prepareCallableModule(r.ir, "RateRow")
				ee, ok := errors.AsType[*ExecutionError](err)
				if !ok || len(programs) != 0 || entry != 0 || !tc.function && ee.Span.HasLocation() {
					t.Fatalf("whole declaration prepare boundary: %v", err)
				}
				got, err := formalSelectorRun(t, text, "RateRow", "A", 100000, mode.mode)
				issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
			}
		})
	}
}

func TestFormalSelectorCollisionAndUnsupportedSource(t *testing.T) {
	base := formalSelectorText(t)
	text := strings.Replace(base, "End Select\n", "End Select\nDim RoW() As String\n", 1)
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-local" || len(r.Gaps) != 1 || r.Gaps[0].Code != "compile.case-condition-unverified" {
			t.Fatalf("independent collision and gap: %+v %+v", r.Violations, r.Gaps)
		}
		issue70Site(t, r.Violations[0].Span, text, "RoW", 143)
		issue70Site(t, r.Violations[0].Previous, text, "row", 46)
		issue70Site(t, r.Gaps[0].Span, text, base[69:138], 69)
		got, err := formalSelectorRun(t, text, "RateRow", "A", 100000, mode.mode)
		ee := issue70Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput, 0)
		if ee.Span.HasLocation() {
			t.Fatal("proved violation lost priority")
		}
	}
	for _, text := range []string{
		strings.Replace(base, "Public Function", "Private Function", 1),
		strings.Replace(base, "Option Explicit\n", "Option Explicit\nOption Compare Binary\n", 1),
		strings.Replace(base, "Option Explicit\n", "Option Explicit\nOption Compare Text\n", 1),
		strings.Replace(base, "Case \"A\"", "Case \"A\", \"B\"", 1),
		strings.Replace(base, "Case \"A\"", "Case \"A\" To \"Z\"", 1),
		strings.Replace(base, "Select Case row", "Select Case Trim$(row)", 1),
		strings.Replace(strings.Replace(base, "Select Case row", "If row = \"A\" Then\nSelect Case row", 1), "End Select", "End Select\nEnd If", 1),
	} {
		for _, mode := range issue72Modes {
			got, err := formalSelectorRun(t, text, "RateRow", "A", 100000, mode.mode)
			issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
		}
	}
}

func TestFormalSelectorOnlyNewRouteIsEntryOnly(t *testing.T) {
	base := formalSelectorText(t)
	caller := "Option Explicit\nPublic Function Entry(ByVal text As String) As Long\nEntry = RateRow(text)\nEnd Function\n"
	for _, call := range []string{"RateRow(text)", "RateRow()", "RateRow(1, 2)", "RateRow(other:=text)"} {
		text := strings.Replace(caller, "RateRow(text)", call, 1) + strings.TrimPrefix(base, "Option Explicit\n")
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, text)
			if len(r.Violations) != 0 || len(r.Calls) != 1 || r.Calls[0].ArgumentsChecked || r.Calls[0].argumentsAssociated || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
				return g.Code == entryOnlyCallCode && g.Reason == diagnostic.Unsupported && g.Span == r.Calls[0].Span
			}) {
				t.Fatalf("resolved entry-only before argument association: %+v %+v", r.Calls, r.Gaps)
			}
			got, err := formalSelectorRun(t, text, "Entry", "A", 100000, mode.mode)
			ee := issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
			if ee.Span.Source().Text() != text {
				t.Fatal("call origin")
			}
			lo, hi := ee.Span.Bounds()
			if lo != strings.Index(text, call) || hi-lo != len(call) {
				t.Fatalf("call refusal origin: %v", ee.Span)
			}
		}
	}
	// Ordinary source graphs stop at static invocation diagnosis; no new
	// recursive execution support or manufactured checked edge is needed.
	graphs := []struct{ text, entry, call string }{
		{strings.Replace(caller, "RateRow(text)", "Middle(text)", 1) + "Public Function Middle(ByVal text As String) As Long\nMiddle = RateRow(text)\nEnd Function\n" + strings.TrimPrefix(base, "Option Explicit\n"), "Entry", "RateRow(text)"},
		{strings.Replace(base, "Select Case row", "Dim part As Long\npart = RateRow(row)\nSelect Case row", 1), "RateRow", "RateRow(row)"},
		{strings.Replace(base, "Select Case row", "Dim part As Long\npart = Peer(row)\nSelect Case row", 1) + "Private Function Peer(ByVal text As String) As Long\nPeer = RateRow(text)\nEnd Function\n", "RateRow", "RateRow(text)"},
	}
	for _, g := range graphs {
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, g.text)
			if !slices.ContainsFunc(r.Gaps, func(d diagnostic.Diagnostic) bool {
				lo, hi := d.Span.Bounds()
				return d.Code == entryOnlyCallCode && d.Reason == diagnostic.Unsupported && d.Span.Source().Text() == g.text && lo == strings.Index(g.text, g.call) && hi-lo == len(g.call)
			}) || len(r.Violations) != 0 {
				t.Fatalf("edge diagnosis: %+v %+v", r.Gaps, r.Violations)
			}
			programs, entry, err := prepareCallableModule(r.ir, g.entry)
			if err == nil || len(programs) != 0 || entry != 0 {
				t.Fatal("unsupported graph reached preparation")
			}
		}
	}
	local := strings.Replace(base, "Select Case row", "Dim mark As String\nmark = Trim$(row)\nSelect Case mark", 1)
	for _, visibility := range []string{"Public", "Private"} {
		text := caller + strings.Replace(strings.TrimPrefix(local, "Option Explicit\n"), "Public Function", visibility+" Function", 1)
		for _, mode := range issue72Modes {
			got, err := formalSelectorRun(t, text, "Entry", " A ", 100000, mode.mode)
			if err != nil || got.Value.Long != 3 {
				t.Fatalf("existing %s local call: %+v %v", visibility, got, err)
			}
		}
	}
}

func TestFormalSelectorBothBranchesAndOverflow(t *testing.T) {
	base := formalSelectorText(t)
	for _, branch := range []string{"RateRow = 3", "RateRow = 7"} {
		text := strings.Replace(base, branch, "RateRow = unknownValue", 1)
		for _, mode := range issue72Modes {
			for _, row := range []string{"A", "a"} {
				got, err := formalSelectorRun(t, text, "RateRow", row, 100000, mode.mode)
				issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
			}
		}
	}
	text := strings.Replace(base, "Select Case row", "Dim big As Long\nbig = 32767\nSelect Case row", 1)
	text = strings.Replace(text, "RateRow = 7", "RateRow = big * big * big", 1)
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if !r.ir.coverage.complete() {
			t.Fatal("overflow branch must be statically prepared")
		}
		programs, entry, err := prepareCallableModule(r.ir, "RateRow")
		if err != nil || len(programs[entry].Code[1].Else) != 1 {
			t.Fatalf("both branches: %v", err)
		}
		got, err := formalSelectorRun(t, text, "RateRow", "A", 100000, mode.mode)
		if err != nil || got.Value.Long != 3 {
			t.Fatalf("unselected overflow executed: %+v %v", got, err)
		}
		got, err = formalSelectorRun(t, text, "RateRow", "a", 100000, mode.mode)
		ee := issue70Failure(t, got, err, vm.ErrorClassGuestRuntime, ExecutionOverflow, 6)
		issue70Site(t, ee.Span, text, "*", strings.LastIndex(text, "*"))
	}
}

func TestFormalSelectorUTF16BudgetAndCancellation(t *testing.T) {
	text := strings.Replace(formalSelectorText(t), "Case \"A\"", "Case \"😀AB\"", 1)
	for _, mode := range issue72Modes {
		for _, row := range []string{"😀AB", "😀AX"} {
			got, err := formalSelectorRun(t, text, "RateRow", row, 18, mode.mode)
			want := int32(3)
			if row == "😀AX" {
				want = 7
			}
			if err != nil || got.Instructions != 18 || got.Value.Long != want {
				t.Fatalf("UTF16 units/selected branch: %+v %v", got, err)
			}
			store := "RateRow = 3"
			if row == "😀AX" {
				store = "RateRow = 7"
			}
			for _, tc := range []struct {
				budget uint64
				token  string
				start  int
			}{
				{4, text[69 : strings.Index(text, "End Select")+len("End Select")], 69}, {5, "row", 81}, {6, "\"😀AB\"", 90}, {10, "\"😀AB\"", 90}, {11, "Case \"😀AB\"", 85}, {12, "Case \"😀AB\"", 85}, {15, "Case \"😀AB\"", 85},
				{16, store, strings.Index(text, store)}, {17, store[len("RateRow = "):], strings.Index(text, store) + len("RateRow = ")},
			} {
				got, err = formalSelectorRun(t, text, "RateRow", row, tc.budget, mode.mode)
				ee := issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget, 0)
				issue70Site(t, ee.Span, text, tc.token, tc.start)
				ctx, cancel := context.WithCancel(t.Context())
				hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: int(tc.budget) + 3}
				got, err = ExecuteFunction(hook, issue72Input(text), "RateRow", issue72Args(row), 100000, mode.mode)
				cancel()
				ee = issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
				if !errors.Is(err, context.Canceled) {
					t.Fatal("lost cancellation cause")
				}
				issue70Site(t, ee.Span, text, tc.token, tc.start)
				t.Logf("mode=%s row=%s budget=%d cancel-check=%d original=%v", mode.name, row, tc.budget, tc.budget+3, ee.Span)
			}
			got, err = formalSelectorRun(t, text, "RateRow", row, 3, mode.mode)
			ee := issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget, 0)
			if ee.Span.HasLocation() {
				t.Fatal("input conversion acquired Case origin")
			}
		}
	}
	copyText := strings.Replace(formalSelectorText(t), "Select Case row", "Dim note As String\nSelect Case row", 1)
	copyText = strings.Replace(copyText, "RateRow = 3", "note = \"日😀\"\nRateRow = 3", 1)
	for _, mode := range issue72Modes {
		got, err := formalSelectorRun(t, copyText, "RateRow", "A", 17, mode.mode)
		if err != nil || got.Instructions != 17 || got.Value.Long != 3 {
			t.Fatalf("String branch copy: %+v %v", got, err)
		}
		for _, budget := range []uint64{12, 13, 14} {
			got, err := formalSelectorRun(t, copyText, "RateRow", "A", budget, mode.mode)
			ee := issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget, 0)
			issue70Site(t, ee.Span, copyText, "note = \"日😀\"", strings.Index(copyText, "note ="))
			ctx, cancel := context.WithCancel(t.Context())
			hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: int(budget) + 3}
			got, err = ExecuteFunction(hook, issue72Input(copyText), "RateRow", issue72Args("A"), 100000, mode.mode)
			cancel()
			ee = issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
			if !errors.Is(err, context.Canceled) {
				t.Fatal("lost copy cancellation cause")
			}
			issue70Site(t, ee.Span, copyText, "note = \"日😀\"", strings.Index(copyText, "note ="))
		}
	}
}

func TestFormalSelectorPreparedInputCopy(t *testing.T) {
	text := strings.Replace(formalSelectorText(t), "Case \"A\"", "Case \"😀AB\"", 1)
	r := issue72Checked(t, Check, text)
	programs, entry, err := prepareCallableModule(r.ir, "RateRow")
	if err != nil {
		t.Fatal(err)
	}
	argument := vm.Value{Kind: vm.ValueKindString, String: []uint16{0xd83d, 0xde00, 'A', 'B'}}
	got, err := vm.ExecuteFunctionValue(t.Context(), programs, entry, argument, 3, 128)
	ee, ok := errors.AsType[*ExecutionError](err)
	if !ok || ee.Code != ExecutionBudget || ee.Class() != vm.ErrorClassResourceLimit || ee.Span.HasLocation() || got.Used != 0 {
		t.Fatalf("prepared input copy: %+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: 4}
	got, err = vm.ExecuteFunctionValue(hook, programs, entry, argument, 100000, 128)
	cancel()
	ee, ok = errors.AsType[*ExecutionError](err)
	if !ok || ee.Code != ExecutionCancelled || ee.Class() != vm.ErrorClassCancellation || !errors.Is(err, context.Canceled) || ee.Span.HasLocation() || got.Used != 0 {
		t.Fatalf("prepared copy cancellation: %+v %v", got, err)
	}
}

func TestFormalSelectorProfilesRemainUnassessed(t *testing.T) {
	for _, inspect := range []func(*Project) (StaticProfileInspection, error){CheckStaticProfile, CheckLongFunctionFeaturesProfile} {
		got, err := inspect(profileProject(t, formalSelectorText(t), true))
		if err != nil || got.Verdict() != "indeterminate" {
			t.Fatalf("profile: %+v %v", got, err)
		}
		lowering, runtime := LongFunctionExecutionSupport(got)
		if lowering != "not_assessed" || runtime != "not_assessed" {
			t.Fatalf("profile expansion: %s %s", lowering, runtime)
		}
	}
}
