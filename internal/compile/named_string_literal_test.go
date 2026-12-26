package compile

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func namedLiteralText(call, prefix string) string {
	return strings.Replace(mixedNamedFixture, "RowGap = "+mixedNamedCall, prefix+"RowGap = "+call, 1)
}

func TestNamedStringLiteralValues(t *testing.T) {
	for _, literal := range []struct {
		text  string
		width int32
	}{{`"A"`, 1}, {`""`, 0}, {`"A""B"`, 3}, {`"猫😀"`, 3}} {
		for _, reverse := range []bool{false, true} {
			call := "GapFor(ToKeN:=" + literal.text + ", QuOtA:=n)"
			if reverse {
				call = "GapFor(QuOtA:=n, ToKeN:=" + literal.text + ")"
			}
			for _, local := range []bool{false, true} {
				text := namedLiteralText(call, "")
				if local {
					text = strings.Replace(text, "RowGap = "+call, "Dim answer As Long\nanswer = "+call+"\nRowGap = answer", 1)
				}
				for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
					got, err := mixedNamedRun(t.Context(), text, "unused", 9, 100000, mode)
					if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: 9 - literal.width}) {
						t.Fatalf("%s reverse=%v local=%v: %+v %v", literal.text, reverse, local, got, err)
					}
				}
			}
		}
	}
	text := namedLiteralText(`GapFor(quota:=n, token:="A")`, "")
	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		got, err := mixedNamedRun(t.Context(), text, "", 0, 100000, mode)
		if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: -1}) {
			t.Fatalf("zero: %+v %v", got, err)
		}
		got, err = mixedNamedRun(t.Context(), text, "", -2147483648, 100000, mode)
		ee := issue70Failure(t, got, err, vm.ErrorClassGuestRuntime, ExecutionOverflow, 6)
		issue70Site(t, ee.Span, text, "-", strings.LastIndex(text, "-"))
	}
}

func TestNamedStringLiteralIndependentOriginsAndStructure(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		call := `GapFor(token:="猫😀", quota:=n)`
		order := []uint32{0, 1}
		if reverse {
			call = `GapFor(quota:=n, token:="猫😀")`
			order = []uint32{1, 0}
		}
		text := namedLiteralText(call, "")
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, text)
			m := r.ir
			if !m.coverage.complete() || len(m.original.module.NamedStringCandidates) != 1 {
				t.Fatalf("coverage %+v %+v", r.Gaps, r.Violations)
			}
			proc := &m.procedures[0]
			proof := proc.mixedNamed[0]
			origin := proof.origin
			original := m.original.module.Items[1].Body[0].Expression
			if original.ArgumentsKnown || len(original.Arguments) != 0 || !origin.literalFamily || origin.candidate.Count != 2 || origin.bodyIndex != 0 || proof.index != 0 {
				t.Fatalf("normalization or ordinal: %+v %+v", original, origin)
			}
			if &m.original.module.NamedStringCandidates[0] == &m.original.checks.moduleNames.literalCandidates[0] {
				t.Fatal("candidate metadata aliases checked copy")
			}
			for i, a := range origin.actuals {
				if !a.validOrigin() || a.value.Span.Source() != m.source {
					t.Fatalf("origin %+v", a)
				}
				if order[i] == 0 {
					if a.kind != syntax.StringExpression || a.decl != (longLocalDeclaration{}) || len(a.decoded) != 6 || r.Calls[0].Arguments[i].Declaration != (syntax.Atom{}) {
						t.Fatalf("literal fabricated a declaration %+v", a)
					}
				} else if a.kind != syntax.NameExpression || a.decl.id != proc.parameters[1] || a.decl.id.role != boundParameterRole || a.decl.id == origin.formals[1].id {
					t.Fatalf("independent Long name %+v", a)
				}
			}
			retained := &m.original.checks.Calls[0]
			assignment := origin.assignmentCall(proc.operations[0].assignment.association)
			if retained == proof.listed || retained == assignment || proof.listed == assignment ||
				!reflect.DeepEqual(retained, assignment) || &retained.Arguments[0] == &assignment.Arguments[0] || &retained.associations[0] == &assignment.associations[0] {
				t.Fatal("independent call facts lost")
			}
			other := issue72Checked(t, mode.check, text)
			if other.ir.source == m.source || other.ir.procedures[0].id == proc.id || other.ir.original.module.NamedStringCandidates[0] == origin.candidate {
				t.Fatal("snapshots merged")
			}
			programs, entry, err := prepareCallableModule(m, "RowGap")
			if err != nil {
				t.Fatal(err)
			}
			if len(programs[entry].Code) != 1 {
				t.Fatal("unexpected extra store")
			}
			store := programs[entry].Code[0]
			if store.Op != vm.AssignLong || len(store.Value) != 1 || store.Value[0].Op != vm.CallFunction {
				t.Fatalf("one store/call %+v", store)
			}
			c := store.Value[0]
			if !slices.Equal(c.ArgumentParameters, order) || len(c.Arguments) != 2 {
				t.Fatal("mapping lost")
			}
			for i, p := range c.Arguments {
				if order[i] == 0 {
					if len(p) != 1 || p[0].Op != vm.PushString || p[0].Span != origin.actuals[i].value.Span || len(p[0].String) != 3 {
						t.Fatalf("literal evaluation %+v", p)
					}
				} else if len(p) != 2 || p[0].Op != vm.LoadLong || p[1].Op != vm.Convert {
					t.Fatalf("Long identity %+v", p)
				}
			}
			callee := programs[c.CallTarget]
			if len(callee.Parameters) != 2 || callee.ByRef[0] || callee.ByRef[1] || callee.Parameters[0] == callee.Result || callee.Slots[callee.Parameters[0]].Kind != vm.ValueKindString || callee.Slots[callee.Parameters[1]].Kind != vm.ValueKindLong {
				t.Fatalf("frame %+v", callee)
			}
			t.Logf("mode=%s order=%v sourceIndex=%d operationIndex=%d candidate=%+v prepared=%+v", mode.name, order, origin.bodyIndex, proof.index, origin.candidate, store)
		}
	}
}

func TestNamedStringLiteralD1Diagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, call, prefix          string
		code                        diagnostic.Code
		primary, previous           string
		primaryLabel, previousLabel bool
	}{
		{"short", `GapFor(token:="A")`, "", "compile.argument-count", `GapFor(token:="A")`, "GapFor(ByVal", false, true},
		{"extra", `GapFor("A", n, n)`, "", "compile.argument-count", `GapFor("A", n, n)`, "GapFor(ByVal", false, true},
		{"order", `GapFor(token:="A", n)`, "", "compile.argument-order", "n)", `GapFor(token:="A", n)`, true, false},
		{"name", `GapFor(bogus:="A", quota:=n)`, "", "compile.argument-name", "bogus:=", "GapFor(ByVal", true, true},
		{"duplicate", `GapFor(token:="A", TOKEN:=row)`, "", "compile.argument-duplicate", "TOKEN:=", "token:=", true, true},
		{"boolean-name", `GapFor(token:="A", bogus:=flag)`, "Dim flag As Boolean\nflag = True\n", "compile.argument-name", "bogus:=", "GapFor(ByVal", true, true},
		{"third-name", `GapFor(token:="A", quota:=n, extra:=n)`, "", "compile.argument-name", "extra:=", "GapFor(ByVal", true, true},
		{"third-duplicate", `GapFor(token:="A", quota:=n, QUOTA:=n)`, "", "compile.argument-duplicate", "QUOTA:=", "quota:=", true, true},
		{"order-before-name", `GapFor(token:="A", n, bogus:=n)`, "", "compile.argument-order", "n, bogus", `GapFor(token:="A", n, bogus:=n)`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := namedLiteralText(tc.call, tc.prefix)
			for _, mode := range issue72Modes {
				r := issue72Checked(t, mode.check, text)
				if len(r.Violations) != 1 || r.Violations[0].Code != tc.code || r.Calls[0].argumentsAssociated || r.Calls[0].ArgumentsChecked {
					t.Fatalf("D1 %+v %+v", r.Violations, r.Calls)
				}
				v := r.Violations[0]
				primaryLen, previousLen := len(tc.primary), len(tc.previous)
				if tc.primaryLabel {
					primaryLen = len(strings.Split(tc.primary, ":=")[0])
					if strings.HasPrefix(tc.primary, "n)") || strings.HasPrefix(tc.primary, "n,") {
						primaryLen = 1
					}
				}
				if tc.previousLabel {
					previousLen = len(strings.Split(tc.previous, ":=")[0])
					if tc.previous == "GapFor(ByVal" {
						previousLen = 6
					}
				}
				lo, hi := v.Span.Bounds()
				pl, ph := v.Previous.Bounds()
				if lo != strings.Index(text, tc.primary) || hi-lo != primaryLen || pl != strings.Index(text, tc.previous) || ph-pl != previousLen {
					t.Fatalf("sites %+v", v)
				}
				got, err := mixedNamedRun(t.Context(), text, "ABC", 9, 100000, mode.mode)
				issue70Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput, 0)
				t.Logf("mode=%s code=%s primary=[%d,%d) Previous=[%d,%d)", mode.name, v.Code, lo, hi, pl, ph)
			}
		})
	}
}

func TestNamedStringLiteralGapsAndRetainedBoundaries(t *testing.T) {
	for _, tc := range []struct {
		call, prefix string
		associated   bool
	}{
		{`GapFor(token:="A", quota:=flag)`, "Dim flag As Boolean\nflag = True\n", true},
		{`GapFor(quota:="A", token:=n)`, "", true},
		{`GapFor(token:="A", bogus:=missing)`, "", false},
		{`GapFor("A", quota:=n)`, "", true},
		{`GapFor(token:=("A"), quota:=n)`, "", false},
		{`GapFor(token:="A" & "", quota:=n)`, "", false},
		{`GapFor(token:="A", quota:=1)`, "", false},
		{`GapFor(token:="A", quota:=n, extra:=n, more:=n)`, "", false},
	} {
		text := namedLiteralText(tc.call, tc.prefix)
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, text)
			if len(r.Violations) != 0 || len(r.Gaps) == 0 || r.Calls[0].argumentsAssociated != tc.associated || r.Calls[0].ArgumentsChecked {
				t.Fatalf("%s: %+v %+v %+v", tc.call, r.Violations, r.Gaps, r.Calls)
			}
		}
	}
	for _, call := range []string{`GapFor("A", n)`, `GapFor(row, quota:=n)`, `GapFor(quota:=n, token:=row)`} {
		got, err := mixedNamedRun(t.Context(), namedLiteralText(call, ""), "A", 9, 100000, ExecutionCheckRuntime)
		if err != nil || got.Value.Long != 8 {
			t.Fatalf("retained %s %+v %v", call, got, err)
		}
	}
	base := namedLiteralText(`GapFor(token:="A", quota:=n)`, "")
	for name, text := range map[string]string{
		"public":        strings.Replace(base, "Private Function GapFor", "Public Function GapFor", 1),
		"later-name":    strings.Replace(base, "End Function", "Dim N As Long\nEnd Function", 1),
		"later-array":   strings.Replace(base, "End Function", "Dim N() As Long\nEnd Function", 1),
		"callee-shadow": strings.Replace(base, "RowGap =", "Dim GapFor As Long\nRowGap =", 1),
		"child":         strings.Replace(base, `RowGap = GapFor(token:="A", quota:=n)`, `If n > 0 Then`+"\n"+`RowGap = GapFor(token:="A", quota:=n)`+"\nEnd If", 1),
		"expression":    strings.Replace(base, `GapFor(token:="A", quota:=n)`, `GapFor(token:="A", quota:=n) + 1`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := mixedNamedRun(t.Context(), text, "", 9, 100000, ExecutionCheckRuntime)
			if err == nil || got != (ExecutionResult{}) {
				t.Fatalf("boundary %+v %v", got, err)
			}
		})
	}
}

func TestNamedStringLiteralRepeatedByVal(t *testing.T) {
	text := namedLiteralText(`GapFor(quota:=n, token:="A")`, "")
	text = strings.Replace(text, `RowGap = GapFor(quota:=n, token:="A")`, "Dim first As Long\nDim second As Long\n"+`first = GapFor(quota:=n, token:="A")`+"\n"+`second = GapFor(token:="A", quota:=n)`+"\nRowGap = first + second + n", 1)
	// Capture the original frame values before mutating both ByVal formals.
	text = strings.Replace(text, "GapFor = quota - Len(token)", "GapFor = quota - Len(token)\ntoken = \"changed\"\nquota = 1", 1)
	for _, mode := range issue72Modes {
		got, err := mixedNamedRun(t.Context(), text, "", 9, 100000, mode.mode)
		if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: 25}) {
			t.Fatalf("independent calls/caller %+v %v", got, err)
		}
		r := issue72Checked(t, mode.check, text)
		if len(r.ir.procedures[0].mixedNamed) != 2 {
			t.Fatal("two edges did not retain independent proofs")
		}
	}
}

func TestNamedStringLiteralBudgetCancellationDepth(t *testing.T) {
	text := namedLiteralText(`GapFor(quota:=n, token:="猫😀")`, "")
	for _, mode := range issue72Modes {
		// Empty entry String costs zero. Assign1/call1, PushString1+3,
		// Long load/Convert2, helper ByVal String3, then body/load/Convert/
		// String load/Len/Convert/sub7. Total18 includes both operator conversions.
		got, err := mixedNamedRun(t.Context(), text, "", 9, 18, mode.mode)
		if err != nil || got.Value.Long != 6 || got.Instructions != 18 {
			t.Fatalf("candidate charge %+v %v", got, err)
		}
		for _, tc := range []struct {
			budget uint64
			token  string
			last   bool
		}{
			{1, `GapFor(quota:=n, token:="猫😀")`, false},
			{2, `"猫😀"`, false}, {3, `"猫😀"`, false}, {4, `"猫😀"`, false}, {5, `"猫😀"`, false},
			{6, "n)", false}, {7, "n)", false},
			{8, `GapFor(quota:=n, token:="猫😀")`, false}, {9, `GapFor(quota:=n, token:="猫😀")`, false}, {10, `GapFor(quota:=n, token:="猫😀")`, false},
			{11, "GapFor = quota - Len(token)", false}, {12, "quota", true}, {13, "-", true}, {14, "token", true}, {15, "Len(token)", false}, {16, "-", true}, {17, "-", true},
		} {
			// Long name occurs before the literal in this source-order call.
			want := tc.token
			start := strings.Index(text, want)
			if tc.budget == 6 || tc.budget == 7 {
				want = "n"
				start = strings.Index(text, "quota:=n") + len("quota:=")
			}
			if tc.last {
				start = strings.LastIndex(text, want)
			}
			got, err = mixedNamedRun(t.Context(), text, "", 9, tc.budget, mode.mode)
			ee := issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget, 0)
			issue70Site(t, ee.Span, text, want, start)
			ctx, cancel := context.WithCancel(t.Context())
			// Empty entry String has one preflight context check, unlike the
			// nonempty controls' two; each subsequent tick checks once.
			hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: int(tc.budget) + 2}
			got, err = mixedNamedRun(hook, text, "", 9, 100000, mode.mode)
			cancel()
			ee = issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
			if !errors.Is(err, context.Canceled) {
				t.Fatal("lost cancellation cause")
			}
			issue70Site(t, ee.Span, text, want, start)
			t.Logf("mode=%s budget=%d cancel=%d site=%v", mode.name, tc.budget, tc.budget+2, ee.Span)
		}
		r := issue72Checked(t, mode.check, text)
		programs, entry, err := prepareCallableModule(r.ir, "RowGap")
		if err != nil {
			t.Fatal(err)
		}
		_, err = vm.ExecuteFunctionValues(t.Context(), programs, entry, []vm.Value{{Kind: vm.ValueKindString}, {Kind: vm.ValueKindLong, Number: 9}}, 100000, 1)
		ee, ok := errors.AsType[*ExecutionError](err)
		if !ok || ee.Code != ExecutionCallDepthLimit || ee.Class() != vm.ErrorClassResourceLimit {
			t.Fatalf("depth %v", err)
		}
		issue70Site(t, ee.Span, text, `GapFor(quota:=n, token:="猫😀")`, strings.Index(text, `GapFor(quota:=n, token:="猫😀")`))
	}
}
