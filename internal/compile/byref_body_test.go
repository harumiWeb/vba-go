package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestByRefBodyBindings(t *testing.T) {
	for _, mode := range []string{"", "ByRef ", "ByVal "} {
		for _, nl := range []string{"\n", "\r\n"} {
			text := strings.ReplaceAll("' 日本語😀\nOption Explicit\nFunction Calculate("+mode+"a As Long) As Long\nDim x As Long\nA = 1\nx = A\na = x\na = A * 10\nCalculate = a * 10\nEnd Function\n", "\n", nl)
			for _, r := range simpleResults(t, text, true) {
				if len(r.Violations) != 0 || len(r.Assignments) != 1 || len(r.ValueAssignments) != 4 || len(r.ir.procedures[0].operations) != 5 || len(r.ir.coverage.holes) != 0 {
					t.Fatalf("BRB01 body associations missing (%s): %+v", mode, r)
				}
				p := r.ir.procedures[0]
				id := p.parameters[0]
				symbol := r.ir.symbols[id]
				wantMode := syntax.ByRef
				if mode == "ByVal " {
					wantMode = syntax.ByVal
				}
				if id.role != boundParameterRole || symbol.passingMode != wantMode || symbol.passing.Text != strings.TrimSpace(mode) || symbol.typ.Text != "Long" || symbol.owner != p.id {
					t.Fatalf("BRB01 declaration/mode lost: %+v", symbol)
				}
				assertFunctionSite(t, id.declaration, r.ir.source, "a", strings.Index(text, "a As Long"))
				assertFunctionSite(t, symbol.typ.Span, r.ir.source, "Long", strings.Index(text, "a As Long")+len("a As "))
				for _, i := range []int{0, 2, 3} {
					if p.operations[i].assignment.target.id != id || p.operations[i].assignment.target.typ != "Long" {
						t.Fatal("BRB01 writes do not reference parameter declaration")
					}
				}
				assertFunctionSite(t, p.operations[0].assignment.target.site.Span, r.ir.source, "A", strings.Index(text, "A = 1"))
				if p.operations[1].assignment.value.declaration != id || p.operations[4].assignment.target.id != p.result {
					t.Fatal("BRB01 read/result declaration lost")
				}
				for _, i := range []int{3, 4} {
					a := p.operations[i].assignment
					b := a.value.binary
					if a.value.typ != "Long" || b == nil || b.left.declaration != id || b.left.typ != "Long" || b.right.typ != "Integer" || b.operator.Text != "*" || b.leftConversion != (letConversion{"Long", "Long"}) || b.rightConversion != (letConversion{"Integer", "Long"}) {
						t.Fatalf("BRB02 operand types/identity lost: %+v", a)
					}
				}
				read := p.operations[4].assignment.value.binary.left.site
				assertFunctionSite(t, read.Span, r.ir.source, "a", strings.Index(text, "Calculate = a")+len("Calculate = "))
				if wantMode == syntax.ByRef && (slices.Contains(gapCodes(r), "compile.byref-parameter-unverified") || !r.ir.coverage.complete()) {
					t.Fatal("BRB05 runtime storage limitation leaked into static coverage")
				}
			}
		}
	}
}

func TestByRefBodyPlainResultAndMixedParameters(t *testing.T) {
	for _, mode := range []string{"", "ByRef "} {
		text := "Option Explicit\nFunction Calculate(" + mode + "a As Long, ByVal b As Long) As Long\na = b\nb = A\nCalculate = a\nEnd Function\n"
		for _, r := range simpleResults(t, text, true) {
			if len(r.Violations) != 0 || len(r.ValueAssignments) != 3 || len(r.ir.procedures[0].operations) != 3 || len(r.ir.coverage.holes) != 0 {
				t.Fatalf("BRB01 mixed parameter body: assignments=%d gaps=%v", len(r.ValueAssignments), gapCodes(r))
			}
			p := r.ir.procedures[0]
			for i, pair := range [][2]boundID{{p.parameters[0], p.parameters[1]}, {p.parameters[1], p.parameters[0]}, {p.result, p.parameters[0]}} {
				a := p.operations[i].assignment
				if a.target.id != pair[0] || a.value.declaration != pair[1] || a.value.typ != "Long" || a.conversion != (letConversion{"Long", "Long"}) {
					t.Fatalf("BRB01 plain value/location mixed up: %+v", a)
				}
			}
		}
	}
}

func TestByRefBodyProofGates(t *testing.T) {
	for _, tc := range []struct{ params, before, after string }{
		{"a As Long, A As Long", "", ""},
		{"a As Long", "Dim A As Long\n", ""},
		{"a As Long", "", "Dim A As Long\n"},
		{"a As Long", "Const hidden = 1\n", ""},
		{"Optional a As Long", "", ""},
		{"a() As Long", "", ""},
		{"ByRef a As String", "", ""},
		{"ByRef a As UnknownType", "", ""},
		{"ParamArray a() As Variant", "", ""},
		{"Calculate As Long", "", ""},
		{"a As Long", "If Then\n", ""},
	} {
		text := "Option Explicit\nFunction Calculate(" + tc.params + ") As Long\n" + tc.before + "a = 1\nCalculate = a * 10\n" + tc.after + "End Function\n"
		for _, r := range simpleResults(t, text, true) {
			if len(r.Assignments) != 0 || len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 {
				t.Fatalf("BRB03 incomplete binding became fact (%+v): %+v", tc, r)
			}
		}
	}
}

func TestByRefBodyDoesNotForward(t *testing.T) {
	for _, target := range []string{"ByVal ", "ByRef "} {
		text := "Option Explicit\nSub Entry(ByRef a As Long)\na = 1\nCall Provider.Work(a)\nEnd Sub\n"
		p := withReferenceNames(t, nil, ModuleInput{"Consumer", text, true}, ModuleInput{"Provider", "Option Explicit\nSub Work(" + target + "amount As Long)\nEnd Sub\n", true})
		r := p.Modules[0].Result
		if len(r.Assignments) != 1 || len(r.Calls) != 1 || r.Calls[0].ArgumentsChecked || len(r.Calls[0].Arguments) != 0 || len(r.Calls[0].byrefLocals) != 0 || len(r.ir.procedures[0].operations) != 1 || len(r.ir.coverage.holes) != 1 || len(r.Violations) != 0 {
			t.Fatalf("BRB05 forwarded parameter or lost body: %+v", r)
		}
	}
}
