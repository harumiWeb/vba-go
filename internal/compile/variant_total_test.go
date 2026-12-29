package compile

import (
	"math"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const totalSource = `Option Explicit
Public Function TinyTotal( _
    ByVal rows As Variant, _
    ByVal rate As Double _
) As Double
    Dim net As Double
    TinyTotal = Round(net + rate, 2)
End Function
`

func totalArguments() []ExecutionArgument {
	args := variantArrayArgs()
	args[1] = ExecutionArgument{Kind: ExecutionArgumentDouble, Double: 0.125}
	return args
}

func TestVariantTotalResultAndClosedSource(t *testing.T) {
	run := func(text string, args []ExecutionArgument, mode ExecutionCheckMode) (ExecutionResult, error) {
		return ExecuteFunction(t.Context(), doubleInput(text), "TinyTotal", args, 1000, mode)
	}
	for _, text := range []string{totalSource, strings.ReplaceAll(totalSource, " _\n", " "), strings.ReplaceAll(totalSource, "\n", "\r\n"), strings.Replace(totalSource, ", _\n", ", ", 1)} {
		got, err := run(text, totalArguments(), ExecutionCheckRuntime)
		if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != 0x3fbeb851eb851eb8 {
			t.Fatalf("result = %+v, %v", got, err)
		}
	}
	for _, tc := range []struct{ name, from, to string }{
		{"bare-newline", "( _", "("},
		{"blank-line", "( _\n", "( _\n\n"},
		{"comment-after-underscore", "( _\n", "( _ ' comment\n"},
		{"colon", "Variant, _", "Variant,: _"},
		{"continuation-inside-formal", "ByVal rows", "ByVal _\n    rows"},
		{"byref", "ByVal rate", "ByRef rate"},
		{"optional", "ByVal rate As Double", "Optional ByVal rate As Double = 0"},
		{"paramarray", "ByVal rate As Double", "ParamArray rate() As Variant"},
		{"no-option-explicit", "Option Explicit\n", ""},
		{"reversed", "rows As Variant, _\n    ByVal rate As Double", "rate As Double, _\n    ByVal rows As Variant"},
		{"duplicate", "ByVal rate", "ByVal rows"},
		{"shadowed-round", "Dim net As Double", "Dim net As Double\n    Dim Round As Double"},
		{"rate-store", "    TinyTotal =", "    rate = net + net\n    TinyTotal ="},
		{"whole-array", "Round(net + rate, 2)", "rows"},
		{"result-read", "net + rate", "TinyTotal + rate"},
		{"counter-read", "Dim net As Double", "Dim net As Long"},
		{"local-round", "    TinyTotal =", "    net = Round(rate, 2)\n    TinyTotal ="},
		{"digits", ", 2)", ", 02)"},
		{"group-digits", ", 2)", ", (2))"},
		{"named-digits", ", 2)", ", digits:=2)"},
		{"missing-digits", ", 2)", ")"},
		{"integer-round", "net + rate", "1 + 2"},
		{"nested-round", "net + rate", "Round(rate, 2)"},
		{"qualified-round", "Round(net", "VBA.Round(net"},
		{"callee", "Round(net", "Other(net"},
		{"extra-procedure", "End Function", "End Function\nPrivate Sub Other()\nEnd Sub"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := run(strings.Replace(totalSource, tc.from, tc.to, 1), totalArguments(), ExecutionCheckRuntime)
			if err == nil || got != (ExecutionResult{}) {
				t.Fatalf("source accepted: %+v, %v", got, err)
			}
		})
	}
	args := totalArguments()
	_, err := run(totalSource, args, ExecutionCheckBasic)
	requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	for _, rate := range []float64{math.NaN(), math.Inf(-1), math.Inf(1)} {
		args[1].Double = rate
		_, err := run(totalSource, args, ExecutionCheckRuntime)
		requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	}
	_, err = run(totalSource, variantArrayArgs(), ExecutionCheckRuntime)
	requireVariantExecutionCode(t, err, ExecutionInvalidInput)
	_, err = run(totalSource, totalArguments()[:1], ExecutionCheckRuntime)
	if err == nil {
		t.Fatal("a missing rate was accepted")
	}
}

func TestVariantTotalRejectsCorrelatedLocalAndRate(t *testing.T) {
	for _, useRate := range []bool{true, false} {
		r := subtotalChecked(t, totalSource)
		m := r.ir
		symbols := m.symbols
		r.ir = nil
		raw := r.sourceModule
		proc := raw.Items[1]
		sum := r.ValueAssignments[0].expression.arguments[0]
		changed := sum.left
		wrong := subtotalDeclaration(proc.Parameters[1], boundParameterRole)
		if !useRate {
			changed = sum.right
			wrong = subtotalDeclaration(proc.Body[0], boundLocalRole)
		}
		changed.declaration = wrong.name
		if m := buildBoundModule(raw, &r, symbols); m.coverage.complete() || m.original != nil {
			t.Fatal("incorrect checker fact reached assembly")
		}
		// Mutate the already assembled operand as well. Both representations
		// now agree on the same incorrect declaration at the original site.
		a := m.procedures[0].operations[0].assignment
		if a.association != &r.ValueAssignments[0] {
			t.Fatal("fixture lost its live checked association")
		}
		binary := a.value.arguments[0].binary
		value := &binary.left
		if !useRate {
			value = &binary.right
		}
		value.declaration = wrong.id
		rejectVariantTotalPrepare(t, m)
	}
}

func TestVariantTotalRejectsChangedSubtractionFacts(t *testing.T) {
	text := strings.Replace(totalSource, "net + rate", "2 - rate", 1)
	for _, operation := range []string{"operator", "operand-order", "conversion"} {
		t.Run(operation, func(t *testing.T) {
			checked := subtotalChecked(t, text)
			module := checked.ir
			fact := checked.ValueAssignments[0].expression.arguments[0]
			binary := module.procedures[0].operations[0].assignment.value.arguments[0].binary
			if binary.operator.Text != "-" || binary.leftConversion != (letConversion{"Integer", "Double"}) ||
				binary.rightConversion != (letConversion{"Double", "Double"}) {
				t.Fatal("fixture lost its mixed subtraction")
			}
			switch operation {
			case "operator":
				fact.operator.Text, binary.operator.Text = "+", "+"
			case "operand-order":
				fact.left, fact.right = fact.right, fact.left
				binary.left, binary.right = binary.right, binary.left
				binary.leftConversion, binary.rightConversion = binary.rightConversion, binary.leftConversion
			case "conversion":
				binary.leftConversion, binary.rightConversion = binary.rightConversion, binary.leftConversion
			}
			if operation != "conversion" {
				checked.ir = nil
				requirePreassemblyHole(t, buildBoundModule(checked.sourceModule, &checked, module.symbols), checked.sourceModule.Items[1].Span)
			}
			rejectVariantTotalPrepare(t, module)
		})
	}
}

func TestVariantTotalRejectsRoundMutations(t *testing.T) {
	for name, change := range map[string]func(*boundModule){
		"formal-order": func(m *boundModule) {
			p := m.procedures[0].parameters
			p[0], p[1] = p[1], p[0]
		},
		"round-id": func(m *boundModule) {
			m.procedures[0].operations[0].assignment.value.intrinsic = intrinsic.CDbl
		},
		"conversion": func(m *boundModule) {
			m.procedures[0].operations[0].assignment.value.arguments[0].binary.leftConversion.from = "Integer"
		},
		"digit-site": func(m *boundModule) {
			value := &m.procedures[0].operations[0].assignment.value
			value.arguments[1].site = value.arguments[0].site
		},
		"unused-cycle": func(m *boundModule) {
			value := &m.procedures[0].operations[0].assignment.value
			value.group = value
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := subtotalChecked(t, totalSource).ir
			change(m)
			rejectVariantTotalPrepare(t, m)
		})
	}
	for name, change := range map[string]func(*Result){
		"marker-and-cycle": func(r *Result) {
			r.runtimeVariantSubtotal = false
			value := r.ValueAssignments[0].expression
			value.left = value
		},
		"checked-digit-site": func(r *Result) {
			args := r.ValueAssignments[0].expression.arguments
			args[1].site = args[0].site
		},
		"raw-changed-call-argument": func(r *Result) {
			call := r.sourceModule.Items[1].Body[1].Expression
			call.Arguments[1].Value = call.Arguments[0].Value
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := subtotalChecked(t, totalSource)
			symbols := r.ir.symbols
			r.ir = nil
			change(&r)
			if m := buildBoundModule(r.sourceModule, &r, symbols); m.coverage.complete() || m.original != nil {
				t.Fatal("incorrect source or checked fact reached assembly")
			}
		})
	}
}

func TestVariantTotalRequiresPreassemblySourceMatch(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		dropInventory, dropMark bool
		cycle                   bool
	}{
		{name: "both-missing", dropInventory: true, dropMark: true},
		{name: "both-missing-with-cycle", dropInventory: true, dropMark: true, cycle: true},
		{name: "inventory-only", dropInventory: true},
		{name: "marker-only", dropMark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := subtotalChecked(t, totalSource)
			symbols := r.ir.symbols
			r.ir = nil
			raw := r.sourceModule
			raw.TokenInventoryComplete = !tc.dropInventory
			r.sourceModule.TokenInventoryComplete = !tc.dropInventory
			r.runtimeVariantSubtotal = !tc.dropMark
			if tc.cycle {
				sum := r.ValueAssignments[0].expression.arguments[0]
				sum.left = sum
			}
			if !mixedVariantFormals(raw.Items[1]) {
				t.Fatal("fixture lost its mixed formal types")
			}
			span := raw.Items[1].Span
			if tc.dropInventory && !tc.dropMark {
				// The existing declaration/marker disagreement has no
				// recognized declaration to supply a location.
				span = source.Span{}
			}
			requirePreassemblyHole(t, buildBoundModule(raw, &r, symbols), span)
		})
	}

	t.Run("equal-text-other-snapshot", func(t *testing.T) {
		r := subtotalChecked(t, totalSource)
		other := subtotalChecked(t, totalSource)
		if other.sourceModule.Source == r.sourceModule.Source {
			t.Fatal("fixture must have distinct snapshots")
		}
		requirePreassemblyHole(t, buildBoundModule(other.sourceModule, &r, other.ir.symbols), other.sourceModule.Items[1].Span)
	})
}

func TestVariantTotalPreassemblyMatchIsProcedureLocal(t *testing.T) {
	r := subtotalChecked(t, totalSource)
	raw, symbols := r.sourceModule, r.ir.symbols
	if _, _, err := prepareCallableModule(r.ir, "TinyTotal"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := prepareLongFunction(r.ir, "TinyTotal"); err != nil {
		t.Fatal(err)
	}

	// An equal syntax item on the same snapshot still has a different owner
	// in the module's item list. Only the selected item may bypass the guard.
	other := raw
	other.Items = []syntax.Item{raw.Items[0], raw.Items[1]}
	requirePreassemblyHole(t, assembleBoundModule(other, &r, symbols, &raw.Items[1]), other.Items[1].Span)

	// The same authorization cannot cover a second procedure in the same list.
	extra := raw
	extra.Items = []syntax.Item{raw.Items[0], raw.Items[1], raw.Items[1]}
	requirePreassemblyHole(t, assembleBoundModule(extra, &r, symbols, &extra.Items[1]), extra.Items[2].Span)

	// A subsequent build must compute its own verification from live facts.
	r.runtimeVariantSubtotal = false
	requirePreassemblyHole(t, buildBoundModule(raw, &r, symbols), raw.Items[1].Span)
}

func requirePreassemblyHole(t *testing.T, m *boundModule, span source.Span) {
	t.Helper()
	if m.coverage.complete() || m.original != nil || len(m.procedures) != 0 ||
		len(m.coverage.holes) != 1 || m.coverage.holes[0] != span {
		t.Fatalf("expected rejection before retaining source or binding checked facts, got coverage %+v", m.coverage)
	}
}

func rejectVariantTotalPrepare(t *testing.T, m *boundModule) {
	t.Helper()
	_, _, err := prepareCallableModule(m, "TinyTotal")
	requireVariantExecutionCode(t, err, ExecutionUnsupported)
	_, _, _, err = prepareLongFunction(m, "TinyTotal")
	requireVariantExecutionCode(t, err, ExecutionUnsupported)
}

func TestVariantTotalOutsideStaticCatalog(t *testing.T) {
	for _, provider := range []string{totalSource, "Option Explicit\nPublic Sub Ping(ByVal n As Long)\nEnd Sub\n"} {
		project, err := NewProjectWithReferenceNames("TotalProject", []ModuleInput{
			{Name: "Provider", Text: provider, AttributesKnownEmpty: true},
			{Name: "Consumer", Text: "Option Explicit\nSub Entry()\nCall Provider.Ping(1)\nCall Provider.TinyTotal(1, 2)\nEnd Sub\n", AttributesKnownEmpty: true},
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
			if len(r.moduleNames.procedures["tinytotal"]) != 0 {
				t.Fatal("runtime declaration appeared in static catalog")
			}
			for _, symbol := range r.ir.symbols {
				if symbol.kind == syntax.Function && symbol.name.Text == "TinyTotal" {
					t.Fatal("runtime declaration appeared in static Bound")
				}
			}
		}
		want := 0
		if provider != totalSource {
			want = 1
		}
		if calls := checked.Modules[1].Result.Calls; len(calls) != want {
			t.Fatalf("consumer calls = %+v, want %d", calls, want)
		}
	}
}
