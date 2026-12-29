package compile

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const subtotalSource = `Option Explicit
Public Function NumericSubtotal(ByVal prices As Variant) As Double
    Dim i As Long
    Dim total As Double
    For i = LBound(prices) To UBound(prices)
        If IsNumeric(prices(i)) Then
            total = total + CDbl(prices(i))
        End If
    Next i
    NumericSubtotal = total
End Function
`

func runSubtotal(ctx context.Context, text string, budget uint64) (ExecutionResult, error) {
	return ExecuteFunction(ctx, doubleInput(text), "NumericSubtotal", variantArrayArgs()[:1], budget, ExecutionCheckRuntime)
}

func TestVariantSubtotalBudget(t *testing.T) {
	for _, tc := range []struct {
		budget     uint64
		start, end int
	}{
		{7, 0, 0}, {8, 137, 151}, {9, 155, 169}, {11, 129, 276},
		{30, 181, 201}, {38, 235, 250}, {62, 299, 304},
	} {
		got, err := runSubtotal(t.Context(), subtotalSource, tc.budget)
		failure := requireVariantExecutionCode(t, err, ExecutionBudget)
		start, end := failure.Span.Bounds()
		if start != tc.start || end != tc.end {
			t.Fatalf("budget %d stopped at [%d,%d), want [%d,%d)", tc.budget, start, end, tc.start, tc.end)
		}
		if got.Instructions != 0 {
			t.Fatalf("budget %d exposed Instructions = %d on API error", tc.budget, got.Instructions)
		}
		t.Logf("budget %d: %v [%d,%d)", tc.budget, err, start, end)
	}
	got, err := runSubtotal(t.Context(), subtotalSource, 63)
	if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != 0x403f400000000000 || got.Instructions != 63 {
		t.Fatalf("subtotal = %+v, %v", got, err)
	}
	_, err = runSubtotal(t.Context(), subtotalSource, 0)
	requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = runSubtotal(ctx, subtotalSource, 7)
	requireVariantExecutionCode(t, err, ExecutionCancelled)
}

func TestVariantSubtotalClosedSource(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"dimension", "LBound(prices)", "LBound(prices, 2)"},
		{"named", "LBound(prices)", "LBound(arrayname:=prices)"},
		{"next", "Next i", "Next j"},
		{"duplicate", "Dim total As Double", "Dim total As Double\n    Dim TOTAL As Double"},
		{"shadow", "Dim total As Double", "Dim total As Double\n    Dim IsNumeric As Double"},
		{"counter-write", "If IsNumeric", "i = 1\n        If IsNumeric"},
		{"for-in-for", "    Next i", "        For i = LBound(prices) To UBound(prices)\n        Next i\n    Next i"},
		{"if-in-if", "        End If", "            If IsNumeric(prices(i)) Then\n            End If\n        End If"},
		{"for-in-if", "        End If", "            For i = LBound(prices) To UBound(prices)\n            Next i\n        End If"},
		{"body-dim", "If IsNumeric", "Dim other As Double\n        If IsNumeric"},
		{"goto", "If IsNumeric", "GoTo Finish\n        If IsNumeric"},
		{"array-write", "total = total +", "prices(i) = total +"},
		{"byref", "ByVal prices", "ByRef prices"},
		{"callee", "CDbl(prices(i))", "ConvertIt(prices(i))"},
		{"round", "NumericSubtotal = total", "NumericSubtotal = Round(total, 2)"},
		{"step", "To UBound(prices)", "To UBound(prices) Step 1"},
		{"array-index", "CDbl(prices(i))", "CDbl(prices(i + 1))"},
		{"qualified", "CDbl(prices(i))", "VBA.CDbl(prices(i))"},
		{"trailing", "End Function", "End Function: Dim stray As Long"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runSubtotal(t.Context(), strings.Replace(subtotalSource, tc.old, tc.replacement, 1), 1000)
			if err == nil {
				t.Fatal("source accepted")
			}
			t.Log(err)
		})
	}
}

func subtotalChecked(t *testing.T, text string) Result {
	t.Helper()
	r, err := checkRuntime(doubleInput(text))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() {
		t.Fatalf("fixture coverage: %v, gaps %v, violations %v, Bound %+v", err, r.Gaps, r.Violations, r.ir)
	}
	return r
}

func TestVariantSubtotalRejectsRawAndCheckedMutations(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Result)
	}{
		{"index-only", func(r *Result) {
			e := r.sourceModule.Items[1].Body[2].Body[0].Condition.Call.Arguments[0].Expression
			e.ArrayIndices = nil
		}},
		{"equal-text-other-snapshot", func(r *Result) {
			e := r.loops[0].start
			lo, hi := e.site.Span.Bounds()
			other, _ := source.NewSnapshot(subtotalSource)
			e.site.Span, _ = other.Span(lo, hi)
		}},
		{"marker-and-cycle", func(r *Result) {
			r.runtimeVariantSubtotal = false
			r.ValueAssignments[0].expression.right = r.ValueAssignments[0].expression
		}},
		{"bound-owner", func(r *Result) {
			r.loops[0].start.arrayBound.declaration = r.sourceModule.Items[1].Body[0].Name
		}},
		{"extra-condition", func(r *Result) {
			r.conditions = append(r.conditions, r.conditions[0])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := subtotalChecked(t, subtotalSource)
			symbols := r.ir.symbols
			tc.change(&r)
			r.ir = nil
			m := buildBoundModule(r.sourceModule, &r, symbols)
			if m.coverage.complete() || len(m.procedures) != 0 || m.original != nil {
				t.Fatal("inconsistent facts reached assembly")
			}
		})
	}
}

func TestVariantSubtotalRejectsBoundMutations(t *testing.T) {
	const extraLocals = "Dim total As Double\n    Dim extra As Double"
	text := strings.Replace(subtotalSource, "Dim total As Double", extraLocals, 1)
	for _, tc := range []struct {
		name   string
		change func(*boundModule, *boundFor, *boundIf)
	}{
		{"next", func(_ *boundModule, l *boundFor, _ *boundIf) { l.next = boundID{} }},
		{"branches", func(_ *boundModule, _ *boundFor, b *boundIf) { b.then, b.otherwise = b.otherwise, b.then }},
		{"conversion", func(_ *boundModule, _ *boundFor, b *boundIf) {
			b.then[0].assignment.value.binary.leftConversion.from = "Long"
		}},
		{"other-local", func(m *boundModule, _ *boundFor, b *boundIf) {
			for id, symbol := range m.symbols {
				if symbol.name.Text == "extra" {
					b.then[0].assignment.value.binary.left.declaration = id
				}
			}
		}},
		{"association", func(m *boundModule, _ *boundFor, b *boundIf) {
			b.then[0].assignment.association = &m.original.checks.ValueAssignments[1]
		}},
		{"forbidden-cycle", func(_ *boundModule, _ *boundFor, b *boundIf) {
			v := &b.then[0].assignment.value
			v.group = v
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := subtotalChecked(t, text)
			m := r.ir
			l := m.procedures[0].operations[0].loop
			tc.change(m, l, l.body[0].branch)
			_, _, err := prepareCallableModule(m, "NumericSubtotal")
			requireVariantExecutionCode(t, err, ExecutionUnsupported)
			_, _, _, err = prepareLongFunction(m, "NumericSubtotal")
			requireVariantExecutionCode(t, err, ExecutionUnsupported)
		})
	}
}

func TestVariantSubtotalOutsideStaticCatalog(t *testing.T) {
	for _, provider := range []string{subtotalSource, "Option Explicit\nPublic Sub Ping(ByVal n As Long)\nEnd Sub\n"} {
		project, err := NewProjectWithReferenceNames("ReviewProject", []ModuleInput{
			{Name: "Provider", Text: provider, AttributesKnownEmpty: true},
			{Name: "Consumer", Text: "Option Explicit\nSub Entry()\nCall Provider.Ping(1)\nCall Provider.NumericSubtotal(1)\nEnd Sub\n", AttributesKnownEmpty: true},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		checked, err := CheckProject(project)
		if err != nil {
			t.Fatal(err)
		}
		local, err := Check(doubleInput(provider))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []Result{local, checked.Modules[0].Result} {
			for _, sym := range r.ir.symbols {
				if sym.kind == syntax.Function && sym.name.Text == "NumericSubtotal" {
					t.Fatal("runtime entry leaked into static Bound")
				}
			}
			if len(r.moduleNames.procedures["numericsubtotal"]) != 0 {
				t.Fatal("runtime entry leaked into the static catalog")
			}
		}
		wantCalls := 0
		if provider != subtotalSource {
			wantCalls = 1
		}
		if calls := checked.Modules[1].Result.Calls; len(calls) != wantCalls {
			t.Fatalf("calls = %+v, want %d", calls, wantCalls)
		}
	}
}
