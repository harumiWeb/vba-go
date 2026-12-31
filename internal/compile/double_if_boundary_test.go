package compile

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestCappedFeeSourceVariants(t *testing.T) {
	text := cappedFeeFixture(t)
	swap := strings.NewReplacer("CappedFee = rate", "CappedFee = amount", "CappedFee = amount", "CappedFee = rate")
	for _, tc := range []struct {
		name, entry, text string
		bits              uint64
	}{
		{"reverse", "CappedFee", strings.Replace(text, "amount > rate", "rate > amount", 1), 0x4022000000000000},
		{"swap", "CappedFee", swap.Replace(text), 0x4022000000000000},
		{"rename-case", "NET", strings.NewReplacer(
			"Public Function CappedFee(ByVal amount As Double, ByVal rate As Double)", "Public Function Net(ByVal leftValue As Double, ByVal rightValue As Double)",
			"If amount > rate Then", "iF LEFTVALUE > RIGHTVALUE tHeN",
			"CappedFee = rate", "Let nEt = RIGHTVALUE", "CappedFee = amount", "NET = LeftValue",
			"Else", "eLsE", "End If", "eNd iF", "\n", "\r\n").Replace(text), 0x3fc0000000000000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), doubleInput(tc.text), tc.entry, doubleArguments(9, 0.125), 8, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != tc.bits || got.Instructions != 8 {
				t.Fatalf("result=%+v error=%v", got, err)
			}
		})
	}
}

func TestCappedFeeRejectsOutsideProfile(t *testing.T) {
	text := cappedFeeFixture(t)
	for _, tc := range []struct{ name, old, replacement string }{
		{"equal", ">", "="}, {"not-equal", ">", "<>"}, {"less", ">", "<"},
		{"less-equal", ">", "<="}, {"greater-equal", ">", ">="},
		{"chained", "amount > rate", "amount > rate > amount"},
		{"same-formal", "amount > rate", "amount > AMOUNT"},
		{"bare-double", "amount > rate", "amount"},
		{"grouped-root", "amount > rate", "(amount > rate)"},
		{"grouped-leaf", "amount > rate", "(amount) > rate"},
		{"not", "amount > rate", "Not amount > rate"},
		{"and", "amount > rate", "amount > rate And True"},
		{"or", "amount > rate", "amount > rate Or False"},
		{"arith-condition", "amount > rate", "amount + 1 > rate"},
		{"call-condition", "amount > rate", "Abs(amount) > rate"},
		{"literal-condition", "amount > rate", "amount > 1"},
		{"null", "amount > rate", "amount > Null"},
		{"long", "rate As Double", "rate As Long"},
		{"string", "rate As Double", "rate As String"},
		{"single", "rate As Double", "rate As Single"},
		{"variant", "rate As Double", "rate As Variant"},
		{"wrong-result", ") As Double", ") As Long"},
		{"array", "rate As Double", "rate() As Double"},
		{"byref", "ByVal rate", "ByRef rate"},
		{"optional", "ByVal rate As Double", "Optional ByVal rate As Double = 0"},
		{"implicit-public", "Public Function", "Function"},
		{"private", "Public Function", "Private Function"},
		{"no-option", "Option Explicit\n", ""},
		{"locals", "    If", "    Dim local As Double\n    If"},
		{"other-proc", "End Function", "End Function\nPrivate Sub Other()\nEnd Sub"},
		{"missing-else", "    Else\n        CappedFee = amount\n", ""},
		{"empty-then", "        CappedFee = rate\n", ""},
		{"empty-else", "        CappedFee = amount\n", ""},
		{"extra-stmt", "        CappedFee = rate\n", "        CappedFee = rate\n        CappedFee = amount\n"},
		{"elseif", "    Else", "    ElseIf rate > amount Then"},
		{"nested", "        CappedFee = rate", "        If rate > amount Then\n            CappedFee = rate\n        End If"},
		{"single-line", "Then\n        CappedFee = rate\n    Else\n        CappedFee = amount\n    End If", "Then CappedFee = rate Else CappedFee = amount"},
		{"loop", "        CappedFee = rate", "        Do While True\n            CappedFee = rate\n        Loop"},
		{"label", "    Else\n", "    Else\n    Other:\n"},
		{"before", "    If", "    CappedFee = amount\n    If"},
		{"after", "    End If", "    End If\n    CappedFee = rate"},
		{"branch-directive", "        CappedFee = rate\n", "#If True Then\n        CappedFee = rate\n#End If\n"},
		{"module-directive", "End Function", "End Function\n#If False Then\nPrivate Sub Other()\nEnd Sub\n#End If"},
		{"recovery", "    End If", "    End"},
		{"then-product", "CappedFee = rate", "CappedFee = rate * rate"},
		{"else-product", "CappedFee = amount", "CappedFee = amount * amount"},
		{"unknown-rhs", "CappedFee = amount", "CappedFee = absent"},
		{"wrong-rhs-type", "CappedFee = amount", "CappedFee = 1"},
		{"wrong-store", "CappedFee = amount", "rate = amount"},
		{"rhs-call", "CappedFee = amount", "CappedFee = Abs(amount)"},
		{"result-read", "CappedFee = amount", "CappedFee = CappedFee"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modified := strings.Replace(text, tc.old, tc.replacement, 1)
			if modified == text {
				t.Fatal("mutation failed")
			}
			for _, args := range [][]ExecutionArgument{doubleArguments(9, 0.125), doubleArguments(0.125, 9)} {
				ctx := &accountCancelAtTick{Context: t.Context(), remaining: 1}
				got, err := ExecuteFunction(ctx, doubleInput(modified), "CappedFee", args, 100, ExecutionCheckRuntime)
				failure, ok := errors.AsType[*ExecutionError](err)
				if !ok || got != (ExecutionResult{}) ||
					(failure.Code != ExecutionUnsupported && failure.Code != ExecutionInvalidInput) || ctx.remaining != 1 {
					t.Fatalf("result=%+v error=%v cancellation probes=%d", got, err, 1-ctx.remaining)
				}
				if _, guest := failure.Number(); guest {
					t.Fatalf("unexpected guest error: %v", err)
				}
				t.Logf("code=%s class=%s site=%v", failure.Code, failure.Class(), failure.Span)
			}
		})
	}
}

func TestCappedFeeBudgetAndInputOrder(t *testing.T) {
	text := cappedFeeFixture(t)
	for _, tc := range []struct {
		name  string
		args  []ExecutionArgument
		sites [3][2]int
	}{
		{"then", doubleArguments(9, 0.125), [3][2]int{{112, 113}, {132, 148}, {144, 148}}},
		{"else", doubleArguments(0.125, 9), [3][2]int{{112, 113}, {166, 184}, {178, 184}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, want := range tc.sites {
				budget := uint64(5 + i)
				for _, cancel := range []bool{false, true} {
					ctx, code := t.Context(), ExecutionBudget
					if cancel {
						ctx, code = &accountCancelAtTick{Context: ctx, remaining: int(budget + 1)}, ExecutionCancelled
					}
					got, err := ExecuteFunction(ctx, doubleInput(text), "CappedFee", tc.args, budget, ExecutionCheckRuntime)
					failure := requireMixedRouteFailure(t, got, err, code)
					if lo, hi := failure.Span.Bounds(); [2]int{lo, hi} != want {
						t.Fatalf("budget=%d cancel=%t span=[%d,%d) want=%v", budget, cancel, lo, hi, want)
					}
					t.Logf("budget=%d class=%s span=%v instructions=%d", budget, failure.Class(), want, got.Instructions)
				}
			}
			got, err := ExecuteFunction(t.Context(), doubleInput(text), "CappedFee", tc.args, 8, ExecutionCheckRuntime)
			if err != nil || got.Instructions != 8 {
				t.Fatalf("budget 8: result=%+v error=%v", got, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err := ExecuteFunction(ctx, doubleInput(text), "CappedFee", doubleArguments(9, 0.125), 8, ExecutionCheckRuntime)
	failure := requireMixedRouteFailure(t, got, err, ExecutionCancelled)
	if lo, hi := failure.Span.Bounds(); lo != 102 || hi != 195 {
		t.Fatalf("pre-cancel span=[%d,%d)", lo, hi)
	}
	got, err = ExecuteFunction(t.Context(), doubleInput(text), "CappedFee", doubleArguments(9, 0.125), 0, ExecutionCheckRuntime)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		for _, args := range [][]ExecutionArgument{doubleArguments(bad, 0.125), doubleArguments(9, bad)} {
			for _, src := range []string{text, strings.Replace(text, "amount > rate", "amount < rate", 1)} {
				got, err := ExecuteFunction(t.Context(), doubleInput(src), "CappedFee", args, 8, ExecutionCheckRuntime)
				requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
			}
		}
	}
	got, err = ExecuteFunction(t.Context(), doubleInput(text), "CappedFee",
		[]ExecutionArgument{{Kind: ExecutionArgumentDouble, Double: 9}, {Kind: ExecutionArgumentString, String: "x"}}, 8, ExecutionCheckRuntime)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
}

func TestCappedFeePreassemblyMutations(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Result, *syntax.Item, *syntax.Item)
	}{
		{"missing-profile-site", func(r *Result, _, _ *syntax.Item) { r.doubleIfSite = source.Span{} }},
		{"checked-cycle", func(r *Result, _, _ *syntax.Item) { r.conditions[0].value.left = &r.conditions[0].value }},
		{"checked-surplus-child", func(r *Result, _, _ *syntax.Item) { r.conditions[0].value.left.operand = r.conditions[0].value.right }},
		{"checked-condition-duplicate", func(r *Result, _, _ *syntax.Item) { r.conditions = append(r.conditions, r.conditions[0]) }},
		{"checked-condition-missing", func(r *Result, _, _ *syntax.Item) { r.conditions = nil }},
		{"checked-fact-swapped", func(r *Result, _, _ *syntax.Item) {
			r.ValueAssignments[0], r.ValueAssignments[1] = r.ValueAssignments[1], r.ValueAssignments[0]
		}},
		{"checked-fact-duplicate", func(r *Result, _, _ *syntax.Item) {
			r.ValueAssignments = append(r.ValueAssignments, r.ValueAssignments[0])
		}},
		{"checked-fact-missing", func(r *Result, _, _ *syntax.Item) { r.ValueAssignments = r.ValueAssignments[:1] }},
		{"surplus-call", func(r *Result, _, _ *syntax.Item) { r.Calls = []Call{{}} }},
		{"raw-cycle", func(_ *Result, _, item *syntax.Item) { item.Condition.Left = item.Condition }},
		{"related-condition-order", func(r *Result, _, item *syntax.Item) {
			item.Condition.Left, item.Condition.Right = item.Condition.Right, item.Condition.Left
			c := &r.conditions[0].value
			c.left, c.right = c.right, c.left
		}},
		{"raw-formal-order", func(_ *Result, p, _ *syntax.Item) {
			p.Parameters[0], p.Parameters[1] = p.Parameters[1], p.Parameters[0]
		}},
		{"raw-arm-order", func(_ *Result, _, item *syntax.Item) { item.Body, item.Alternative = item.Alternative, item.Body }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedCappedFee(t)
			module := r.sourceModule
			proc := &module.Items[1]
			tc.edit(&r, proc, &proc.Body[0])
			for _, rebuilt := range []*boundModule{
				buildBoundModule(module, &r, r.ir.symbols),
				assembleBoundModule(module, &r, r.ir.symbols, nil),
			} {
				if rebuilt.coverage.complete() || len(rebuilt.procedures) != 0 {
					t.Fatal("invalid evidence produced a Bound procedure")
				}
			}
		})
	}
}

func TestCappedFeeStaticBoundary(t *testing.T) {
	input := doubleInput(cappedFeeFixture(t))
	local, err := Check(input)
	if err != nil {
		t.Fatal(err)
	}
	project, err := NewProjectWithReferenceNames("Capped", []ModuleInput{
		{Name: "Fees", Text: input.Text, AttributesKnownEmpty: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	multi, err := CheckProject(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []Result{local, multi.Modules[0].Result} {
		if r.moduleNames.complete || len(r.moduleNames.procedures["cappedfee"]) != 0 ||
			len(r.conditions) != 0 || len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("static acceptance of runtime profile: %+v", r)
		}
	}
	got, err := ExecuteFunction(t.Context(), input, "CappedFee", doubleArguments(9, 0.125), 8, ExecutionCheckBasic)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
}

func TestCappedFeePreparationMutations(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*boundModule, *boundProcedure, *boundIf)
	}{
		{"lost-source-witness", func(m *boundModule, _ *boundProcedure, _ *boundIf) { m.original = nil }},
		{"lost-admission-site", func(m *boundModule, _ *boundProcedure, _ *boundIf) { m.doubleIfSite = source.Span{} }},
		{"foreign-snapshot", func(m *boundModule, _ *boundProcedure, _ *boundIf) { m.source, _ = source.NewSnapshot(m.source.Text()) }},
		{"formal-slot-order", func(_ *boundModule, p *boundProcedure, _ *boundIf) {
			p.parameters[0], p.parameters[1] = p.parameters[1], p.parameters[0]
		}},
		{"owner", func(m *boundModule, p *boundProcedure, _ *boundIf) {
			s := m.symbols[p.parameters[0]]
			s.owner = p.result
			m.symbols[p.parameters[0]] = s
		}},
		{"result-role", func(_ *boundModule, p *boundProcedure, b *boundIf) { b.then[0].assignment.target.id = p.parameters[0] }},
		{"extra-storage", func(m *boundModule, p *boundProcedure, _ *boundIf) {
			m.symbols[boundID{p.span, boundLocalRole}] = boundSymbol{}
		}},
		{"wrong-input-type", func(m *boundModule, p *boundProcedure, _ *boundIf) {
			s := m.symbols[p.parameters[1]]
			s.typ.Text = "Long"
			m.symbols[p.parameters[1]] = s
		}},
		{"condition-type", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.contextType = "Double" }},
		{"condition-conversion", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.conversion = nil }},
		{"operand-conversion", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.condition.binary.leftConversion.from = "Long" }},
		{"assignment-conversion", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.then[0].assignment.conversion = letConversion{} }},
		{"operator", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.condition.binary.operator.Text = "<" }},
		{"bound-value-cycle", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.condition.binary.right.group = &b.condition }},
		{"bound-arm-cycle", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.then[0].branch = b }},
		{"extra-bound-operation", func(_ *boundModule, p *boundProcedure, _ *boundIf) {
			p.operations = append(p.operations, p.operations[0])
		}},
		{"missing-arm-operation", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.otherwise = nil }},
		{"foreign-association", func(_ *boundModule, _ *boundProcedure, b *boundIf) {
			b.then[0].assignment.association = b.otherwise[0].assignment.association
		}},
		{"arm-order", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.then, b.otherwise = b.otherwise, b.then }},
		{"arm-rhs-occurrence", func(_ *boundModule, _ *boundProcedure, b *boundIf) {
			b.then[0].assignment.value.site = b.condition.binary.right.site
		}},
		{"closing-boundary", func(_ *boundModule, _ *boundProcedure, b *boundIf) { b.endSite = b.elseSite }},
		{"raw-overlap", func(m *boundModule, _ *boundProcedure, _ *boundIf) {
			item := &m.original.module.Items[1].Body[0]
			item.Body[0].Span = item.Span
		}},
		{"checked-conversion", func(m *boundModule, _ *boundProcedure, _ *boundIf) {
			m.original.checks.conditions[0].conversion.to = "Double"
		}},
		{"related-condition-exchange", func(m *boundModule, _ *boundProcedure, b *boundIf) {
			raw := m.original.module.Items[1].Body[0].Condition
			raw.Left, raw.Right = raw.Right, raw.Left
			fact := &m.original.checks.conditions[0].value
			fact.left, fact.right = fact.right, fact.left
			b.condition.binary.left, b.condition.binary.right = b.condition.binary.right, b.condition.binary.left
		}},
		{"related-arm-exchange", func(m *boundModule, _ *boundProcedure, b *boundIf) {
			raw := &m.original.module.Items[1].Body[0]
			raw.Body, raw.Alternative = raw.Alternative, raw.Body
			facts := m.original.checks.ValueAssignments
			facts[0], facts[1] = facts[1], facts[0]
			b.then, b.otherwise = b.otherwise, b.then
		}},
		{"live-fact-cycle", func(_ *boundModule, _ *boundProcedure, b *boundIf) {
			fact := b.then[0].assignment.association.expression
			fact.left = fact
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedCappedFee(t)
			p := &r.ir.procedures[0]
			tc.edit(r.ir, p, p.operations[0].branch)
			callable, entry, err := prepareCallableModule(r.ir, "CappedFee")
			failure, ok := errors.AsType[*ExecutionError](err)
			if callable != nil || entry != 0 || !ok || failure.Code != ExecutionUnsupported {
				t.Fatalf("callable preparation: entry=%d error=%v", entry, err)
			}
			program, proc, slots, err := prepareFunctionWithTargets(r.ir, "CappedFee", nil, false)
			failure, ok = errors.AsType[*ExecutionError](err)
			if program != nil || proc != nil || slots != nil || !ok || failure.Code != ExecutionUnsupported {
				t.Fatalf("direct preparation: error=%v", err)
			}
		})
	}
}
