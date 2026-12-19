package compile

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// DL02/06: expectations precede implementation in m1-long-literal-expectations.md.
func TestDecimalLongLocalAssignment(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int32
	}{
		{"32768", 32768}, {"32769", 32769}, {"2147483645", 2147483645},
		{"2147483646", 2147483646}, {"00032768", 32768},
	} {
		for _, nl := range []string{"\n", "\r\n"} {
			text := "\ufeff" + strings.ReplaceAll(body("' 日本語😀\nDim amount As lOnG\nAMOUNT = "+tc.text+"\n"), "\n", nl)
			p := projectChecked(t, ModuleInput{"Sample", text, true})
			for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
				if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.Assignments) != 0 || len(r.ValueAssignments) != 1 || !r.ir.coverage.complete() {
					t.Fatalf("DL02 %s: %+v", tc.text, r)
				}
				a := r.ValueAssignments[0]
				op := r.ir.procedures[0].operations[0].assignment
				if a.longLiteral == nil || *a.longLiteral != tc.want || a.SourceType != "Long" || a.Value.Text != tc.text || a.SourceDeclaration.Span.HasLocation() || a.Call != nil || a.FunctionResult || op == nil || op.association != &r.ValueAssignments[0] || op.integer != nil || op.value.typ != "Long" || op.target.typ != "Long" || op.conversion != (letConversion{"Long", "Long"}) || op.value.site != a.Value || op.target.site != a.Target || op.target.id != (boundID{a.Declaration.Span, boundLocalRole}) {
					t.Fatalf("DL02 value/type/association lost: %+v %+v", a, op)
				}
				if a.Declaration.Text != "amount" || a.Target.Text != "AMOUNT" || a.TargetType.Text != "lOnG" || r.ir.symbols[op.target.id].typ != a.TargetType {
					t.Fatal("DL06 declaration/type spelling lost")
				}
				for _, atom := range []syntax.Atom{a.Target, a.Declaration, a.TargetType, a.Value} {
					start, end := atom.Span.Bounds()
					if atom.Span.Source() != r.ir.source || text[start:end] != atom.Text {
						t.Fatal("DL06 detached original positions lost")
					}
				}
				start, end := a.Value.Span.Bounds()
				if start != strings.Index(text, "AMOUNT = ")+len("AMOUNT = ") || end-start != len(tc.text) {
					t.Fatal("DL06 exact token span lost")
				}
			}
		}
	}
}

func TestDecimalLongKeepsSmallIntegerEvidence(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int16
	}{{"32766", 32766}, {"32767", 32767}} {
		r := checked(t, body("Dim n As Long\nn = "+tc.text+"\n"))
		if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.Assignments) != 1 || len(r.ValueAssignments) != 0 || r.Assignments[0].Integer != tc.want {
			t.Fatalf("DL01 original Integer fact changed: %+v", r)
		}
		op := r.ir.procedures[0].operations[0].assignment
		if op.integer != &r.Assignments[0] || op.value.typ != "Integer" || op.target.typ != "Long" || op.value.site.Text != tc.text {
			t.Fatal("DL01 Integer to Long source evidence lost")
		}
	}
}

func TestDecimalLongLocalPending(t *testing.T) {
	for _, statements := range []string{
		"Dim n As Long\nn = 2147483647\n", "Dim n As Long\nn = 2147483648\n",
		"Dim n As Long\nn = 999999999999999999999999999999\n",
		"Dim n As Long\nn = 4295000064\n", // A uint32 wrap must not become 32768.
		"Dim n As Long\nn = 32768&\n", "Dim n As Long\nn = -32768\n",
		"Dim n As Long\nn = &H8000\n", "Dim n As Long\nn = &O100000\n",
		"Dim n As Long\nn = 32768.0\n", "Dim n As Long\nn = (32768)\n",
		"Dim n As Long\nn = 32768 + 1\n", "Dim n As String\nn = 32768\n",
		"Dim n As Boolean\nn = 32768\n", "n = 32768\nDim n As Long\n",
		"Dim n As Long\nn = 32768\nDim N As Long\n",
		"Dim n As Long\nDim N As Long\nn = 32768\n",
		"Dim n As Long\nDim unknown\nn = 32768\n",
		"Dim n As Long\nIf True Then\nn = 32768\nEnd If\n",
		"Dim n As Long\nFor n = 1 To 2\nn = 32768\nNext n\n",
	} {
		for _, r := range []Result{checked(t, body(statements)), projectChecked(t, ModuleInput{"Sample", body(statements), true}).Modules[0].Result} {
			if len(r.Gaps) == 0 || r.ir.coverage.complete() {
				t.Fatalf("DL03/04/05 pending coverage lost: %s %+v", statements, r)
			}
			for _, a := range r.ValueAssignments {
				if a.longLiteral != nil {
					t.Fatalf("DL04/05 emitted Long fact outside scope: %s", statements)
				}
			}
			if !strings.Contains(statements, "Dim N As Long") && len(r.Violations) != 0 {
				t.Fatalf("DL03/04 invented violation: %s %+v", statements, r.Violations)
			}
			if strings.Contains(statements, "Dim N As Long") && (len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-local" || !r.Violations[0].Previous.HasLocation()) {
				t.Fatal("DL05 independent duplicate evidence lost")
			}
		}
	}
	for _, text := range []string{
		"Option Explicit\nSub Work(ByVal n As Long)\nn = 32768\nEnd Sub\n",
		"Option Explicit\nSub Work(ByRef n As Long)\nn = 32768\nEnd Sub\n",
		"Option Explicit\nSub Work(ByVal n As Long)\nDim n As Long\nn = 32768\nEnd Sub\n",
		"Option Explicit\nDim n As Long\nSub Work()\nn = 32768\nEnd Sub\n",
		"Option Explicit\nFunction Work() As Long\nWork = 32768\nEnd Function\n",
		"Option Explicit\nSub Work(ByVal n As Long)\nEnd Sub\nSub Caller()\nCall Work(32768)\nEnd Sub\n",
		"Option Explicit\nSub Work(Optional ByVal n As Long = 32768)\nEnd Sub\n",
	} {
		r := projectChecked(t, ModuleInput{"Sample", text, true}).Modules[0].Result
		if len(r.Gaps) == 0 {
			t.Fatalf("DL04 scope expanded: %s", text)
		}
		for _, a := range r.ValueAssignments {
			if a.longLiteral != nil {
				t.Fatalf("DL04 target scope expanded: %s", text)
			}
		}
	}
}
