package compile

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestAccountKeyRuntimeStringExpressions(t *testing.T) {
	text := readSubstringFixture(t, "account-key")
	implicit := strings.TrimPrefix(text, "Option Explicit\n")
	const sourceRHS = "\"acct:\" & LCase$(Trim$(raw))"
	local := strings.ReplaceAll(text, "AccountKey", "NormalizeID")
	local = strings.Replace(local, "    NormalizeID =", "    Dim key As String\n    Let key = Trim$(raw)\n    Let NormalizeID =", 1)
	local = strings.Replace(local, "LCase$(Trim$(raw))", "LCase$(key)", 1)
	grouped := strings.Replace(text, sourceRHS, "( ( \"acct:\" & LCase$ ( ( Trim$(raw) ) ) ) )", 1)
	grouped = strings.ReplaceAll(grouped, "\n", "\r\n")
	for _, c := range []struct {
		name, source, entry, input, want string
		ticks                            uint64
	}{
		{"original", text, "AccountKey", "  AbC-07  ", "acct:abc-07", 94},
		{"implicit", implicit, "AccountKey", "  AbC-07  ", "acct:abc-07", 94},
		{"mixed name", strings.Replace(text, "LCase$", "lCaSe$", 1), "AccountKey", "  AbC-07  ", "acct:abc-07", 94},
		{"renamed and local Let", local, "NormalizeID", "  AbC-07  ", "acct:abc-07", 102},
		{"CRLF and groups", grouped, "AccountKey", "  AbC-07  ", "acct:abc-07", 94},
		{"empty", text, "AccountKey", "", "acct:", 36},
		{"spaces", text, "AccountKey", "   ", "acct:", 42},
		{"A", text, "AccountKey", "A", "acct:a", 45},
		{"Z9", text, "AccountKey", "Z9", "acct:z9", 54},
		{"A-09", text, "AccountKey", "A-09", "acct:a-09", 70},
		{"ASCII boundaries", text, "AccountKey", "@AZ[az09", "acct:@az[az09", 102},
		{"direct result", strings.Replace(text, sourceRHS, "LCase$(raw)", 1), "AccountKey", "Ab", "ab", 15},
		{"two sites", strings.Replace(text, sourceRHS, "LCase$(raw) & LCase$(raw)", 1), "AccountKey", "Ab", "abab", 32},
		{"input remains unchanged", strings.Replace(text, sourceRHS, "LCase$(raw) & raw", 1), "AccountKey", "Ab", "abAb", 29},
		{"mixed case directions", strings.Replace(text, sourceRHS, "LCase$(raw) & UCase$(raw)", 1), "AccountKey", "Ab", "abAB", 32},
		{"non-ASCII outside case operand", strings.Replace(text, sourceRHS, "LCase$(raw) & \"東\"", 1), "AccountKey", "Ab", "ab東", 27},
		{"inner UCase grants selection", strings.Replace(text, sourceRHS, "LCase$(UCase$(Right$(raw, 1)))", 1), "AccountKey", "Ab", "b", 16},
		{"lowercase prefix", strings.Replace(text, "LCase$(Trim$(raw))", "LCase$(Left$(raw, 1))", 1), "AccountKey", "Ab", "acct:a", 47},
		{"lowercase suffix", strings.Replace(text, "LCase$(Trim$(raw))", "LCase$(Right$(raw, 1))", 1), "AccountKey", "Ab", "acct:b", 47},
		{"uppercase after lowercase suffix", strings.Replace(text, "LCase$(Trim$(raw))", "UCase$(LCase$(Right$(raw, 1)))", 1), "AccountKey", "Ab", "acct:B", 49},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(c.source), c.entry, c.input, c.ticks)
			if err != nil || got.Value.Type != "String" || got.Value.String != c.want || got.Instructions != c.ticks {
				t.Fatalf("result=%+v, error=%v; want String %q at %d ticks", got, err, c.want, c.ticks)
			}
		})
	}
}

func TestAccountKeyBudgetAndNonASCII(t *testing.T) {
	text := readSubstringFixture(t, "account-key")
	for _, c := range []struct {
		name, input string
		budget      uint64
		code        ExecutionErrorCode
		start, end  int
	}{
		{"invalid budget", "  AbC-07  ", 0, ExecutionInvalidInput, -1, -1},
		{"before lowercase instruction", "  AbC-07  ", 31, ExecutionBudget, 101, 119},
		{"before lowercase scan", "  AbC-07  ", 32, ExecutionBudget, 101, 119},
		{"last lowercase unit", "  AbC-07  ", 37, ExecutionBudget, 101, 119},
		{"after lowercase scan", "  AbC-07  ", 38, ExecutionBudget, 99, 100},
		{"concat preflight", "  AbC-07  ", 49, ExecutionBudget, 99, 100},
		{"store", "  AbC-07  ", 50, ExecutionBudget, 78, 119},
		{"after store", "  AbC-07  ", 61, ExecutionBudget, 91, 119},
		{"output one short", "  AbC-07  ", 93, ExecutionBudget, 91, 119},
		{"single-unit budget", "東", 13, ExecutionBudget, 101, 119},
		{"single-unit unsupported", "東", 14, ExecutionUnsupported, 101, 119},
		{"later-unit budget", "  A東  ", 25, ExecutionBudget, 101, 119},
		{"later-unit unsupported", "  A東  ", 26, ExecutionUnsupported, 101, 119},
		{"surrogate budget", "😀", 16, ExecutionBudget, 101, 119},
		{"surrogate unsupported", "😀", 17, ExecutionUnsupported, 101, 119},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), "AccountKey", c.input, c.budget)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != c.code || got.Instructions != 0 || got.Value.Type != "" {
				t.Fatalf("result=%+v, error=%v; want empty %s failure", got, err, c.code)
			}
			if _, guest := failure.Number(); guest {
				t.Fatalf("unexpected guest error: %v", failure)
			}
			if c.start < 0 {
				if failure.Span.HasLocation() {
					t.Fatalf("unexpected location: %v", failure.Span)
				}
			} else {
				lo, hi := failure.Span.Bounds()
				if lo != c.start || hi != c.end || failure.Span.Source().Text() != text {
					t.Fatalf("range [%d,%d), want [%d,%d) in original snapshot", lo, hi, c.start, c.end)
				}
			}
		})
	}
}

type accountCancelAtTick struct {
	context.Context
	remaining int
}

func (c *accountCancelAtTick) Err() error {
	c.remaining--
	if c.remaining <= 0 {
		return context.Canceled
	}
	return nil
}

func TestAccountKeyCancellationWinsAtUnsupportedUnit(t *testing.T) {
	text := readSubstringFixture(t, "account-key")
	for _, tc := range []struct {
		input string
		tick  uint64
	}{
		{"東", 14}, {"  A東  ", 26}, {"😀", 17},
	} {
		t.Run(tc.input, func(t *testing.T) {
			for _, budget := range []uint64{tc.tick - 1, tc.tick} {
				// Input conversion makes two cancellation checks before the VM
				// checks once per tick, including the first unsupported unit.
				ctx := &accountCancelAtTick{Context: t.Context(), remaining: int(tc.tick) + 2}
				got, err := ExecuteStringRuntimeFunction(ctx, declaredStringInput(text), "AccountKey", tc.input, budget)
				failure, ok := errors.AsType[*ExecutionError](err)
				if !ok || failure.Code != ExecutionCancelled || got != (ExecutionResult{}) {
					t.Fatalf("budget=%d result=%+v error=%v, want cancelled without payload", budget, got, err)
				}
				lo, hi := failure.Span.Bounds()
				if lo != 101 || hi != 119 || failure.Span.Source().Text() != text {
					t.Fatalf("cancellation span=[%d,%d), want [101,119)", lo, hi)
				}
				if _, guest := failure.Number(); guest {
					t.Fatal("unexpected guest number")
				}
			}
		})
	}
}

func TestAccountKeyDeclaredSelectionOutsideCase(t *testing.T) {
	text := readSubstringFixture(t, "account-key")
	for _, tc := range []struct {
		rhs, want string
		ticks     uint64
		resultEnd int
	}{
		{"LCase$(raw) & Right$(raw, 1)", "acct:abb", 67, 129},
		{"LCase$(raw) & UCase$(Left$(raw, 1)) & Right$(raw, 1)", "acct:abAb", 88, 153},
		{"LCase$(raw) & Right$(Trim$(raw), 1)", "", 0, 0},
		{"LCase$(raw) & UCase$(Left$(raw, 1)) & Right$((raw), 1)", "", 0, 0},
	} {
		t.Run(tc.rhs, func(t *testing.T) {
			src := strings.Replace(text, "LCase$(Trim$(raw))", tc.rhs, 1)
			if tc.ticks == 0 {
				got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(src), "AccountKey", "Ab", 100)
				requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
				return
			}
			requireRouteBudgetEdges(t, src, "AccountKey", "Ab", tc.want, tc.ticks, 91, tc.resultEnd)
		})
	}
}

func TestAccountKeyLoweringUsesOriginalIntrinsicSpan(t *testing.T) {
	text := readSubstringFixture(t, "account-key")
	checked := checkRegionCodeForReview(t, text)
	program, _, _, err := prepareLongFunction(checked.ir, "AccountKey")
	if err != nil || len(program) != 1 || program[0].Op != vm.AssignString {
		t.Fatalf("program=%+v error=%v", program, err)
	}
	want := []vm.Op{vm.PushString, vm.LoadString, vm.CallIntrinsic, vm.CallIntrinsic, vm.ConcatString}
	instructions := program[0].Value
	if len(instructions) != len(want) {
		t.Fatalf("instructions=%+v", instructions)
	}
	for i, op := range want {
		if instructions[i].Op != op {
			t.Fatalf("instruction %d = %+v, want %v", i, instructions[i], op)
		}
	}
	src := checked.sourceModule.Source
	trim, _ := src.Span(108, 118)
	lower, _ := src.Span(101, 119)
	if instructions[2].Intrinsic != intrinsic.TrimString || instructions[2].Span != trim ||
		instructions[3].Intrinsic != intrinsic.LCaseString || instructions[3].Span != lower {
		t.Fatalf("intrinsics=%+v %+v", instructions[2], instructions[3])
	}
}

func requireAccountKeyPrepareRejection(t *testing.T, m *boundModule) {
	t.Helper()
	_, _, callable := prepareCallableModule(m, "AccountKey")
	_, _, _, direct := prepareLongFunction(m, "AccountKey")
	for _, err := range []error{callable, direct} {
		failure, ok := errors.AsType[*ExecutionError](err)
		if !ok || failure.Code != ExecutionUnsupported {
			t.Fatalf("expected unsupported at both preparation entries, got callable=%v, direct=%v", callable, direct)
		}
	}
}

func TestAccountKeyRejectsChangedSourceEvidence(t *testing.T) {
	text := strings.Replace(readSubstringFixture(t, "account-key"), "Trim$(raw)", "(raw & raw)", 1)
	for _, c := range []struct {
		name   string
		change func(*syntax.Module)
	}{
		{"lost inventory", func(m *syntax.Module) { m.TokenInventoryComplete = false }},
		{"lost procedure", func(m *syntax.Module) { m.Items = m.Items[:1] }},
		{"same bytes foreign snapshot", func(m *syntax.Module) { m.Source, _ = source.NewSnapshot(m.Source.Text()) }},
		{"partial Group", func(m *syntax.Module) {
			g := m.Items[1].Body[0].Arithmetic.Right.Call.Arguments[0].Group
			lo, hi := g.Site.Span.Bounds()
			g.Site.Span, _ = m.Source.Span(lo+1, hi)
			g.Site.Text = g.Site.Text[1:]
		}},
		{"exchanged identical tokens", func(m *syntax.Module) {
			g := m.Items[1].Body[0].Arithmetic.Right.Call.Arguments[0].Group.Left
			g.Left, g.Right = g.Right, g.Left
		}},
		{"partial binary actual", func(m *syntax.Module) {
			g := m.Items[1].Body[0].Arithmetic.Right.Call.Arguments[0].Group.Left
			lo, hi := g.Right.Site.Span.Bounds()
			g.Right.Site.Span, _ = m.Source.Span(lo, hi-1)
			g.Right.Site.Text = m.Source.Text()[lo : hi-1]
		}},
		{"wrong operator", func(m *syntax.Module) {
			rhs := m.Items[1].Body[0].Arithmetic
			rhs.Operator.Text = "+"
		}},
		{"surplus call payload", func(m *syntax.Module) {
			rhs := m.Items[1].Body[0].Arithmetic
			rhs.Right.Left = rhs.Left
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			checked := checkRegionCodeForReview(t, text)
			raw := checked.sourceModule
			c.change(&raw)
			checked.declaredString = nil
			requireSubstringAssemblyRejection(t, raw, &checked)
			checked = checkRegionCodeForReview(t, text)
			m := checked.ir
			c.change(&m.original.module)
			m.original.checks.declaredString, m.declaredString = nil, boundID{}
			requireAccountKeyPrepareRejection(t, m)
		})
	}
}

func TestAccountKeyRejectsChangedCheckedAndBoundEvidence(t *testing.T) {
	text := strings.Replace(readSubstringFixture(t, "account-key"), "Trim$(raw)", "raw) & LCase$(raw", 1)
	for _, c := range []struct {
		name   string
		change func(*Result, *checkedExpression)
	}{
		{"unchecked mode", func(r *Result, _ *checkedExpression) { r.runtimeVariantSlice = false }},
		{"missing catalog", func(r *Result, _ *checkedExpression) { r.moduleNames.complete = false; r.declaredString = nil }},
		{"missing markers with complete catalog", func(r *Result, _ *checkedExpression) { r.declaredString = nil }},
		{"wrong intrinsic ID", func(_ *Result, e *checkedExpression) { e.left.right.intrinsic = intrinsic.UCaseString }},
		{"same name other occurrence", func(_ *Result, e *checkedExpression) { e.right.arguments[0].site = e.left.right.arguments[0].site }},
		{"extra checked payload", func(_ *Result, e *checkedExpression) { e.right.right = e.left }},
	} {
		t.Run(c.name, func(t *testing.T) {
			checked := checkRegionCodeForReview(t, text)
			c.change(&checked, checked.ValueAssignments[0].expression)
			requireSubstringAssemblyRejection(t, checked.sourceModule, &checked)
			checked = checkRegionCodeForReview(t, text)
			r := &checked.ir.original.checks
			a := checked.ir.procedures[0].operations[0].assignment
			c.change(r, a.association.expression)
			if r.declaredString == nil {
				checked.ir.declaredString = boundID{}
			}
			requireAccountKeyPrepareRejection(t, checked.ir)
		})
	}
	for _, c := range []struct {
		name   string
		change func(*boundModule, *boundProcedure, *boundAssignment)
	}{
		{"slot", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) { p.parameters[0] = p.result }},
		{"target role", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.target.id.role = boundLocalRole }},
		{"owner", func(m *boundModule, p *boundProcedure, _ *boundAssignment) {
			id := p.parameters[0]
			symbol := m.symbols[id]
			symbol.owner = boundID{}
			m.symbols[id] = symbol
		}},
		{"type", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.value.binary.right.typ = "Long" }},
		{"Let conversion", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.conversion.from = "Variant" }},
		{"wrong intrinsic ID", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.right.intrinsic = intrinsic.UCaseString
		}},
		{"extra Bound payload", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.right.group = &a.value.binary.left
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := checkRegionCodeForReview(t, text)
			p := &r.ir.procedures[0]
			c.change(r.ir, p, p.operations[0].assignment)
			requireAccountKeyPrepareRejection(t, r.ir)
		})
	}
}

func TestAccountKeyRejectsChangedSymbolsBeforeBuildingBound(t *testing.T) {
	text := readSubstringFixture(t, "account-key")
	for _, tc := range []struct {
		name   string
		change func(*boundSymbol)
	}{
		{"owner", func(s *boundSymbol) { s.owner = boundID{} }},
		{"role", func(s *boundSymbol) { s.id.role = boundResultRole }},
		{"type", func(s *boundSymbol) { s.typ.Text = "Long" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkRegionCodeForReview(t, text)
			symbols := boundSymbols(r.sourceModule)
			id := r.ir.procedures[0].parameters[0]
			symbol := symbols[id]
			tc.change(&symbol)
			symbols[id] = symbol
			m := buildBoundModule(r.sourceModule, &r, symbols)
			if m.coverage.complete() || m.original != nil {
				t.Fatal("changed declared String symbol survived the pre-assembly check")
			}
		})
	}
}
