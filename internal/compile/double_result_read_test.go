package compile

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const netBalanceSource = `Option Explicit
Public Function NetBalance(ByVal amount As Double, ByVal rate As Double) As Double
    NetBalance = amount * rate
    NetBalance = amount - NetBalance
End Function
`

func TestNetBalanceDoubleResultRead(t *testing.T) {
	renamed := strings.NewReplacer("    NetBalance =", "    Let Balance =", "amount - NetBalance", "amount - ((bAlAnCe))",
		"Public Function NetBalance", "Public Function Balance", "\n", "\r\n").Replace(netBalanceSource)
	for _, tc := range []struct {
		name, entry, text string
		ticks             uint64
		bits              uint64
	}{
		{"fixed", "NetBalance", netBalanceSource, 12, 0x401f800000000000},
		{"local", "NetBalance", strings.Replace(netBalanceSource, "    NetBalance = amount * rate", "    Dim fee As Double\n    fee = rate\n    NetBalance = amount * fee", 1), 14, 0x401f800000000000},
		{"renamed-case-group-let-crlf", "BALANCE", renamed, 12, 0x401f800000000000},
		{"two-occurrences", "NetBalance", strings.Replace(netBalanceSource, "End Function", "    NetBalance = NetBalance + NetBalance\nEnd Function", 1), 18, 0x402f800000000000},
		{"overwritten-store", "NetBalance", strings.Replace(netBalanceSource, "    NetBalance = amount -", "    NetBalance = rate\n    NetBalance = amount -", 1), 14, 0x4021c00000000000},
		{"integer-promotion", "NetBalance", strings.Replace(netBalanceSource, "amount * rate", "amount * (2 + 3)", 1), 16, 0xc042000000000000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), doubleInput(tc.text), tc.entry, doubleArguments(9, .125), tc.ticks, ExecutionCheckRuntime)
			if err != nil || got.Instructions != tc.ticks || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != tc.bits {
				t.Fatalf("result=%+v error=%v", got, err)
			}
		})
	}
}

func TestNetBalanceDoubleResultLimits(t *testing.T) {
	input := doubleInput(netBalanceSource)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name       string
		ctx        context.Context
		budget     uint64
		code       ExecutionErrorCode
		start, end int
	}{
		{"multiply", t.Context(), 5, ExecutionBudget, 123, 124},
		{"second-store", t.Context(), 6, ExecutionBudget, 134, 166},
		{"result-load", t.Context(), 9, ExecutionBudget, 156, 166},
		{"subtract", t.Context(), 11, ExecutionBudget, 154, 155},
		{"zero", t.Context(), 0, ExecutionInvalidInput, 0, 0},
		{"pre-cancel", cancelled, 12, ExecutionCancelled, 103, 129},
		{"cancel-after-store", &accountCancelAtTick{Context: t.Context(), remaining: 7}, 6, ExecutionCancelled, 134, 166},
		{"cancel-at-subtract", &accountCancelAtTick{Context: t.Context(), remaining: 12}, 11, ExecutionCancelled, 154, 155},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(tc.ctx, input, "NetBalance", doubleArguments(9, .125), tc.budget, ExecutionCheckRuntime)
			failure := requireMixedRouteFailure(t, got, err, tc.code)
			if start, end := failure.Span.Bounds(); start != tc.start || end != tc.end {
				t.Fatalf("span=[%d,%d), want [%d,%d)", start, end, tc.start, tc.end)
			}
		})
	}
	for _, tc := range []struct {
		rate float64
		site int
	}{{2, 123}, {-1, 154}} {
		got, err := ExecuteFunction(t.Context(), input, "NetBalance", doubleArguments(math.MaxFloat64, tc.rate), 12, ExecutionCheckRuntime)
		failure, ok := errors.AsType[*ExecutionError](err)
		if !ok || failure.Code != ExecutionOverflow || got != (ExecutionResult{}) {
			t.Fatalf("rate=%g result=%+v error=%v", tc.rate, got, err)
		}
		number, guest := failure.Number()
		start, end := failure.Span.Bounds()
		if !guest || number != 6 || start != tc.site || end != tc.site+1 {
			t.Fatalf("rate=%g span=[%d,%d) guest=%t number=%d", tc.rate, start, end, guest, number)
		}
	}
	for _, args := range [][]ExecutionArgument{
		doubleArguments(9, math.Inf(1)),
		{{Kind: ExecutionArgumentLong, Long: 9}, {Kind: ExecutionArgumentDouble, Double: .125}},
	} {
		got, err := ExecuteFunction(t.Context(), input, "NetBalance", args, 12, ExecutionCheckRuntime)
		requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
	}
}

func TestNetBalanceDoubleResultBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"first-read", "amount * rate", "amount * NetBalance"},
		{"bare", "amount - NetBalance", "NetBalance"},
		{"group-only", "amount - NetBalance", "((NetBalance))"},
		{"call", "amount - NetBalance", "amount - NetBalance(amount, rate)"},
		{"index", "amount - NetBalance", "amount - NetBalance(1)"},
		{"qualified", "amount - NetBalance", "amount - Module1.NetBalance"},
		{"round-in-earlier-store", "amount * rate", "Round(amount * rate, 2)"},
		{"round-in-read", "amount - NetBalance", "amount - Round(NetBalance, 2)"},
		{"branch", "    NetBalance = amount - NetBalance", "    If amount > rate Then\n        NetBalance = amount - NetBalance\n    Else\n        NetBalance = rate\n    End If"},
		{"body-directive", "    NetBalance = amount * rate", "#If True Then\n    NetBalance = amount * rate\n#End If"},
		{"module-directive", "Option Explicit", "#If True Then\nOption Explicit\n#End If"},
		{"parameter-store", "    NetBalance = amount * rate", "    amount = amount * rate"},
		{"integer-store", "amount * rate", "2 + 3"},
		{"variant", "ByVal amount As Double", "ByVal amount As Variant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(netBalanceSource, tc.old, tc.replacement, 1)
			got, err := ExecuteFunction(t.Context(), doubleInput(text), "NetBalance", doubleArguments(9, .125), 30, ExecutionCheckRuntime)
			requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
		})
	}
	ambiguous := strings.Replace(netBalanceSource, "ByVal rate As Double", "ByVal AMOUNT As Double", 1)
	got, err := ExecuteFunction(t.Context(), doubleInput(ambiguous), "NetBalance", doubleArguments(9, .125), 30, ExecutionCheckRuntime)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
	input := doubleInput(netBalanceSource)
	local, err := Check(input)
	if err != nil {
		t.Fatal(err)
	}
	project, err := NewProjectWithReferenceNames("Balance", []ModuleInput{
		{Name: "BalanceFixture", Text: netBalanceSource, AttributesKnownEmpty: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	multi, err := CheckProject(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, checked := range []Result{local, multi.Modules[0].Result} {
		if checked.moduleNames.complete || len(checked.moduleNames.procedures["netbalance"]) != 0 ||
			len(checked.ValueAssignments) != 0 || len(checked.Gaps) == 0 {
			t.Fatalf("static checking admitted Double result read: gaps=%+v facts=%+v", checked.Gaps, checked.ValueAssignments)
		}
	}
	got, err = ExecuteFunction(t.Context(), input, "NetBalance", doubleArguments(9, .125), 12, ExecutionCheckBasic)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
}

func checkNetBalance(t *testing.T) (Result, *boundModule, *boundProcedure) {
	t.Helper()
	r, err := checkRuntime(doubleInput(netBalanceSource))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ValueAssignments) != 2 ||
		len(r.ir.procedures) != 1 || len(r.ir.procedures[0].operations) != 2 {
		t.Fatalf("facts=%d gaps=%+v Bound=%+v error=%v", len(r.ValueAssignments), r.Gaps, r.ir, err)
	}
	return r, r.ir, &r.ir.procedures[0]
}

func TestNetBalanceDoubleResultLowering(t *testing.T) {
	r, m, proc := checkNetBalance(t)
	locations, err := procedureLocations(m, proc)
	if err != nil || len(locations) != 3 {
		t.Fatalf("locations=%v error=%v", locations, err)
	}
	programs, id, err := prepareCallableModule(m, "NetBalance")
	if err != nil {
		t.Fatal(err)
	}
	frame := programs[id]
	if len(frame.Parameters) != 2 || len(frame.Slots) != 3 ||
		frame.Parameters[0] != locations[proc.parameters[0]] || frame.Parameters[1] != locations[proc.parameters[1]] ||
		frame.Parameters[0] == frame.Parameters[1] || frame.Parameters[0] == frame.Result ||
		frame.Parameters[1] == frame.Result || frame.Result != locations[proc.result] {
		t.Fatalf("invalid Double result frame: %+v", frame)
	}
	if len(frame.Code) != 2 {
		t.Fatalf("code=%+v", frame.Code)
	}
	for i, store := range frame.Code {
		if store.Op != vm.AssignDouble || store.Location != frame.Result || len(store.Value) != 5 ||
			proc.operations[i].assignment.association != &r.ValueAssignments[i] {
			t.Fatalf("store %d: %+v", i, store)
		}
		rightSlot, operator := frame.Parameters[1], vm.Multiply
		if i == 1 {
			rightSlot, operator = frame.Result, vm.Subtract
			if start, end := store.Value[2].Span.Bounds(); start != 156 || end != 166 {
				t.Fatalf("read span=[%d,%d)", start, end)
			}
		}
		if a, b := store.Value[0], store.Value[2]; a.Op != vm.LoadDouble || a.Location != frame.Parameters[0] ||
			b.Op != vm.LoadDouble || b.Location != rightSlot || store.Value[1].Op != vm.Convert ||
			store.Value[3].Op != vm.Convert || store.Value[4].Op != operator {
			t.Fatalf("operands %d: %+v", i, store.Value)
		}
	}
}

func TestNetBalanceDoubleResultPreparation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*boundModule, *boundProcedure, *boundAssignment)
	}{
		{"wrong-owner", func(m *boundModule, p *boundProcedure, _ *boundAssignment) {
			s := m.symbols[p.result]
			s.owner = p.parameters[0]
			m.symbols[p.result] = s
		}},
		{"different-type", func(m *boundModule, p *boundProcedure, _ *boundAssignment) {
			s := m.symbols[p.result]
			s.typ.Text = "Long"
			m.symbols[p.result] = s
		}},
		{"wrong-role", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) { p.result.role = boundLocalRole }},
		{"parameter-order", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.parameters[0], p.parameters[1] = p.parameters[1], p.parameters[0]
		}},
		{"wrong-load-slot", func(_ *boundModule, p *boundProcedure, a *boundAssignment) {
			a.value.binary.right.declaration = p.parameters[0]
		}},
		{"wrong-store-slot", func(_ *boundModule, p *boundProcedure, a *boundAssignment) {
			a.target.id = p.parameters[0]
		}},
		{"operand-order", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.left, a.value.binary.right = a.value.binary.right, a.value.binary.left
		}},
		{"conversion", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.rightConversion.from = "Integer"
		}},
		{"association-copy", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.association = new(*a.association) }},
		{"first-association", func(_ *boundModule, p *boundProcedure, a *boundAssignment) {
			a.association = p.operations[0].assignment.association
		}},
		{"source-snapshot", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			m.original.module.Source, _ = source.NewSnapshot(netBalanceSource)
		}},
		{"occurrence-reuse", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.right.site = a.value.binary.left.site
		}},
		{"same-edit-source-checked-bound", func(m *boundModule, p *boundProcedure, a *boundAssignment) {
			pair := &m.original.module.Items[1].Body[1].Arithmetic
			(*pair).Right = (*pair).Left
			m.original.checks.sourceModule.Items[1].Body[1].Arithmetic = *pair
			a.association.expression.right = a.association.expression.left
			m.original.checks.ValueAssignments[1].expression.right = a.association.expression.left
			a.value.binary.right = a.value.binary.left
		}},
		{"wrong-store-order", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.operations[0], p.operations[1] = p.operations[1], p.operations[0]
		}},
		{"missing-store", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) { p.operations = p.operations[1:] }},
		{"extra-store", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.operations = append(p.operations, p.operations[1])
		}},
		{"unrelated-branch-payload", func(_ *boundModule, p *boundProcedure, a *boundAssignment) {
			p.operations[0].branch = &boundIf{condition: a.value.binary.right}
		}},
		{"wrong-leaf-shape", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.right.group = new(a.value.binary.left)
		}},
		{"missing-live-inventory", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) { m.original.doubleResultAssignments = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, m, p := checkNetBalance(t)
			tc.mutate(m, p, p.operations[1].assignment)
			requireDoublePreparationRejection(t, m, "NetBalance")
			locations, err := procedureLocations(m, p)
			failure, ok := errors.AsType[*ExecutionError](err)
			if !ok || failure.Code != ExecutionUnsupported || locations != nil {
				t.Fatalf("standalone locations=%v error=%v", locations, err)
			}
		})
	}
}

func TestNetBalanceDoubleResultPreassembly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Result, *syntax.Module, map[boundID]boundSymbol)
	}{
		{"missing-pin", func(r *Result, _ *syntax.Module, _ map[boundID]boundSymbol) {
			r.doubleEntrySnapshot = source.Snapshot{}
		}},
		{"different-checked-snapshot", func(r *Result, _ *syntax.Module, _ map[boundID]boundSymbol) {
			r.sourceModule.Source, _ = source.NewSnapshot(netBalanceSource)
		}},
		{"synchronized-source-edit", func(r *Result, m *syntax.Module, _ map[boundID]boundSymbol) {
			stmt := &m.Items[1].Body[1]
			stmt.Arithmetic.Right = stmt.Arithmetic.Left
			r.ValueAssignments[1].expression.right = r.ValueAssignments[1].expression.left
		}},
		{"reordered-facts", func(r *Result, _ *syntax.Module, _ map[boundID]boundSymbol) {
			r.ValueAssignments[0], r.ValueAssignments[1] = r.ValueAssignments[1], r.ValueAssignments[0]
		}},
		{"extra-fact", func(r *Result, _ *syntax.Module, _ map[boundID]boundSymbol) {
			r.ValueAssignments = append(r.ValueAssignments, r.ValueAssignments[1])
		}},
		{"wrong-result-symbol", func(_ *Result, m *syntax.Module, symbols map[boundID]boundSymbol) {
			delete(symbols, boundID{m.Items[1].Name.Span, boundResultRole})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _, _ := checkNetBalance(t)
			raw := r.sourceModule
			symbols := boundSymbols(raw)
			tc.mutate(&r, &raw, symbols)
			for _, b := range []*boundModule{
				buildBoundModule(raw, &r, symbols),
				assembleBoundModule(raw, &r, symbols, nil),
			} {
				if b.coverage.complete() || len(b.procedures) != 0 {
					t.Fatal("invalid input produced usable Bound")
				}
			}
		})
	}
}
