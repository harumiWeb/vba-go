package compile

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

const invoiceNetSource = `Option Explicit
Public Function InvoiceNet(ByVal amount As Double, ByVal rate As Double) As Double
    Dim fee As Double
    fee = Round(amount * rate, 2)
    InvoiceNet = amount - fee
End Function
`

func TestInvoiceNetDoubleLocal(t *testing.T) {
	input := doubleInput(invoiceNetSource)
	for _, tc := range []struct {
		amount float64
		bits   uint64
	}{
		{9, 0x401f851eb851eb85},
		{11, 0x40233d70a3d70a3e},
		{8, 0x401c000000000000},
		{9, 0x401f851eb851eb85},
	} {
		got, err := ExecuteFunction(t.Context(), input, "InvoiceNet", doubleArguments(tc.amount, 0.125), 15, ExecutionCheckRuntime)
		if err != nil || got.Instructions != 15 || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != tc.bits {
			t.Fatalf("amount=%g result=%+v error=%v", tc.amount, got, err)
		}
	}

	// #84 rejected this local store before the completed Integer conversion.
	oldD := strings.Replace(invoiceNetSource, "Round(amount * rate, 2)", "1 + 2", 1)
	got, err := ExecuteFunction(t.Context(), doubleInput(oldD), "InvoiceNet", doubleArguments(9, .125), 13, ExecutionCheckRuntime)
	if err != nil || got.Instructions != 13 || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != 0x4018000000000000 {
		t.Fatalf("integer-store: result=%+v error=%v", got, err)
	}

	renamed := strings.NewReplacer("InvoiceNet", "NeT", "amount", "base", "rate", "r", "fee", "charge",
		"    charge", "    Let ChArGe", " - charge", " - (CHARGE)", "\n", "\r\n").Replace(invoiceNetSource)
	chain := `Option Explicit
Public Function Total(ByVal amount As Double, ByVal rate As Double) As Double
    Dim fee As Double
    Dim adjusted As Double
    fee = amount * rate
    adjusted = fee
    adjusted = Round((adjusted), 2)
    fee = adjusted
    Total = amount - fee
End Function
`
	for _, tc := range []struct{ entry, text string }{{"net", renamed}, {"Total", chain}} {
		got, err := ExecuteFunction(t.Context(), doubleInput(tc.text), tc.entry, doubleArguments(9, 0.125), 100, ExecutionCheckRuntime)
		if err != nil || got.Value.Type != "Double" || math.Float64bits(got.Value.Double) != 0x401f851eb851eb85 {
			t.Fatalf("%s: result=%+v error=%v", tc.entry, got, err)
		}
	}
}

func TestInvoiceNetDoubleLocalRejections(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"unused", "amount - fee", "amount - rate"},
		{"forward-read", "fee = Round(amount * rate, 2)", "InvoiceNet = fee\n    fee = amount"},
		{"initial-self-read", "amount * rate", "fee * rate"},
		{"result-read", "amount - fee", "InvoiceNet - fee"},
		{"formal-store", "fee = Round", "amount = Round"},
		{"late-dim", "    InvoiceNet =", "    Dim other As Double\n    InvoiceNet ="},
		{"duplicate", "    fee = Round", "    Dim FEE As Double\n    fee = Round"},
		{"byref", "ByVal rate", "ByRef rate"},
		{"shadowed", "Dim fee As Double", "Dim fee As Double\n    Dim Round As Double"},
		{"nested-round", "amount * rate", "(Round(amount, 2) * rate)"},
		{"different-type", "Dim fee As Double", "Dim fee As Long"},
		{"missing-store", "    fee = Round(amount * rate, 2)\n", ""},
		{"missing-result", "    InvoiceNet = amount - fee\n", ""},
		{"precision-02", "rate, 2)", "rate, 02)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(invoiceNetSource, tc.old, tc.replacement, 1)
			got, err := ExecuteFunction(t.Context(), doubleInput(text), "InvoiceNet", doubleArguments(9, 0.125), 100, ExecutionCheckRuntime)
			requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
		})
	}
}

func TestInvoiceNetDoubleLocalLimits(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name       string
		ctx        context.Context
		budget     uint64
		code       ExecutionErrorCode
		start, end int
	}{
		{"zero", t.Context(), 0, ExecutionInvalidInput, 0, 0},
		{"round-budget", t.Context(), 8, ExecutionBudget, 131, 154},
		{"subtract-budget", t.Context(), 14, ExecutionBudget, 179, 180},
		{"cancelled", cancelled, 15, ExecutionCancelled, 125, 154},
		{"cancel-after-local-store", &accountCancelAtTick{Context: t.Context(), remaining: 12}, 15, ExecutionCancelled, 179, 180},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(tc.ctx, doubleInput(invoiceNetSource), "InvoiceNet", doubleArguments(9, 0.125), tc.budget, ExecutionCheckRuntime)
			failure := requireMixedRouteFailure(t, got, err, tc.code)
			if start, end := failure.Span.Bounds(); start != tc.start || end != tc.end {
				t.Fatalf("span=[%d,%d), want [%d,%d)", start, end, tc.start, tc.end)
			}
		})
	}
	got, err := ExecuteFunction(t.Context(), doubleInput(invoiceNetSource), "InvoiceNet", doubleArguments(1e308, 2), 15, ExecutionCheckRuntime)
	failure, ok := errors.AsType[*ExecutionError](err)
	if !ok || failure.Code != ExecutionOverflow || got != (ExecutionResult{}) {
		t.Fatalf("overflow result=%+v error=%v", got, err)
	}
	number, guest := failure.Number()
	start, end := failure.Span.Bounds()
	if !guest || number != 6 || start != 144 || end != 145 {
		t.Fatalf("guest=%t number=%d span=[%d,%d)", guest, number, start, end)
	}
}

func TestInvoiceNetDoubleLocalProof(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*boundModule, *boundProcedure, *boundAssignment)
	}{
		{"local-owner", func(m *boundModule, p *boundProcedure, _ *boundAssignment) {
			id := p.operations[0].assignment.target.id
			s := m.symbols[id]
			s.owner = p.result
			m.symbols[id] = s
		}},
		{"local-role", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.right.declaration.role = boundParameterRole
		}},
		{"local-snapshot", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.right.site = syntax.Atom{Text: "fee"}
		}},
		{"correlated-read", func(m *boundModule, p *boundProcedure, a *boundAssignment) {
			other := m.symbols[p.parameters[1]]
			a.value.binary.right.declaration = other.id
			a.association.expression.right.declaration = other.name
		}},
		{"conversion", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.binary.rightConversion.from = "Integer"
		}},
		{"association", func(_ *boundModule, p *boundProcedure, a *boundAssignment) {
			a.association = p.operations[0].assignment.association
		}},
		{"missing-operation", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) {
			p.operations = p.operations[1:]
		}},
		{"missing-source-declaration", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) {
			p := &m.original.module.Items[1]
			p.Body = p.Body[1:]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checked, err := checkRuntime(doubleInput(invoiceNetSource))
			if err != nil || checked.ir == nil || !checked.ir.coverage.complete() || len(checked.ValueAssignments) != 2 {
				t.Fatalf("gaps=%+v error=%v", checked.Gaps, err)
			}
			m := checked.ir
			p := &m.procedures[0]
			tc.mutate(m, p, p.operations[1].assignment)
			requireDoublePreparationRejection(t, m, "InvoiceNet")
		})
	}
}

func TestInvoiceNetDoubleLocalPreassembly(t *testing.T) {
	for _, name := range []string{"related-local-ids", "checked-cycle", "extra-integer-fact"} {
		t.Run(name, func(t *testing.T) {
			text := strings.Replace(invoiceNetSource, "    InvoiceNet =", "    other = fee\n    InvoiceNet =", 1)
			text = strings.Replace(text, "    fee = Round", "    Dim other As Double\n    fee = Round", 1)
			text = strings.Replace(text, "amount - fee", "amount - other", 1)
			r, err := checkRuntime(doubleInput(text))
			if err != nil || r.ir == nil || !r.ir.coverage.complete() || len(r.ValueAssignments) != 3 {
				t.Fatalf("gaps=%+v error=%v", r.Gaps, err)
			}
			m := r.ir
			p := &m.procedures[0]
			fee := p.operations[0].assignment.target.id
			result := p.operations[2].assignment
			switch name {
			case "related-local-ids":
				result.value.binary.right.declaration = fee
				result.association.expression.right.declaration = m.symbols[fee].name
				requireDoublePreparationRejection(t, m, "InvoiceNet")
			case "checked-cycle":
				result.association.expression.right = result.association.expression
			case "extra-integer-fact":
				r.Assignments = append(r.Assignments, Assignment{})
			}
			// Rebuild from the actual Checked inventory, including the
			// changed live association, independently of the retained copy.
			rebuilt := buildBoundModule(m.original.module, &r, m.symbols)
			if rebuilt.coverage.complete() {
				t.Fatal("damaged checked facts produced complete Bound coverage")
			}
		})
	}
}

func TestInvoiceNetDoubleLocalStaticBoundary(t *testing.T) {
	input := doubleInput(invoiceNetSource)
	local, err := Check(input)
	if err != nil {
		t.Fatal(err)
	}
	project, err := NewProjectWithReferenceNames("Invoice", []ModuleInput{
		{Name: "InvoiceFixture", Text: invoiceNetSource, AttributesKnownEmpty: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	multi, err := CheckProject(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []Result{local, multi.Modules[0].Result} {
		if result.moduleNames.complete || len(result.moduleNames.procedures["invoicenet"]) != 0 ||
			len(result.ValueAssignments) != 0 || len(result.Gaps) == 0 {
			t.Fatalf("Double local leaked into static checking: gaps=%+v facts=%+v", result.Gaps, result.ValueAssignments)
		}
	}
	got, err := ExecuteFunction(t.Context(), input, "InvoiceNet", doubleArguments(9, 0.125), 15, ExecutionCheckBasic)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
}
