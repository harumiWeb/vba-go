package compile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func stringChainFixture(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/string-result-chain.bas")
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 168 || fmt.Sprintf("%x", sha256.Sum256(raw)) != "5104a756c94f3a6aff81c0ec159a264658405bcd569219da31b295f13d76f8ad" {
		t.Fatal("original UTF-8/LF example changed")
	}
	return string(raw)
}

func TestStringResultChainValues(t *testing.T) {
	fixture := stringChainFixture(t)
	for _, tc := range []struct{ text, entry, input, want string }{
		{fixture, "TagRow", " A B ", "[A B]"}, {fixture, "TagRow", "", "[]"},
		{fixture, "TagRow", " 日本😀 ", "[日本😀]"}, {fixture, "TagRow", " ÁB ", "[ÁB]"},
		{fixture, "TagRow", " A\"B ", "[A\"B]"},
		{issue71Header + "Normalize = Normalize & row & \"!\"\nEnd Function\n", "Normalize", "😀", "😀!"},
		// These exact direct forms were the two saved chain exclusions.
		{issue71Header + "Normalize = Normalize & row & \"!\"\nEnd Function\n", "Normalize", "AB", "AB!"},
		{issue71Header + "Normalize = row & Normalize & \"!\"\nEnd Function\n", "Normalize", "AB", "AB!"},
		{issue71Header + "Normalize = row & \"!\" & Normalize\nEnd Function\n", "Normalize", "AB", "AB!"},
		{issue71Header + "Dim token As String\ntoken = Trim$(row)\nNormalize = \"X\"\nNormalize = token & Normalize & row\nEnd Function\n", "Normalize", " AB ", "ABX AB "},
		{issue71Header + "Normalize = Decorate(row) & Decorate(\"\")\nEnd Function\nPrivate Function Decorate(ByVal part As String) As String\nDecorate = Trim$(part)\npart = \"changed\"\nDecorate = \"[\" & Decorate & \"]\"\nEnd Function\n", "Normalize", " AB ", "[AB][]"},
		// A valid existing single & remains valid in a selected child.
		{issue71Header + "If row = \"A\" Then\nNormalize = Normalize & row\nEnd If\nNormalize = \"[\" & Normalize & \"]\"\nEnd Function\n", "Normalize", "A", "[A]"},
	} {
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := issue71Run(t.Context(), tc.text, tc.entry, tc.input, 100000, mode)
			if err != nil || got.Value != (ExecutionValue{Type: "String", String: tc.want}) {
				t.Fatalf("mode %d input %q: %+v %v want %q\n%s", mode, tc.input, got, err, tc.want, tc.text)
			}
		}
	}
}

func TestStringResultChainStructure(t *testing.T) {
	for _, rhs := range []string{"Normalize & row & \"!\"", "row & Normalize & \"!\"", "row & \"!\" & Normalize"} {
		text := issue71Header + "Normalize = " + rhs + "\nEnd Function\n"
		for _, r := range issue69Checks(t, text) {
			m := r.ir
			if !m.coverage.complete() || len(m.procedures) != 1 || len(m.procedures[0].stringChains) != 1 {
				t.Fatalf("missing chain: %+v", r)
			}
			p := &m.procedures[0]
			a := p.operations[0].assignment
			proof := p.stringChains[0]
			var raw *syntax.Expression
			for _, proc := range m.original.module.Items {
				if proc.Kind == syntax.Function {
					raw = proc.Body[0].Arithmetic
				}
			}
			if raw == nil || raw.Kind != syntax.BinaryExpression || raw.Left == nil || raw.Left.Kind != syntax.BinaryExpression || raw.Right == nil {
				t.Fatal("not left-associated")
			}
			checked := a.association.expression
			original := m.original.checks.ValueAssignments[0].expression
			facts := [5]*checkedExpression{checked.left.left, checked.left.right, checked.left, checked.right, checked}
			retained := [5]*checkedExpression{original.left.left, original.left.right, original.left, original.right, original}
			nodes := [5]*syntax.Expression{raw.Left.Left, raw.Left.Right, raw.Left, raw.Right, raw}
			reads := 0
			for i, node := range nodes {
				if node == nil || facts[i] == nil || facts[i] == retained[i] || facts[i].site != node.Site || proof.nodes[i].site != node.Site || facts[i].typ != "String" {
					t.Fatalf("node %d lacks independent source identity", i)
				}
				if i == 2 || i == 4 {
					if node.Operator.Text != "&" || facts[i].operator != node.Operator {
						t.Fatal("lost original operator")
					}
				} else if node.Left != nil || node.Right != nil {
					t.Fatal("extra leaf structure")
				}
				if facts[i].result != (boundID{}) {
					reads++
					if facts[i].result != p.result || proof.nodes[i].decl.id != p.result || facts[i].declaration != m.symbols[p.result].name {
						t.Fatal("wrong owning result")
					}
				}
			}
			if reads != 1 || !proof.valid(m, a) {
				t.Fatal("wrong result read count or identities")
			}
			programs, entry, err := prepareCallableModule(m, "Normalize")
			if err != nil {
				t.Fatal(err)
			}
			program := programs[entry]
			if len(program.Code) != 1 {
				t.Fatal("wrong store count")
			}
			code := program.Code[0]
			if code.Op != vm.AssignString || code.Location != program.Result || len(code.Value) != 5 {
				t.Fatalf("wrong lowering: %+v", code)
			}
			loads, concats := 0, 0
			for i, instruction := range code.Value {
				if instruction.Op == vm.LoadString && instruction.Location == program.Result {
					loads++
				}
				if instruction.Op == vm.ConcatString {
					concats++
					if i != 2 && i != 4 {
						t.Fatal("flattened/reordered concatenation")
					}
					if instruction.Span != nodes[i].Operator.Span {
						t.Fatal("operator span changed")
					}
				}
			}
			if loads != 1 || concats != 2 || code.ValueSpan != raw.Site.Span || program.Result == program.Parameters[0] {
				t.Fatal("wrong load/copy/store/frame")
			}
		}
	}
	for _, r := range issue69Checks(t, stringChainFixture(t)) {
		programs, entry, err := prepareCallableModule(r.ir, "TagRow")
		if err != nil {
			t.Fatal(err)
		}
		code := programs[entry].Code[2]
		for _, tc := range []struct{ i, start, end int }{{2, 140, 141}, {4, 149, 150}} {
			lo, hi := code.Value[tc.i].Span.Bounds()
			if lo != tc.start || hi != tc.end {
				t.Fatalf("original operator %d: [%d,%d)", tc.i, lo, hi)
			}
		}
	}
}

func TestStringResultReadsKeepTheirOperandLocations(t *testing.T) {
	text := issue71Header + `Dim part As String
part = "L"
Normalize = "X"
If Len(row) > 0 Then
Normalize = part & Normalize
End If
Normalize = row & Normalize & ROW
part = part & Normalize
Normalize = part
End Function
`
	for _, mode := range issue72Modes {
		t.Run(mode.name, func(t *testing.T) {
			r := issue72Checked(t, mode.check, text)
			if !r.ir.coverage.complete() {
				t.Fatalf("source not covered: %+v", r.ir.coverage)
			}
			p := &r.ir.procedures[0]
			child := p.operations[2].branch.then[0].assignment
			chain := p.operations[3].assignment
			local := p.operations[4].assignment
			part := local.target.id
			formal := p.parameters[0]
			inner := chain.value.binary.left.binary
			for _, read := range []struct {
				value boundValue
				id    boundID
				use   string
			}{
				{child.value.binary.left, part, "part"},
				{child.value.binary.right, p.result, "Normalize"},
				{inner.left, formal, "row"},
				{inner.right, p.result, "Normalize"},
				{chain.value.binary.right, formal, "ROW"},
				{local.value.binary.left, part, "part"},
				{local.value.binary.right, p.result, "Normalize"},
			} {
				lo, hi := read.value.site.Span.Bounds()
				if read.value.declaration != read.id || read.value.typ != "String" ||
					read.value.site.Span.Source() != r.ir.source || text[lo:hi] != read.use {
					t.Fatalf("read %q: %+v", read.use, read.value)
				}
			}
			if inner.left.site.Span == chain.value.binary.right.site.Span ||
				child.value.binary.left.site.Span == local.value.binary.left.site.Span {
				t.Fatal("distinct uses of one declaration share a location")
			}
			got, err := issue71Run(t.Context(), text, "Normalize", "猫😀", 100000, mode.mode)
			if err != nil || got.Value != (ExecutionValue{Type: "String", String: "L猫😀LX猫😀"}) {
				t.Fatalf("old local and both formal reads: %+v %v", got, err)
			}
		})
	}
}

func TestStringResultChainExcludedSources(t *testing.T) {
	for _, body := range []string{
		"Normalize = Normalize & row & \"!\" & \"?\"", "Normalize = (Normalize & row) & \"!\"", "Normalize = Normalize & (row & \"!\")",
		"Normalize = Normalize & Normalize & row", "Normalize = Normalize & Trim$(row) & \"!\"", "Normalize = Normalize & 1 & row",
		"Normalize = Results.Normalize & row & \"!\"", "Normalize = Normalize() & row & \"!\"",
		"Dim token As String\ntoken = Normalize & row & \"!\"\nNormalize = token",
		"Normalize = Normalize & later & \"!\"\nDim later As String",
		"If row = \"A\" Then\nNormalize = Normalize & row & \"!\"\nEnd If",
		"Dim Normalize(0 To 1) As String\nNormalize = Normalize & row & \"!\"",
	} {
		text := issue71Header + body + "\nEnd Function\n"
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := issue71Run(t.Context(), text, "Normalize", "A", 100000, mode)
			if err == nil {
				t.Fatalf("excluded source ran: %+v\n%s", got, text)
			}
		}
	}
}

func TestStringResultChainCopyLimits(t *testing.T) {
	const stmt = "Normalize = Normalize & row & \"!\""
	const rhs = "Normalize & row & \"!\""
	text := issue71Header + stmt + "\nEnd Function\n"
	inner := strings.Index(text, "&")
	outer := strings.LastIndex(text, "&")
	// Current VM accounting for two input UTF-16 units: clone 2, statement 1,
	// loads 2, inner operation+copy 3, literal+copy 2, outer operation+copy 4,
	// store copy 3 = 17. Output charges 2*3 units + 5 UTF-8 bytes = 11.
	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		for _, tc := range []struct {
			budget uint64
			site   string
			start  int
		}{{7, "&", inner}, {13, "&", outer}, {16, stmt, len(issue71Header)}, {17, rhs, strings.Index(text, rhs)}, {27, rhs, strings.Index(text, rhs)}} {
			got, err := issue71Run(t.Context(), text, "Normalize", "😀", tc.budget, mode)
			span := issue69Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget)
			issue70Site(t, span, text, tc.site, tc.start)
			t.Logf("budget %d -> %s at %v", tc.budget, ExecutionBudget, span)
		}
		got, err := issue71Run(t.Context(), text, "Normalize", "😀", 28, mode)
		if err != nil || got.Value.String != "😀!" || got.Instructions != 28 {
			t.Fatalf("exact charge: %+v %v", got, err)
		}
		for _, tc := range []struct {
			check int
			site  string
			start int
		}{{9, "&", inner}, {14, "&", outer}, {17, stmt, len(issue71Header)}, {20, rhs, strings.Index(text, rhs)}} {
			ctx, cancel := context.WithCancel(t.Context())
			hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: tc.check}
			got, err := issue71Run(hook, text, "Normalize", "😀", 28, mode)
			cancel()
			var failure *ExecutionError
			if !errors.As(err, &failure) || failure.Code != ExecutionCancelled {
				t.Fatalf("cancel %d: %+v %v", tc.check, got, err)
			}
			issue70Site(t, failure.Span, text, tc.site, tc.start)
			t.Logf("cancel check %d -> %v", tc.check, failure.Span)
		}
	}
}
