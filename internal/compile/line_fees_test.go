package compile

import (
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const lineFeesUpdate = "fees + Round(CDbl(amounts(i)) * rate, 2)"

func lineFeesSource(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile("testdata/line-fees.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func lineFeesArgs() []ExecutionArgument {
	return []ExecutionArgument{
		{Kind: ExecutionArgumentVariantArray, VariantArray: &ExecutionVariantArray{Lower: 1, Values: []ExecutionVariantElement{
			{Kind: ExecutionArgumentLong, Long: 1},
			{Kind: ExecutionArgumentString, String: "n/a"},
			{Kind: ExecutionArgumentDouble, Double: 1},
		}}},
		{Kind: ExecutionArgumentDouble, Double: 0.125},
	}
}

func TestLineFeesVariantSubtotal(t *testing.T) {
	text := lineFeesSource(t)
	run := func(text, entry string, budget uint64) (ExecutionResult, error) {
		return ExecuteFunction(t.Context(), doubleInput(text), entry, lineFeesArgs(), budget, ExecutionCheckRuntime)
	}
	got, err := run(text, "LineFees", 61)
	if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != 0x3fceb851eb851eb8 || got.Instructions != 61 {
		t.Fatalf("exact fees: %+v, %v", got, err)
	}
	for _, tc := range []struct {
		budget     uint64
		start, end int
	}{
		{5, 0, 0},
		{6, 0, 0},
		{27, 251, 284},
		{55, 251, 284},
		{60, 326, 330},
	} {
		got, err := run(text, "LineFees", tc.budget)
		failure := requireVariantExecutionCode(t, err, ExecutionBudget)
		start, end := failure.Span.Bounds()
		if got != (ExecutionResult{}) || start != tc.start || end != tc.end {
			t.Errorf("budget %d: %+v at [%d,%d), want [%d,%d)", tc.budget, got, start, end, tc.start, tc.end)
		}
	}
	renamed := strings.NewReplacer("LineFees", "Commission", "amounts", "rows", "rate", "ratio",
		"fees", "commissionSum", "Dim i ", "Dim row ", "For i ", "For row ", "(i)", "(row)", "Next i", "Next row", "\n", "\r\n")
	start, end := strings.Index(text, "    For "), strings.Index(text, "    LineFees =")
	for _, tc := range []struct {
		name, text, entry string
		want              float64
		ticks             uint64
	}{
		{"renamed-crlf", renamed.Replace(text), "Commission", 0.24, 61},
		{"reverse", strings.Replace(text, lineFeesUpdate, "Round(rate * (CDbl(amounts(i))), 2) + fees", 1), "LineFees", 0.24, 61},
		{"groups", strings.Replace(text, lineFeesUpdate, "(fees + Round((CDbl(amounts(i)) * rate), 2))", 1), "LineFees", 0.24, 61},
		{"single-conversion", strings.Replace(text, lineFeesUpdate, "fees + Round(CDbl(amounts(i)), 2)", 1), "LineFees", 2, 53},
		{"single-formal", strings.Replace(text, lineFeesUpdate, "fees + Round(rate, 2)", 1), "LineFees", 0.24, 49},
		{"single-local", strings.Replace(text, lineFeesUpdate, "fees + Round(fees, 2)", 1), "LineFees", 0, 49},
		{"two-rounded-terms", strings.Replace(text, lineFeesUpdate, "fees + Round(rate, 2) + Round(rate, 2)", 1), "LineFees", 0.48, 63},
		{"serial-loops", text[:end] + text[start:], "LineFees", 0.48, 114},
		{"second-local", strings.NewReplacer("Dim fees As Double", "Dim fees As Double\n    Dim other As Double",
			"fees = "+lineFeesUpdate, "other = "+lineFeesUpdate+"\n            fees = other + fees").Replace(text), "LineFees", 0.36, 0},
		{"else-arm", strings.Replace(text, "        End If", "        Else\n            fees = fees + Round(rate, 2)\n        End If", 1), "LineFees", 0.36, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := run(tc.text, tc.entry, 200)
			if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != math.Float64bits(tc.want) ||
				tc.ticks != 0 && got.Instructions != tc.ticks {
				t.Fatalf("result %+v, %v, want Double %v (%d ticks when pinned)", got, err, tc.want, tc.ticks)
			}
			t.Logf("Double bits=%016x ticks=%d", math.Float64bits(got.Value.Double), got.Instructions)
		})
	}
}

func TestLineFeesVariantSubtotalRejectedShapes(t *testing.T) {
	text := lineFeesSource(t)
	for _, tc := range []struct{ name, from, to string }{
		{"direct-round", "fees + Round", "Round"},
		{"bare-rate", lineFeesUpdate, "fees + rate"},
		{"bare-product", lineFeesUpdate, "fees + CDbl(amounts(i)) * rate"},
		{"local-subtraction", "fees + Round", "fees - Round"},
		{"integer-factor", "* rate", "* 2"},
		{"add-in-factor", "* rate", "+ rate"},
		{"subtract-in-factor", "* rate", "- rate"},
		{"nested-round", "* rate", "* Round(rate, 2)"},
		{"other-index", "CDbl(amounts(i))", "CDbl(amounts(j))"},
		{"result-read", "* rate", "* LineFees"},
		{"store-rate", "fees = fees +", "rate = fees +"},
		{"store-array", "fees = fees +", "amounts(i) = fees +"},
		{"round-condition", "If IsNumeric(amounts(i)) Then", "If Round(rate, 2) Then"},
		{"round-outside-loop", "    For i", "    fees = fees + Round(rate, 2)\n    For i"},
		{"shadowed-round", "Dim fees As Double", "Dim fees As Double\n    Dim Round As Double"},
		{"qualified-round", "Round(CDbl", "VBA.Round(CDbl"},
		{"omitted-digits", ", 2)", ", )"},
		{"named-digits", ", 2)", ", digits:=2)"},
		{"leading-zero", ", 2)", ", 02)"},
		{"grouped-digits", ", 2)", ", (2))"},
		{"digits-three", ", 2)", ", 3)"},
		{"invalid-other-arm", "        End If", "        Else\n            fees = fees + Round(rate, 3)\n        End If"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mutated := strings.Replace(text, tc.from, tc.to, 1)
			if tc.name == "other-index" {
				mutated = strings.Replace(mutated, "Dim i As Long", "Dim i As Long\n    Dim j As Long", 1)
			}
			args := lineFeesArgs()
			if tc.name == "invalid-other-arm" {
				args[0].VariantArray.Values = args[0].VariantArray.Values[:1]
			}
			got, err := ExecuteFunction(t.Context(), doubleInput(mutated), "LineFees", args, 300, ExecutionCheckRuntime)
			var failure *ExecutionError
			if got != (ExecutionResult{}) || !errors.As(err, &failure) || failure.Code != ExecutionUnsupported && failure.Code != ExecutionInvalidInput {
				t.Fatalf("source accepted or failed outside coverage: %+v, %v", got, err)
			}
			if number, hasGuest := failure.Number(); hasGuest {
				t.Fatalf("invalid source reached guest: %d", number)
			}
		})
	}
	single := strings.NewReplacer(", ByVal rate As Double", "", " * rate", "").Replace(text)
	got, err := ExecuteFunction(t.Context(), doubleInput(single), "LineFees", lineFeesArgs()[:1], 300, ExecutionCheckRuntime)
	if got != (ExecutionResult{}) {
		t.Fatalf("single array: %+v, %v", got, err)
	}
	requireVariantExecutionCode(t, err, ExecutionUnsupported)
}

func TestLineFeesVariantSubtotalSourceVerification(t *testing.T) {
	text := strings.Replace(lineFeesSource(t), "Dim fees As Double", "Dim fees As Double\n    Dim other As Double\n    Dim j As Long", 1)
	rejectPrepare := func(t *testing.T, m *boundModule) {
		t.Helper()
		_, _, err := prepareCallableModule(m, "LineFees")
		requireVariantExecutionCode(t, err, ExecutionUnsupported)
		_, _, _, err = prepareLongFunction(m, "LineFees")
		requireVariantExecutionCode(t, err, ExecutionUnsupported)
	}
	for name, mutate := range map[string]func(*Result, *syntax.Expression, *checkedExpression){
		"missing-call-arguments": func(_ *Result, raw *syntax.Expression, _ *checkedExpression) { raw.Call.Arguments = nil },
		"missing-index-view":     func(_ *Result, raw *syntax.Expression, _ *checkedExpression) { raw.ArrayIndices = nil },
		"swapped-raw-view": func(_ *Result, raw *syntax.Expression, _ *checkedExpression) {
			raw.ArrayIndices[0], raw.ArrayIndices[1] = raw.ArrayIndices[1], raw.ArrayIndices[0]
		},
		"changed-counter": func(r *Result, _ *syntax.Expression, e *checkedExpression) {
			e.arguments[0].left.arguments[0].array.index.declaration = r.sourceModule.Items[1].Body[3].Name
		},
		"changed-checked-id": func(_ *Result, _ *syntax.Expression, e *checkedExpression) { e.intrinsic = intrinsic.CDbl },
		"swapped-checked-actuals": func(_ *Result, _ *syntax.Expression, e *checkedExpression) {
			e.arguments[0], e.arguments[1] = e.arguments[1], e.arguments[0]
		},
		"checked-cycle": func(_ *Result, _ *syntax.Expression, e *checkedExpression) { e.arguments[0].left = e.arguments[0] },
		"raw-cycle":     func(_ *Result, raw *syntax.Expression, _ *checkedExpression) { raw.ArrayIndices[0].Left = raw },
		"missing-evidence-and-cycle": func(r *Result, _ *syntax.Expression, e *checkedExpression) {
			r.sourceModule.TokenInventoryComplete = false
			e.arguments[0] = e
		},
	} {
		t.Run(name, func(t *testing.T) {
			checked := subtotalChecked(t, text)
			m := checked.ir
			raw := checked.sourceModule.Items[1].Body[4].Body[0].Body[0].Arithmetic.Right
			mutate(&checked, raw, checked.ValueAssignments[0].expression.right)
			// Detached source and checked inputs go through the construction
			// gate before any recursive conversion to Bound.
			checked.ir = nil
			requirePreassemblyHole(t, buildBoundModule(m.original.module, &checked, m.symbols), m.procedures[0].span)
			m.original.checks = checked
			rejectPrepare(t, m)
		})
	}

	for name, mutate := range map[string]func(*boundValue){
		"changed-id":        func(e *boundValue) { e.intrinsic = intrinsic.IsNumeric },
		"extra-field-cycle": func(e *boundValue) { e.group = e },
		"digit-occurrence":  func(e *boundValue) { e.arguments[1].site = e.arguments[0].site },
		"changed-edge":      func(e *boundValue) { e.arguments[0].binary.leftConversion.from = "Integer" },
		"swapped-product": func(e *boundValue) {
			binary := e.arguments[0].binary
			binary.left, binary.right = binary.right, binary.left
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := subtotalChecked(t, text).ir
			value := &m.procedures[0].operations[0].loop.body[0].branch.then[0].assignment.value
			mutate(&value.binary.right)
			rejectPrepare(t, m)
		})
	}
	t.Run("correlated-same-type-local", func(t *testing.T) {
		r := subtotalChecked(t, text)
		symbols := r.ir.symbols
		raw := r.sourceModule
		other := raw.Items[1].Body[2].Name
		r.ir = nil
		r.ValueAssignments[0].expression.left.declaration = other
		requirePreassemblyHole(t, buildBoundModule(raw, &r, symbols), raw.Items[1].Span)
		m := assembleBoundModule(raw, &r, symbols, &raw.Items[1])
		if !m.coverage.complete() {
			t.Fatal("common assembler did not propagate the deliberately corrupted checked local")
		}
		store := m.procedures[0].operations[0].loop.body[0].branch.then[0].assignment
		if store.value.binary.left.declaration != (boundID{other.Span, boundLocalRole}) {
			t.Fatal("same-type local mutation did not propagate")
		}
		rejectPrepare(t, m)
	})
}

func TestLineFeesVariantSubtotalOutsideStaticCatalog(t *testing.T) {
	input := doubleInput(lineFeesSource(t))
	local, err := Check(input)
	if err != nil {
		t.Fatal(err)
	}
	project, err := NewProjectWithReferenceNames("FeesProject", []ModuleInput{
		{Name: "Provider", Text: input.Text, AttributesKnownEmpty: true},
		{Name: "Consumer", Text: "Option Explicit\nSub Entry()\nCall Provider.LineFees(1, 2)\nEnd Sub\n", AttributesKnownEmpty: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := CheckProject(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []Result{local, checked.Modules[0].Result} {
		if len(r.moduleNames.procedures["linefees"]) != 0 {
			t.Fatal("mixed runtime declaration appeared in static catalog")
		}
		for _, symbol := range r.ir.symbols {
			if symbol.kind == syntax.Function && symbol.name.Text == "LineFees" {
				t.Fatal("mixed runtime declaration appeared in static Bound")
			}
		}
	}
	if calls := checked.Modules[1].Result.Calls; len(calls) != 0 {
		t.Fatalf("static consumer calls: %+v", calls)
	}
}
