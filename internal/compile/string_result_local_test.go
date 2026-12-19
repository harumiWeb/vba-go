package compile

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func stringLocalText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/string-result-local.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStringLocalResultOriginalStructure(t *testing.T) {
	text := stringLocalText(t)
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if !r.ir.coverage.complete() || len(r.ir.original.stringLocals) != 1 {
			t.Fatalf("source gaps: %+v %+v", r.Gaps, r.Violations)
		}
		p := &r.ir.procedures[0]
		raw := r.ir.original.module.Items[1]
		proof, ok := r.stringLocalSource(raw, raw.Body[2])
		if !ok || proof != r.ir.original.stringLocals[raw.Body[2].Span] || proof.sourceIndex != 2 || proof.index != 1 ||
			proof.result.id != p.result || proof.local.id.role != boundLocalRole || proof.local.id == p.result || proof.formal.id != p.parameters[0] {
			t.Fatalf("source and roles: %+v", proof)
		}
		for _, atom := range []syntax.Atom{proof.result.name, proof.result.typ, proof.formal.name, proof.formal.typ, proof.formal.passing,
			proof.local.name, proof.local.typ, proof.target, proof.nodes[0].site, proof.nodes[1].site, proof.nodes[2].site, proof.nodes[2].operator} {
			lo, hi := atom.Span.Bounds()
			if atom.Span.Source() != r.ir.source || text[lo:hi] != atom.Text {
				t.Fatalf("original atom: %+v", atom)
			}
		}
		a := p.operations[1].assignment
		if a == nil || a.target.id != proof.local.id || a.value.binary == nil || a.value.binary.left.declaration != p.result ||
			!reflect.DeepEqual(*a.association, proof.assignment()) || a.value.binary.leftConversion != (letConversion{"String", "String"}) ||
			a.value.binary.rightConversion != (letConversion{"String", "String"}) {
			t.Fatalf("checked/Bound: %+v", a)
		}
		for i := range r.ir.original.checks.ValueAssignments {
			checked := &r.ir.original.checks.ValueAssignments[i]
			if checked.Span != proof.statement {
				continue
			}
			if checked == a.association || checked.expression == a.association.expression || checked.expression.left == a.association.expression.left ||
				checked.expression.right == a.association.expression.right {
				t.Fatal("independent checked snapshot aliases association")
			}
		}
		other := issue72Checked(t, mode.check, text)
		if other.ir.source == r.ir.source || other.ir.procedures[0].result == p.result {
			t.Fatal("separate parses merged source identities")
		}
		programs, entry, err := prepareCallableModule(r.ir, "Main")
		if err != nil {
			t.Fatal(err)
		}
		ins := programs[entry].Code[1]
		if ins.Op != vm.AssignString || ins.Span != proof.statement || ins.ValueSpan != proof.nodes[2].site.Span || len(ins.Value) != 3 ||
			ins.Value[0].Op != vm.LoadString || ins.Value[0].Location != programs[entry].Result || ins.Location == ins.Value[0].Location ||
			ins.Value[0].Span != proof.nodes[0].site.Span || ins.Value[1].Op != vm.PushString || ins.Value[1].Span != proof.nodes[1].site.Span ||
			ins.Value[2].Op != vm.ConcatString || ins.Value[2].Span != proof.nodes[2].operator.Span {
			t.Fatalf("one result load/concat/local store: %+v", ins)
		}
		t.Logf("mode=%s sourceOrdinal=%d operationOrdinal=%d result=%+v local=%+v statement=%v operator=%v instructions=%+v", mode.name, proof.sourceIndex, proof.index, proof.result.id, proof.local.id, proof.statement, proof.nodes[2].operator.Span, ins)
	}
}

func TestStringLocalResultValuesAndFrames(t *testing.T) {
	base := stringLocalText(t)
	header := "Option Explicit\nPublic Function Main(ByVal row As String) As String\n"
	frame := header + "Main = Decorate(row) & Decorate(\"\")\nEnd Function\nPrivate Function Decorate(ByVal token As String) As String\nDim part As String\nIf Len(token) > 0 Then\nDecorate = Trim$(token)\nEnd If\npart = Decorate & \"!\"\nDecorate = \"reset\"\nDecorate = part\nEnd Function\n"
	for _, mode := range issue72Modes {
		for _, tc := range []struct{ text, row, want string }{
			{base, " A ", "A!"}, {base, "", "!"}, {base, "猫😀", "猫😀!"},
			{strings.Replace(base, `Main & "!"`, `"!" & Main`, 1), "猫😀", "!猫😀"},
			{header + "Dim part As String\npart = Main & row\nMain = part\nEnd Function\n", " A ", " A "},
			{header + "Dim part As String\npart = \"old\"\nMain = Trim$(row)\npart = Main & part\nMain = part\nEnd Function\n", " A ", "Aold"},
			{header + "Dim part As String\npart = \"old\"\nMain = Trim$(row)\npart = part & Main\nMain = part\nEnd Function\n", "猫😀", "old猫😀"},
			{header + "Dim part As String\nDim peer As String\npeer = \"P\"\nMain = Trim$(row)\npart = Main & peer\nMain = part\nEnd Function\n", " A ", "AP"},
			{strings.Replace(base, "Main = part", "part = part & \"?\"\nMain = Main & part", 1), " A ", "resetA!?"},
			{frame, " A ", "A!!"}, {frame, "", "!!"},
			// This exact former Issue71 boundary is now the finite direct local route.
			{issue71Header + "Dim token As String\ntoken = Normalize & row\nNormalize = token\nEnd Function\n", "AB", "AB"},
		} {
			entry := "Main"
			if strings.Contains(tc.text, "Public Function Normalize") {
				entry = "Normalize"
			}
			got, err := ExecuteFunction(t.Context(), issue72Input(tc.text), entry, issue72Args(tc.row), 100000, mode.mode)
			if err != nil || got.Value != (ExecutionValue{Type: "String", String: tc.want}) {
				t.Fatalf("%s %q: %+v %v want %q\n%s", mode.name, tc.row, got, err, tc.want, tc.text)
			}
		}
	}
}

func TestStringLocalResultNormalSourceBoundaries(t *testing.T) {
	base := stringLocalText(t)
	for name, text := range map[string]string{
		"group-leaf":      strings.Replace(base, `Main & "!"`, `(Main) & "!"`, 1),
		"group-root":      strings.Replace(base, `Main & "!"`, `(Main & "!")`, 1),
		"two-result":      strings.Replace(base, `Main & "!"`, `Main & Main`, 1),
		"chain":           strings.Replace(base, `Main & "!"`, `"[" & Main & "]"`, 1),
		"bare-copy":       strings.Replace(base, `Main & "!"`, `Main`, 1),
		"late-local":      strings.Replace(base, "Dim part As String\nMain = Trim$(row)\npart = Main & \"!\"", "Main = Trim$(row)\npart = Main & \"!\"\nDim part As String", 1),
		"late-duplicate":  strings.Replace(base, "End Function", "Dim PART As String\nEnd Function", 1),
		"late-array":      strings.Replace(base, "End Function", "Dim PART() As String\nEnd Function", 1),
		"formal-conflict": strings.Replace(base, "End Function", "Dim ROW As String\nEnd Function", 1),
		"unknown-scope":   strings.Replace(base, "Dim part As String", "Dim part As String\nDim unknown", 1),
		"owner":           strings.Replace(base, `part = Main & "!"`, `part = Peer & "!"`, 1) + "Private Function Peer(ByVal token As String) As String\nPeer = token\nEnd Function\n",
		"child":           strings.Replace(base, `part = Main & "!"`, "If Len(row) > 0 Then\npart = Main & \"!\"\nEnd If", 1),
		"other-type":      strings.Replace(base, "Dim part As String", "Dim part As Long", 1),
		"byref":           strings.Replace(base, "ByVal row", "ByRef row", 1),
		"implicit-byref":  strings.Replace(base, "ByVal row", "row", 1),
		"optional":        strings.Replace(base, "ByVal row", "Optional ByVal row", 1),
		"two-formal":      strings.Replace(base, "row As String)", "row As String, ByVal peer As String)", 1),
	} {
		t.Run(name, func(t *testing.T) {
			for _, mode := range issue72Modes {
				r := issue72Checked(t, mode.check, text)
				if len(r.ir.original.stringLocals) != 0 {
					t.Fatalf("out-of-slice source witness: %+v", r.ir.original.stringLocals)
				}
				got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("A"), 100000, mode.mode)
				if err == nil || got.Value.Type != "" {
					t.Fatalf("out-of-slice accepted: %+v %v", got, err)
				}
			}
		})
	}
}

func TestStringLocalResultUTF16BudgetAndCancellation(t *testing.T) {
	text := "Option Explicit\nPublic Function Main(ByVal row As String) As String\nDim part As String\npart = Main & row\nMain = part\nEnd Function\n"
	// Candidate lowering: 3 ByVal units; local statement/load/load/concat=4,
	// concat copy=3 and local-store copy=3; return statement/load/store=5;
	// UTF-16 result encoding costs 2*3+7=13. Total=31. These are not language constants.
	for _, mode := range issue72Modes {
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), 31, mode.mode)
		if err != nil || got.Value != (ExecutionValue{Type: "String", String: "猫😀"}) || got.Instructions != 31 {
			t.Fatalf("candidate resource accounting: %+v %v", got, err)
		}
		for _, budget := range []uint64{7, 8, 9, 10, 11, 12} {
			got, err = ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), budget, mode.mode)
			ee := issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget, 0)
			want := "&"
			start := strings.Index(text, "&")
			if budget >= 10 {
				want = "part = Main & row"
				start = strings.Index(text, want)
			}
			issue70Site(t, ee.Span, text, want, start)
			ctx, cancel := context.WithCancel(t.Context())
			current := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: int(budget) + 3}
			got, err = ExecuteFunction(current, issue72Input(text), "Main", issue72Args("猫😀"), 100000, mode.mode)
			cancel()
			ee = issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
			if !errors.Is(err, context.Canceled) {
				t.Fatal("lost context cancellation cause")
			}
			issue70Site(t, ee.Span, text, want, start)
			t.Logf("mode=%s budget=%d cancellationCheck=%d site=%s span=%v", mode.name, budget, budget+3, want, ee.Span)
		}
	}
}
