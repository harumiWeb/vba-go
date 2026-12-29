package compile

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const variantArraySource = "Option Explicit\nPublic Function ItemKind(ByVal prices As Variant, ByVal i As Long) As Long\n    ItemKind = VarType(prices(i))\nEnd Function\n"

const indexedAmountSource = "Option Explicit\nPublic Function ItemKind(ByVal prices As Variant, ByVal i As Long) As Double\n    ItemKind = CDbl(prices(i))\nEnd Function\n"

func variantArrayArgs() []ExecutionArgument {
	return []ExecutionArgument{{Kind: ExecutionArgumentVariantArray, VariantArray: &ExecutionVariantArray{
		Lower: -1, Values: []ExecutionVariantElement{
			{Kind: ExecutionArgumentLong, Long: 10, Double: math.NaN(), String: "\xff"},
			{Kind: ExecutionArgumentString, String: "20"},
			{Kind: ExecutionArgumentString, String: "x"},
			{Kind: ExecutionArgumentDouble, Double: 1.25},
		},
	}}, {Kind: ExecutionArgumentLong}}
}

func requireVariantExecutionCode(t *testing.T, err error, code ExecutionErrorCode) *ExecutionError {
	t.Helper()
	got, ok := errors.AsType[*ExecutionError](err)
	if !ok || got.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
	return got
}

func TestIndexedVariantArrayBudgetAndPrecedence(t *testing.T) {
	args := variantArrayArgs()
	run := func(ctx context.Context, text string, budget uint64, mode ExecutionCheckMode) (ExecutionResult, error) {
		return ExecuteFunction(ctx, doubleInput(text), "ItemKind", args, budget, mode)
	}
	for _, budget := range []uint64{7, 10} {
		_, err := run(t.Context(), variantArraySource, budget, ExecutionCheckRuntime)
		requireVariantExecutionCode(t, err, ExecutionBudget)
	}
	got, err := run(t.Context(), variantArraySource, 11, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 8 || got.Instructions != 11 {
		t.Fatalf("result = %+v, %v", got, err)
	}
	_, err = run(t.Context(), variantArraySource, 0, ExecutionCheckRuntime)
	requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	_, err = run(t.Context(), variantArraySource, 11, ExecutionCheckBasic)
	requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = run(ctx, "invalid source", 1, ExecutionCheckRuntime)
	requireVariantExecutionCode(t, err, ExecutionCancelled)
	args[0].VariantArray.Values[3].Double = math.Inf(1)
	_, err = run(t.Context(), "invalid source", 1, ExecutionCheckRuntime)
	requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	args[0].VariantArray = nil
	_, err = run(ctx, variantArraySource, 100, ExecutionCheckRuntime)
	requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	args = variantArrayArgs()
	args[1] = ExecutionArgument{Kind: ExecutionArgumentDouble, Double: math.Inf(1)}
	_, err = run(t.Context(), "invalid source", 100, ExecutionCheckRuntime)
	requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	args[1].Double = 0.1
	_, err = run(t.Context(), "invalid source", 100, ExecutionCheckRuntime)
	requireVariantExecutionCode(t, err, ExecutionUnsupported)
	_, err = run(t.Context(), variantArraySource, 100, ExecutionCheckRuntime)
	requireVariantExecutionCode(t, err, ExecutionUnsupported)
}

func TestIndexedVariantArrayClosedSource(t *testing.T) {
	for _, tc := range []struct{ old, new string }{
		{"Option Explicit\n", ""},
		{"Public Function", "Private Function"},
		{"Public Function", "Function"},
		{"ByVal prices", "ByRef prices"},
		{"ByVal prices", "prices"},
		{"prices As Variant", "prices() As Variant"},
		{"ByVal i As Long", "Optional ByVal i As Long = 0"},
		{"ByVal i As Long", "ParamArray i() As Variant"},
		{"ByVal i As Long", "ByVal i As Double"},
		{"Variant, ByVal", "Variant, _\nByVal"},
		{"As Long) As Long", "As Long) As Double"},
		{"VarType(prices(i))", "VarType(prices)"},
		{"prices(i)", "prices()"},
		{"prices(i)", "prices(i, i)"},
		{"prices(i)", "prices(i + 1)"},
		{"prices(i)", "prices(i := i)"},
		{"prices(i)", "prices((i))"},
		{"prices(i)", "Other.prices(i)"},
		{"prices(i)", "prices(0)"},
		{"    ItemKind =", "    prices = i\n    ItemKind ="},
		{"    ItemKind =", "    prices(i) = i\n    ItemKind ="},
		{"    ItemKind =", "    ReDim prices(5)\n    ItemKind ="},
		{"ByVal i As Long", "ByVal VarType As Long"},
		{"End Function\n", "End Function\nPublic Sub Ping()\nEnd Sub\n"},
	} {
		t.Run(tc.new, func(t *testing.T) {
			text := strings.Replace(variantArraySource, tc.old, tc.new, 1)
			_, err := ExecuteFunction(t.Context(), doubleInput(text), "ItemKind", variantArrayArgs(), 100, ExecutionCheckRuntime)
			requireVariantExecutionCode(t, err, ExecutionUnsupported)
		})
	}
}

func TestIndexedVariantArrayRejectsMutationsBeforeTraversal(t *testing.T) {
	for name, mutate := range map[string]func(*boundModule){
		"index-arguments": func(m *boundModule) {
			inner := m.original.module.Items[1].Body[0].Expression.Arguments[0].Expression
			inner.Call.Arguments[0].Value = inner.Call.Name
		},
		"index-cst-cycle": func(m *boundModule) {
			inner := m.original.module.Items[1].Body[0].Expression.Arguments[0].Expression
			inner.ArrayIndices[0] = inner
		},
		"index-snapshot": func(m *boundModule) {
			leaf := &m.procedures[0].operations[0].assignment.value.arguments[0].array.index
			copy, _ := source.NewSnapshot(m.source.Text())
			start, end := leaf.site.Span.Bounds()
			leaf.site.Span, _ = copy.Span(start, end)
		},
		"byval-snapshot": func(m *boundModule) {
			id := m.procedures[0].parameters[0]
			s := m.symbols[id]
			copy, _ := source.NewSnapshot(m.source.Text())
			start, end := s.passing.Span.Bounds()
			s.passing.Span, _ = copy.Span(start, end)
			m.symbols[id] = s
		},
		"formal-order": func(m *boundModule) {
			p := m.procedures[0].parameters
			p[0], p[1] = p[1], p[0]
		},
		"formal-owner": func(m *boundModule) {
			id := m.procedures[0].parameters[0]
			s := m.symbols[id]
			s.owner = m.procedures[0].result
			m.symbols[id] = s
		},
		"extra-symbol": func(m *boundModule) {
			m.symbols[boundID{}] = boundSymbol{}
		},
		"extra-operation": func(m *boundModule) {
			p := &m.procedures[0]
			p.operations = append(p.operations, p.operations[0])
		},
		"checked-cycle": func(m *boundModule) {
			root := m.original.checks.ValueAssignments[0].expression
			root.arguments[0].array.index = root
		},
		"hidden-checked-call": func(m *boundModule) {
			m.original.checks.ValueAssignments[0].expression.arguments[0].call = &Call{}
		},
		"bound-cycle": func(m *boundModule) {
			a := m.procedures[0].operations[0].assignment
			a.value.arguments[0].array.index.group = &a.value
		},
		"result-transfer": func(m *boundModule) {
			m.procedures[0].operations[0].assignment.target.id = m.procedures[0].parameters[1]
		},
		"conversion-drop": func(m *boundModule) {
			m.procedures[0].operations[0].assignment.conversion = letConversion{}
		},
		"split-agreement": func(m *boundModule) {
			raw := m.original.checks.ValueAssignments[0].expression.arguments[0].array
			bound := m.procedures[0].operations[0].assignment.value.arguments[0].array
			raw.external, bound.external = false, false
			raw.variant, bound.variant = true, true
		},
		"fixed-agreement": func(m *boundModule) {
			m.original.checks.ValueAssignments[0].expression.arguments[0].array.lower = -1
			m.procedures[0].operations[0].assignment.value.arguments[0].array.lower = -1
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, callable := range []bool{false, true} {
				r, err := checkRuntime(doubleInput(variantArraySource))
				if err != nil || !r.ir.coverage.complete() {
					t.Fatalf("fixture: %v / %+v", err, r.Gaps)
				}
				mutate(r.ir)
				if callable {
					_, _, err = prepareCallableModule(r.ir, "ItemKind")
				} else {
					_, _, _, err = prepareLongFunction(r.ir, "ItemKind")
				}
				requireVariantExecutionCode(t, err, ExecutionUnsupported)
			}
		})
	}
	r, err := checkRuntime(doubleInput(variantArraySource))
	if err != nil {
		t.Fatal(err)
	}
	r.ValueAssignments[0].expression.arguments[0].array.index = r.ValueAssignments[0].expression
	m := buildBoundModule(r.sourceModule, &r, r.ir.symbols)
	if m.coverage.complete() || len(m.procedures) != 0 {
		t.Fatal("cyclic checked tree reached Bound construction")
	}
}

func TestIndexedVariantArrayBoundRequiresSourceAndCheckedAgreement(t *testing.T) {
	const ordinary = "Option Explicit\nPublic Function ItemKind(ByVal i As Long) As Long\n    ItemKind = i\nEnd Function\n"
	for _, tc := range []struct {
		name, text string
		mutate     func(*Result)
	}{
		{"missing-marker", variantArraySource, func(r *Result) { r.runtimeVariantArrayEntry = false }},
		{"amount-missing-marker-with-cycle", indexedAmountSource, func(r *Result) {
			r.runtimeVariantArrayEntry = false
			element := r.ValueAssignments[0].expression.arguments[0]
			element.array.index = element
		}},
		{"amount-extra-label", indexedAmountSource, func(r *Result) {
			r.labels = []syntax.Atom{r.sourceModule.Items[1].Parameters[1].Name}
		}},
		{"amount-checked-intrinsic", indexedAmountSource, func(r *Result) {
			r.ValueAssignments[0].expression.intrinsic = intrinsic.VarType
		}},
		{"missing-marker-with-cycle", variantArraySource, func(r *Result) {
			r.runtimeVariantArrayEntry = false
			element := r.ValueAssignments[0].expression.arguments[0]
			element.array.index = element
		}},
		{"extra-label", variantArraySource, func(r *Result) {
			r.labels = []syntax.Atom{r.sourceModule.Items[1].Parameters[1].Name}
		}},
		{"marker-without-source", ordinary, func(r *Result) { r.runtimeVariantArrayEntry = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := checkRuntime(doubleInput(tc.text))
			if err != nil || !r.ir.coverage.complete() {
				t.Fatalf("fixture: %v / %v", err, r.Gaps)
			}
			tc.mutate(&r)
			m := buildBoundModule(r.sourceModule, &r, r.ir.symbols)
			t.Logf("assembled procedures=%d, holes=%d, complete=%v", len(m.procedures), len(m.coverage.holes), m.coverage.complete())
			if m.original != nil || len(m.symbols) != 0 || len(m.procedures) != 0 || len(m.coverage.holes) != 1 || m.coverage.complete() {
				t.Fatal("inconsistent source and checked facts reached Bound construction")
			}
			_, _, err = prepareCallableModule(m, "ItemKind")
			requireVariantExecutionCode(t, err, ExecutionUnsupported)
		})
	}
}

func TestIndexedVariantArrayStaysOutsideStaticCatalog(t *testing.T) {
	const ping = "Public Sub Ping(ByVal n As Long)\nEnd Sub\n"
	for _, tc := range []struct {
		provider, call string
		complete       bool
	}{
		{variantArraySource, "ItemKind(1)", false},
		{variantArraySource, "ItemKind(1,2)", false},
		{indexedAmountSource, "ItemKind(1,2)", false},
		{indexedAmountSource + ping, "Ping(1)", false},
		{variantArraySource + ping, "Ping(1)", false},
		{"Option Explicit\n" + ping, "Ping(1)", true},
	} {
		t.Run(tc.call, func(t *testing.T) {
			project, err := NewProjectWithReferenceNames("ReviewProject", []ModuleInput{
				{Name: "Provider", Text: tc.provider, AttributesKnownEmpty: true},
				{Name: "Consumer", Text: "Option Explicit\nSub Entry()\nCall Provider." + tc.call + "\nEnd Sub\n", AttributesKnownEmpty: true},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			checked, err := CheckProject(project)
			if err != nil {
				t.Fatal(err)
			}
			local, err := Check(doubleInput(tc.provider))
			if err != nil {
				t.Fatal(err)
			}
			for _, provider := range []Result{local, checked.Modules[0].Result} {
				if provider.moduleNames.complete != tc.complete || len(provider.moduleNames.procedures["itemkind"]) != 0 {
					t.Fatalf("unexpected catalog: %+v", provider.moduleNames)
				}
				for _, s := range provider.ir.symbols {
					if s.name.Text == "ItemKind" || s.kind == syntax.Function {
						t.Fatalf("unexpected static Bound symbol: %+v", s)
					}
				}
			}
			got := checked.Modules[1].Result
			if len(got.Violations) != 0 {
				t.Fatalf("unexpected call violations: %+v", got.Violations)
			}
			if tc.complete {
				if len(got.Calls) != 1 || len(got.Gaps) != 0 || got.Calls[0].Declaration.Text != "Ping" {
					t.Fatalf("Ping did not resolve: %v / %v", got.Calls, got.Gaps)
				}
			} else if len(got.Calls) != 0 || len(got.Gaps) != 1 || got.Gaps[0].Code != "compile.call-lookup-unverified" {
				t.Fatalf("incomplete catalog: %v / %v", got.Calls, got.Gaps)
			}
		})
	}
}

func TestIndexedVariantArrayAmountUsesExistingConversion(t *testing.T) {
	args := variantArrayArgs()
	run := func(ctx context.Context, text string, budget uint64) (ExecutionResult, error) {
		return ExecuteFunction(ctx, doubleInput(text), "ItemKind", args, budget, ExecutionCheckRuntime)
	}
	for _, budget := range []uint64{7, 12} {
		_, err := run(t.Context(), indexedAmountSource, budget)
		requireVariantExecutionCode(t, err, ExecutionBudget)
	}
	_, err := run(t.Context(), indexedAmountSource, 0)
	requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = run(ctx, indexedAmountSource, 7)
	requireVariantExecutionCode(t, err, ExecutionCancelled)

	// "x" is present in the array throughout. It affects intake cost only
	// when another element is selected.
	args[0].VariantArray.Values[3].Double = math.Copysign(0, -1)
	for _, tc := range []struct {
		index        int32
		budget, bits uint64
	}{
		{-1, 11, 0x4024000000000000},
		{0, 13, 0x4034000000000000},
		{2, 11, 0x8000000000000000},
	} {
		args[1].Long = tc.index
		got, err := run(t.Context(), indexedAmountSource, tc.budget)
		if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != tc.bits || got.Instructions != tc.budget {
			t.Fatalf("index %d: %+v / %v", tc.index, got, err)
		}
	}
	otherName := strings.ReplaceAll(indexedAmountSource, "prices", "VarType")
	got, err := run(t.Context(), otherName, 11)
	if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != 0x8000000000000000 {
		t.Fatalf("unrelated intrinsic name: %+v / %v", got, err)
	}
}

func TestIndexedVariantArrayAmountClosedSource(t *testing.T) {
	for _, tc := range []struct{ old, new string }{
		{"As Long) As Double", "As Long) As Long"},
		{"CDbl(prices(i))", "VarType(prices(i))"},
		{"CDbl(prices(i))", "IsNumeric(prices(i))"},
		{"CDbl(prices(i))", "Round(prices(i), 2)"},
		{"CDbl(prices(i))", "CDbl(value := prices(i))"},
		{"CDbl(prices(i))", "VBA.CDbl(prices(i))"},
		{"CDbl(prices(i))", "CDbl(prices(i), i)"},
		{"CDbl(prices(i))", "CDbl(prices(i),)"},
		{"CDbl(prices(i))", "CDbl(prices(i)) + i"},
		{"prices(i)", "prices(0)"},
		{"prices(i)", "prices(i, i)"},
		{"ByVal prices", "ByRef prices"},
		{"    ItemKind =", "    Dim unused As Long\n    ItemKind ="},
	} {
		t.Run(tc.new, func(t *testing.T) {
			text := strings.Replace(indexedAmountSource, tc.old, tc.new, 1)
			_, err := ExecuteFunction(t.Context(), doubleInput(text), "ItemKind", variantArrayArgs(), 100, ExecutionCheckRuntime)
			requireVariantExecutionCode(t, err, ExecutionUnsupported)
		})
	}
	text := strings.ReplaceAll(indexedAmountSource, "prices", "cDbL")
	_, err := ExecuteFunction(t.Context(), doubleInput(text), "ItemKind", variantArrayArgs(), 100, ExecutionCheckRuntime)
	requireVariantExecutionCode(t, err, ExecutionUnsupported)
}

func TestIndexedVariantArrayAmountBoundAgreement(t *testing.T) {
	for name, mutate := range map[string]func(*boundModule){
		"checked-and-bound-intrinsic": func(m *boundModule) {
			m.original.checks.ValueAssignments[0].expression.intrinsic = intrinsic.VarType
			m.procedures[0].operations[0].assignment.value.intrinsic = intrinsic.VarType
		},
		"crossed-conversion": func(m *boundModule) {
			m.procedures[0].operations[0].assignment.conversion = letConversion{"Integer", "Long"}
		},
		"missing-association": func(m *boundModule) {
			m.procedures[0].operations[0].assignment.association = nil
		},
		"outer-source": func(m *boundModule) {
			value := &m.procedures[0].operations[0].assignment.value
			copy, _ := source.NewSnapshot(m.source.Text())
			start, end := value.site.Span.Bounds()
			value.site.Span, _ = copy.Span(start, end)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := checkRuntime(doubleInput(indexedAmountSource))
			if err != nil || !r.ir.coverage.complete() {
				t.Fatalf("fixture: %v / %+v", err, r.Gaps)
			}
			mutate(r.ir)
			_, _, _, err = prepareLongFunction(r.ir, "ItemKind")
			requireVariantExecutionCode(t, err, ExecutionUnsupported)
			_, _, err = prepareCallableModule(r.ir, "ItemKind")
			requireVariantExecutionCode(t, err, ExecutionUnsupported)
		})
	}
}
