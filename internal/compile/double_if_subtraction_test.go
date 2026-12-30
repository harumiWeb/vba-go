package compile

import (
	"context"
	"errors"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const reconcileGapEntry = "ReconcileGap"

func reconcileGapSource(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/reconcile-gap.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func checkedReconcileGap(t *testing.T) Result {
	t.Helper()
	r, err := checkRuntime(doubleInput(reconcileGapSource(t)))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() {
		t.Fatalf("check: error=%v gaps=%+v violations=%+v", err, r.Gaps, r.Violations)
	}
	return r
}

func TestReconcileGapValuesAndSelection(t *testing.T) {
	text := reconcileGapSource(t)
	for _, tc := range []struct {
		name              string
		left, right, want uint64
		then              bool
	}{
		{"forward", 0x4060000000000000, 0x405e000000000000, 0x4020000000000000, true},
		{"reverse", 0x405e000000000000, 0x4060000000000000, 0x4020000000000000, false},
		{"equal", 0x405e000000000000, 0x405e000000000000, 0, false},
		{"negative", 0xc010000000000000, 0xc024000000000000, 0x4018000000000000, true},
		{"adjacent", 0x3ff0000000000001, 0x3ff0000000000000, 0x3cb0000000000000, true},
		{"subnormal", 1, 0, 1, true},
		{"plus-minus-zero", 0, 0x8000000000000000, 0x8000000000000000, false},
		{"minus-plus-zero", 0x8000000000000000, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := doubleArguments(math.Float64frombits(tc.left), math.Float64frombits(tc.right))
			got, err := ExecuteFunction(t.Context(), doubleInput(text), reconcileGapEntry, args, 12, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != tc.want || got.Instructions != 12 {
				t.Fatalf("result=%+v bits=%016x error=%v", got, math.Float64bits(got.Value.Double), err)
			}
			got, err = ExecuteFunction(t.Context(), doubleInput(text), reconcileGapEntry, args, 6, ExecutionCheckRuntime)
			stop := requireMixedRouteFailure(t, got, err, ExecutionBudget)
			want := [2]int{172, 197}
			if tc.then {
				want = [2]int{129, 154}
			}
			if lo, hi := stop.Span.Bounds(); [2]int{lo, hi} != want {
				t.Fatalf("selected assignment span=[%d,%d) want=%v", lo, hi, want)
			}
		})
	}
}

func TestReconcileGapIndependentArmOrder(t *testing.T) {
	text := strings.NewReplacer(
		"ReconcileGap", "Delta", "paid", "Credit", "due", "Debit",
		"If ", "iF ", "\n", "\r\n",
	).Replace(reconcileGapSource(t))
	text = strings.NewReplacer(
		"Delta = Credit - Debit", "Let dElTa = cReDiT - DeBIt",
		"Delta = Debit - Credit", "DELTA = CREDIT - debit",
	).Replace(text)
	for _, tc := range []struct{ a, b, want float64 }{{128, 120, 8}, {120, 128, -8}} {
		got, err := ExecuteFunction(t.Context(), doubleInput(text), "DELTA", doubleArguments(tc.a, tc.b), 12, ExecutionCheckRuntime)
		if err != nil || got.Value.Type != "Double" || got.Value.Double != tc.want || got.Instructions != 12 {
			t.Fatalf("args=(%g,%g) result=%+v error=%v", tc.a, tc.b, got, err)
		}
	}
}

func TestReconcileGapBudgetAndOverflow(t *testing.T) {
	input := doubleInput(reconcileGapSource(t))
	for _, tc := range []struct {
		name  string
		a, b  float64
		sites [7][2]int
	}{
		{"then", 128, 120, [7][2]int{{110, 111}, {129, 154}, {144, 148}, {149, 150}, {151, 154}, {149, 150}, {149, 150}}},
		{"else", 120, 128, [7][2]int{{110, 111}, {172, 197}, {187, 190}, {191, 192}, {193, 197}, {191, 192}, {191, 192}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, site := range tc.sites {
				n := uint64(i) + 5
				got, err := ExecuteFunction(t.Context(), input, reconcileGapEntry, doubleArguments(tc.a, tc.b), n, ExecutionCheckRuntime)
				stop := requireMixedRouteFailure(t, got, err, ExecutionBudget)
				if lo, hi := stop.Span.Bounds(); [2]int{lo, hi} != site {
					t.Fatalf("budget %d span=[%d,%d) want=%v", n, lo, hi, site)
				}
			}
			a, b := math.MaxFloat64, -math.MaxFloat64
			if tc.a < tc.b {
				a, b = b, a
			}
			args := doubleArguments(a, b)
			got, err := ExecuteFunction(t.Context(), input, reconcileGapEntry, args, 12, ExecutionCheckRuntime)
			stop, ok := errors.AsType[*ExecutionError](err)
			if !ok || stop.Code != ExecutionOverflow || got != (ExecutionResult{}) {
				t.Fatalf("overflow result=%+v error=%v", got, err)
			}
			if number, guest := stop.Number(); number != 6 || !guest {
				t.Fatalf("overflow number=%d guest=%t", number, guest)
			}
			want := tc.sites[6]
			if lo, hi := stop.Span.Bounds(); [2]int{lo, hi} != want {
				t.Fatalf("overflow span=[%d,%d) want=%v", lo, hi, want)
			}
			for _, code := range []ExecutionErrorCode{ExecutionBudget, ExecutionCancelled} {
				ctx := t.Context()
				if code == ExecutionCancelled {
					ctx = &accountCancelAtTick{Context: ctx, remaining: 12}
				}
				got, err = ExecuteFunction(ctx, input, reconcileGapEntry, args, 11, ExecutionCheckRuntime)
				stop = requireMixedRouteFailure(t, got, err, code)
				if lo, hi := stop.Span.Bounds(); [2]int{lo, hi} != want {
					t.Fatalf("%s span=[%d,%d) want=%v", code, lo, hi, want)
				}
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err := ExecuteFunction(ctx, input, reconcileGapEntry, doubleArguments(128, 120), 12, ExecutionCheckRuntime)
	stop := requireMixedRouteFailure(t, got, err, ExecutionCancelled)
	if lo, hi := stop.Span.Bounds(); lo != 102 || hi != 208 {
		t.Fatalf("pre-cancel span=[%d,%d)", lo, hi)
	}
}

func TestReconcileGapRejectsOtherArms(t *testing.T) {
	text := reconcileGapSource(t)
	for _, replacement := range []string{
		"paid", "paid - PAID", "paid + due", "paid * due", "paid - 1",
		"(paid - due)", "(paid) - due", "paid - due - paid", "Abs(paid) - due",
		"ReconcileGap - due", "absent - due", "Me.paid - due",
	} {
		t.Run(replacement, func(t *testing.T) {
			src := strings.Replace(text, "paid - due", replacement, 1)
			// An invalid Then arm must fail even when Else would be selected.
			got, err := ExecuteFunction(t.Context(), doubleInput(src), reconcileGapEntry, doubleArguments(120, 128), 12, ExecutionCheckRuntime)
			requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
		})
	}
}

func TestReconcileGapRejectsOtherBranchShapes(t *testing.T) {
	text := reconcileGapSource(t)
	for _, tc := range []struct{ name, old, replacement string }{
		{"mixed-else", "due - paid", "due"},
		{"result-else", "due - paid", "ReconcileGap - paid"},
		{"wrong-target", "ReconcileGap = due - paid", "due = due - paid"},
		{"extra-assignment", "    End If", "        ReconcileGap = paid - due\n    End If"},
		{"arithmetic-condition", "paid > due", "paid - due > paid"},
		{"missing-else", "    Else\n        ReconcileGap = due - paid\n", ""},
		{"elseif", "    Else\n", "    ElseIf due > paid Then\n"},
		{"nested", "        ReconcileGap = due - paid", "        If due > paid Then\n            ReconcileGap = due - paid\n        End If"},
		{"directive", "        ReconcileGap = due - paid\n", "#If True Then\n        ReconcileGap = due - paid\n#End If\n"},
		{"locals", "    If paid", "    Dim delta As Double\n    If paid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(text, tc.old, tc.replacement, 1)
			for _, args := range [][]ExecutionArgument{doubleArguments(128, 120), doubleArguments(120, 128)} {
				ctx := &accountCancelAtTick{Context: t.Context(), remaining: 1}
				got, err := ExecuteFunction(ctx, doubleInput(src), reconcileGapEntry, args, 12, ExecutionCheckRuntime)
				requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
				if ctx.remaining != 1 {
					t.Fatal("invalid branch reached guest execution")
				}
			}
		})
	}
}

func TestReconcileGapConstructionAndPreparation(t *testing.T) {
	for _, route := range []struct {
		name  string
		build func(syntax.Module, *Result, map[boundID]boundSymbol) *boundModule
	}{
		{"build", func(s syntax.Module, r *Result, b map[boundID]boundSymbol) *boundModule {
			return buildBoundModule(s, r, b)
		}},
		{"assemble", func(s syntax.Module, r *Result, b map[boundID]boundSymbol) *boundModule {
			return assembleBoundModule(s, r, b, nil)
		}},
	} {
		t.Run(route.name, func(t *testing.T) {
			r := checkedReconcileGap(t)
			m := route.build(r.sourceModule, &r, r.ir.symbols)
			if !m.coverage.complete() || len(m.procedures) != 1 || len(m.symbols) != 4 || len(r.conditions) != 1 || len(r.ValueAssignments) != 2 {
				t.Fatal("incomplete branch inventory")
			}
			p := &m.procedures[0]
			modules, entry, err := prepareCallableModule(m, reconcileGapEntry)
			if err != nil {
				t.Fatal(err)
			}
			callable := modules[entry]
			direct, owner, slots, err := prepareFunctionWithTargets(m, reconcileGapEntry, nil, false)
			if err != nil || owner != p || !reflect.DeepEqual(callable.Code, direct) {
				t.Fatalf("direct prepare: %v", err)
			}
			independent, err := procedureLocations(m, p)
			if err != nil || len(slots) != 3 || !reflect.DeepEqual(independent, slots) ||
				callable.Parameters[0] == callable.Parameters[1] || callable.Result == callable.Parameters[0] || callable.Result == callable.Parameters[1] {
				t.Fatalf("locations=%v independent=%v err=%v", slots, independent, err)
			}
			branch := callable.Code[0]
			boundBranch := p.operations[0].branch
			for i, arm := range [][]vm.Instruction{branch.Then, branch.Else} {
				assign := arm[0]
				rhs := assign.Value
				if len(arm) != 1 || assign.Op != vm.AssignDouble || assign.Location != callable.Result || len(rhs) != 5 ||
					rhs[0].Op != vm.LoadDouble || rhs[0].Location != callable.Parameters[i] ||
					rhs[2].Op != vm.LoadDouble || rhs[2].Location != callable.Parameters[1-i] ||
					rhs[4].Op != vm.Subtract || rhs[4].Type != "Double" {
					t.Fatalf("arm %d: %+v", i, arm)
				}
				for _, j := range []int{1, 3} {
					if rhs[j].Op != vm.Convert || rhs[j].From != "Double" || rhs[j].To != "Double" {
						t.Fatalf("arm %d conversion: %+v", i, rhs[j])
					}
				}
				live := &r.ValueAssignments[i]
				frozen := m.original.checks.ValueAssignments[i].expression
				assignment := [2]boundOperation{boundBranch.then[0], boundBranch.otherwise[0]}[i].assignment
				if assignment.association != live || frozen == live.expression ||
					frozen.left == live.expression.left || frozen.right == live.expression.right {
					t.Fatal("checked evidence does not have independent children and the exact live association")
				}
			}
			read := &boundBranch.otherwise[0].assignment.value.binary.right
			parameter := read.declaration
			read.declaration = p.result
			slots, err = procedureLocations(m, p)
			requireMixedRouteFailure(t, ExecutionResult{}, err, ExecutionUnsupported)
			if slots != nil {
				t.Fatal("independent slot scan returned locations for a result read in a branch")
			}
			read.declaration = parameter
			// Give the location collector an otherwise well-typed extra local.
			extra := m.symbols[p.parameters[0]]
			extra.id.role = boundLocalRole
			m.symbols[extra.id] = extra
			slots, err = procedureLocations(m, p)
			requireMixedRouteFailure(t, ExecutionResult{}, err, ExecutionUnsupported)
			if slots != nil {
				t.Fatal("independent slot scan returned surplus locations")
			}
		})
	}
}

func TestReconcileGapConstructionEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Result, *syntax.Item)
	}{
		{"forgotten-admission", func(r *Result, _ *syntax.Item) {
			r.runtimeVariantSlice, r.doubleEntrySnapshot, r.doubleIfSite = false, source.Snapshot{}, source.Span{}
		}},
		{"same-text-foreign-left", func(r *Result, b *syntax.Item) {
			foreign := sameTextDoubleIfSource(t, r.sourceModule.Source)
			b.Body[0].Arithmetic.Left.Site = foreign.Items[1].Body[0].Body[0].Arithmetic.Left.Site
		}},
		{"wrong-arm-operator", func(_ *Result, b *syntax.Item) { b.Alternative[0].Arithmetic.Operator.Text = "+" }},
		{"missing-checked-arm", func(r *Result, _ *syntax.Item) { r.ValueAssignments = r.ValueAssignments[:1] }},
		{"checked-child-exchange", func(r *Result, _ *syntax.Item) {
			e := r.ValueAssignments[1].expression
			e.left, e.right = e.right, e.left
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedReconcileGap(t)
			m := r.sourceModule
			tc.edit(&r, &m.Items[1].Body[0])
			for _, rebuilt := range []*boundModule{buildBoundModule(m, &r, r.ir.symbols), assembleBoundModule(m, &r, r.ir.symbols, nil)} {
				if rebuilt.coverage.complete() || len(rebuilt.procedures) != 0 {
					t.Fatal("constructed from mismatched evidence")
				}
			}
		})
	}
}

func TestReconcileGapPreparationEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*boundModule, *boundProcedure, *boundAssignment)
	}{
		{"cloned-live-association", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.association = new(*a.association) }},
		{"other-live-association", func(m *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.association = &m.original.doubleIfAssignments[0]
		}},
		{"live-leaf-type", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.association.expression.left.typ = "Long"
		}},
		{"frozen-leaf-site", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			f := m.original.checks.ValueAssignments[1].expression
			f.right.site = f.left.site
		}},
		{"bound-leaf-order", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			b := a.value.binary
			b.left, b.right = b.right, b.left
		}},
		{"bound-arm-conversion", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.rightConversion.from = "Long"
		}},
		{"result-slot-role", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) { p.result = p.parameters[0] }},
		{"extra-storage", func(m *boundModule, p *boundProcedure, _ *boundAssignment) {
			sym := m.symbols[p.parameters[0]]
			sym.id = boundID{sym.id.declaration, boundLocalRole}
			m.symbols[sym.id] = sym
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, directAssembly := range []bool{false, true} {
				r := checkedReconcileGap(t)
				m := r.ir
				if directAssembly {
					m = assembleBoundModule(r.sourceModule, &r, m.symbols, nil)
				}
				p := &m.procedures[0]
				tc.edit(m, p, p.operations[0].branch.otherwise[0].assignment)
				module, entry, err := prepareCallableModule(m, reconcileGapEntry)
				requireMixedRouteFailure(t, ExecutionResult{}, err, ExecutionUnsupported)
				if module != nil || entry != 0 {
					t.Fatal("callable preparation returned partial output")
				}
				code, owner, slots, err := prepareFunctionWithTargets(m, reconcileGapEntry, nil, false)
				requireMixedRouteFailure(t, ExecutionResult{}, err, ExecutionUnsupported)
				if code != nil || owner != nil || slots != nil {
					t.Fatal("direct preparation returned partial output")
				}
			}
		})
	}
}

func TestReconcileGapStaticAndInputBoundary(t *testing.T) {
	input := doubleInput(reconcileGapSource(t))
	local, err := Check(input)
	if err != nil {
		t.Fatal(err)
	}
	project, err := NewProjectWithReferenceNames("Reconciliation", []ModuleInput{
		{Name: "Gap", Text: input.Text, AttributesKnownEmpty: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := CheckProject(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []Result{local, checked.Modules[0].Result} {
		if r.moduleNames.complete || len(r.moduleNames.procedures["reconcilegap"]) != 0 ||
			len(r.conditions) != 0 || len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 {
			t.Fatal("static check accepted the runtime profile")
		}
	}
	got, err := ExecuteFunction(t.Context(), input, reconcileGapEntry, doubleArguments(128, 120), 12, ExecutionCheckBasic)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
	for _, tc := range []struct {
		args   []ExecutionArgument
		budget uint64
	}{
		{doubleArguments(128, 120), 0},
		{doubleArguments(math.NaN(), 120), 12},
		{doubleArguments(128, math.Inf(1)), 12},
		{doubleArguments(128, math.Inf(-1)), 12},
		{doubleArguments(128, 120)[:1], 12},
		{[]ExecutionArgument{{Kind: ExecutionArgumentString, String: "128"}, {Kind: ExecutionArgumentDouble, Double: 120}}, 12},
	} {
		got, err := ExecuteFunction(t.Context(), input, reconcileGapEntry, tc.args, tc.budget, ExecutionCheckRuntime)
		requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
	}
}
