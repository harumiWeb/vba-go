package compile

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestTrimActualUTF16BudgetAndCancellation(t *testing.T) {
	text := trimActualText(t)
	// Candidate's own normal lowering: entry ByVal3, statement/call/load/Trim4,
	// Trim endpoint scan2 and result copy3, helper ByVal3, body/load/Len3 = 18.
	// Long stores have no post-RHS copy charge; their statement tick is before RHS.
	for _, mode := range issue72Modes {
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), 18, mode.mode)
		if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: 3}) || got.Instructions != 18 {
			t.Fatalf("candidate's own charge: %+v %v", got, err)
		}
		for _, budget := range []uint64{3, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17} {
			want := "Trim$(row)"
			switch {
			case budget == 3:
				want = "Main = WidthOf(Trim$(row))"
			case budget >= 12 && budget <= 14:
				want = "WidthOf(Trim$(row))"
			case budget == 15:
				want = "WidthOf = Len(token)"
			case budget == 16:
				want = "token"
			case budget == 17:
				want = "Len(token)"
			}
			start := strings.Index(text, want)
			if budget == 16 {
				start = strings.LastIndex(text, "token")
			}
			got, err = ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), budget, mode.mode)
			ee := issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget, 0)
			issue70Site(t, ee.Span, text, want, start)
			ctx, cancel := context.WithCancel(t.Context())
			hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: int(budget) + 3}
			got, err = ExecuteFunction(hook, issue72Input(text), "Main", issue72Args("猫😀"), 100000, mode.mode)
			cancel()
			ee = issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
			if !errors.Is(err, context.Canceled) {
				t.Fatal("lost cancellation cause")
			}
			issue70Site(t, ee.Span, text, want, start)
			t.Logf("mode=%s budget=%d cancelCheck=%d site=%s span=%v", mode.name, budget, budget+3, want, ee.Span)
		}
	}
}

func trimActualText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/trim-actual.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTrimActualOriginalStructure(t *testing.T) {
	text := trimActualText(t)
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		m := r.ir
		if !m.coverage.complete() || len(m.original.trimActuals) != 1 {
			raw := m.original.module.Items[1].Body[0]
			t.Fatalf("mode=%s gaps=%+v violations=%+v raw=%+v expr=%+v inner=%+v", mode.name, r.Gaps, r.Violations, raw, raw.Expression.Arguments[0].Expression, raw.Expression.Arguments[0].Expression.Call)
		}
		caller, helper := &m.procedures[0], &m.procedures[1]
		raw := m.original.module.Items[1]
		p, ok := r.trimActualSource(raw, *raw.Body[0].Expression)
		if !ok || p != m.original.trimActuals[raw.Body[0].Span] || p.sourceIndex != 0 || p.index != 0 ||
			p.owner.id != caller.id || p.helper.id != helper.id || p.formal.id != helper.parameters[0] ||
			p.destination.id != caller.result || p.leafDeclaration.id != caller.parameters[0] ||
			p.formal.id == p.leafDeclaration.id || helper.result == p.formal.id || caller.result == helper.result {
			t.Fatalf("independent source roles: %+v", p)
		}
		for _, atom := range []syntax.Atom{p.owner.name, p.owner.typ, p.helper.name, p.helper.typ, p.formal.name, p.formal.typ, p.formal.passing, p.target, p.value, p.member, p.actual, p.trim, p.leaf, p.leafDeclaration.name} {
			lo, hi := atom.Span.Bounds()
			if atom.Span.Source() != m.source || text[lo:hi] != atom.Text {
				t.Fatalf("source atom: %+v", atom)
			}
		}
		a := caller.operations[0].assignment
		if a == nil || a.value.call == nil || !p.matchesCall(p.assignmentCall(a.association)) {
			t.Fatal("missing checked/Bound association")
		}
		c := a.value.call
		if len(c.arguments) != 1 || c.arguments[0].formalIndex != 0 || c.arguments[0].passingMode != syntax.ByVal ||
			c.arguments[0].value.intrinsic != intrinsic.TrimString || len(c.arguments[0].value.arguments) != 1 ||
			c.arguments[0].value.arguments[0].declaration != p.leafDeclaration.id {
			t.Fatalf("typed bound actual: %+v", c)
		}
		for i := range m.original.checks.ValueAssignments {
			saved := &m.original.checks.ValueAssignments[i]
			if saved.Span != p.statement {
				continue
			}
			left, right := p.assignmentCall(saved), p.assignmentCall(a.association)
			if saved == a.association || left == right || left.Arguments[0].expression == right.Arguments[0].expression ||
				left.Arguments[0].expression.arguments[0] == right.Arguments[0].expression.arguments[0] || !reflect.DeepEqual(left, right) {
				t.Fatal("retained checked expression aliases Bound association")
			}
		}
		other := issue72Checked(t, mode.check, text)
		if other.ir.source == m.source || other.ir.procedures[0].result == caller.result {
			t.Fatal("independent source snapshots merged")
		}
		programs, entry, err := prepareCallableModule(m, "Main")
		if err != nil {
			t.Fatal(err)
		}
		store := programs[entry].Code[0]
		if store.Op != vm.AssignLong || store.Span != p.statement || len(store.Value) != 1 || store.Value[0].Op != vm.CallFunction {
			t.Fatalf("one Long store and call: %+v", store)
		}
		call := store.Value[0]
		if call.Span != p.value.Span || len(call.Arguments) != 1 || !reflect.DeepEqual(call.ArgumentParameters, []uint32{0}) ||
			len(call.Arguments[0]) != 2 || call.Arguments[0][0].Op != vm.LoadString || call.Arguments[0][0].Span != p.leaf.Span ||
			call.Arguments[0][1].Op != vm.CallIntrinsic || call.Arguments[0][1].Intrinsic != intrinsic.TrimString || call.Arguments[0][1].Span != p.actual.Span {
			t.Fatalf("one Trim evaluation in one actual: %+v", call)
		}
		callee := programs[call.CallTarget]
		if len(callee.Parameters) != 1 || callee.Parameters[0] == callee.Result || callee.ByRef[0] ||
			callee.Slots[callee.Parameters[0]].Kind != vm.ValueKindString || callee.Slots[callee.Result].Kind != vm.ValueKindLong {
			t.Fatalf("distinct typed frame: %+v", callee)
		}
		t.Logf("mode=%s sourceOrdinal=%d operationOrdinal=%d call=%v actual=%v leaf=%v prepared=%+v", mode.name, p.sourceIndex, p.index, p.value.Span, p.actual.Span, p.leaf.Span, store)
	}
}

func TestTrimActualValuesAndEdges(t *testing.T) {
	base := trimActualText(t)
	local := strings.Replace(base, "Main = WidthOf(Trim$(row))", "Dim part As String\nDim width As Long\npart = Trim$(row)\nwidth = WidthOf(Trim$(part))\nMain = width", 1)
	edges := strings.Replace(base, "Main = WidthOf(Trim$(row))", "Dim width As Long\nwidth = WidthOf(row)\nMain = WidthOf(Trim$(row))", 1)
	for _, mode := range issue72Modes {
		for _, text := range []string{base, local, edges} {
			for _, tc := range []struct {
				arg  string
				want int32
			}{{" A ", 1}, {"", 0}, {" 猫😀 ", 3}} {
				got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(tc.arg), 100000, mode.mode)
				if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: tc.want}) {
					t.Fatalf("mode=%s %q: %+v %v\n%s", mode.name, tc.arg, got, err, text)
				}
			}
		}
	}
}

func TestTrimActualLocalAndEachEdgeStructure(t *testing.T) {
	base := trimActualText(t)
	local := strings.Replace(base, "Main = WidthOf(Trim$(row))", "Dim part As String\nDim width As Long\npart = Trim$(row)\nwidth = WidthOf(Trim$(part))\nMain = width", 1)
	edges := strings.Replace(base, "Main = WidthOf(Trim$(row))", "Dim width As Long\nwidth = WidthOf(row)\nMain = WidthOf(Trim$(row))", 1)
	for _, mode := range issue72Modes {
		for _, text := range []string{local, edges} {
			r := issue72Checked(t, mode.check, text)
			m, caller := r.ir, &r.ir.procedures[0]
			if !m.coverage.complete() || len(m.original.trimActuals) != 1 {
				t.Fatalf("incomplete: %+v %+v", r.Gaps, r.Violations)
			}
			for _, p := range m.original.trimActuals {
				if p.index != 1 || p.formal.id == p.leafDeclaration.id || p.destination.id == p.formal.id {
					t.Fatalf("ordinals/owners: %+v", p)
				}
				if text == local && (p.sourceIndex != 3 || p.leafDeclaration.id.role != boundLocalRole || p.destination.id.role != boundLocalRole || p.destination.id == caller.result || p.destination.id == p.leafDeclaration.id) {
					t.Fatalf("distinct locals: %+v", p)
				}
				if text == edges && (p.sourceIndex != 2 || len(r.Calls) != 2 || !r.Calls[0].ArgumentsChecked || r.Calls[0].trimStatement.HasLocation() || !r.Calls[1].ArgumentsChecked || r.Calls[1].trimStatement != p.statement) {
					t.Fatalf("each invocation edge: %+v", r.Calls)
				}
			}
			if _, _, err := prepareCallableModule(m, "Main"); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestTrimActualLiteralOriginalStructure(t *testing.T) {
	for _, tc := range []struct {
		literal string
		want    int32
	}{{`" 猫😀 "`, 3}, {`""`, 0}, {`" A "`, 1}} {
		text := strings.Replace(trimActualText(t), "Trim$(row)", "Trim$("+tc.literal+")", 1)
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, text)
			if !r.ir.coverage.complete() || len(r.ir.original.trimActuals) != 1 {
				raw := r.ir.original.module.Items[1].Body[0].Expression.Arguments[0].Expression
				t.Fatalf("literal gaps: %+v %+v raw=%+v inner=%+v leaf=%+v", r.Gaps, r.Violations, raw, raw.Call, raw.Call.Arguments[0])
			}
			for _, p := range r.ir.original.trimActuals {
				if p.leafKind != syntax.StringExpression || p.leaf.Text != tc.literal || p.leafDeclaration != (longLocalDeclaration{}) || p.arrayCandidate {
					t.Fatalf("literal source witness: %+v", p)
				}
			}
			got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("unused"), 100000, mode.mode)
			if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: tc.want}) {
				t.Fatalf("literal %s: %+v %v", tc.literal, got, err)
			}
		}
	}
}

func TestTrimActualWithExistingNamedCall(t *testing.T) {
	text := "Option Explicit\nPublic Function Main(ByVal row As String) As Long\nDim width As Long\nwidth = WidthOf(Trim$(row))\nMain = EchoCount(token:=row, count:=width)\nEnd Function\nPrivate Function WidthOf(ByVal token As String) As Long\nWidthOf = Len(token)\nEnd Function\nPrivate Function EchoCount(ByVal token As String, ByVal count As Long) As Long\nEchoCount = count\nEnd Function\n"
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if !r.ir.coverage.complete() || len(r.Calls) != 2 || len(r.ir.original.checks.Calls) != 2 {
			t.Fatalf("combined normal calls: %+v %+v", r.Gaps, r.Violations)
		}
		for i := range r.Calls {
			original, retained := &r.Calls[i], &r.ir.original.checks.Calls[i]
			if len(original.Arguments) == 0 || !reflect.DeepEqual(original, retained) || &original.Arguments[0] == &retained.Arguments[0] || &original.associations[0] == &retained.associations[0] {
				t.Fatal("new retention replaced existing independent named-call evidence")
			}
		}
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(" 猫😀 "), 100000, mode.mode)
		if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: 3}) {
			t.Fatalf("combined normal calls: %+v %v", got, err)
		}
	}
}

func TestTrimActualNormalSourceBoundaries(t *testing.T) {
	base := trimActualText(t)
	for name, text := range map[string]string{
		"group-leaf":       strings.Replace(base, "Trim$(row)", "Trim$((row))", 1),
		"group-actual":     strings.Replace(base, "Trim$(row)", "(Trim$(row))", 1),
		"concat-leaf":      strings.Replace(base, "Trim$(row)", `Trim$(row & "")`, 1),
		"other-intrinsic":  strings.Replace(base, "Trim$(row)", "Left$(row, 1)", 1),
		"Len-actual":       strings.Replace(base, "Trim$(row)", "Len(row)", 1),
		"named-actual":     strings.Replace(base, "WidthOf(Trim$(row))", "WidthOf(token:=Trim$(row))", 1),
		"inner-named":      strings.Replace(base, "Trim$(row)", "Trim$(string:=row)", 1),
		"public-helper":    strings.Replace(base, "Private Function WidthOf", "Public Function WidthOf", 1),
		"ByRef":            strings.Replace(base, "ByVal token", "ByRef token", 1),
		"formal-write":     strings.Replace(base, "WidthOf = Len(token)", "token = \"changed\"\nWidthOf = Len(token)", 1),
		"callee-shadow":    strings.Replace(base, "Main = WidthOf", "Dim WidthOf As Long\nMain = WidthOf", 1),
		"intrinsic-shadow": strings.Replace(base, "Main = WidthOf", "Dim Trim As String\nMain = WidthOf", 1),
		"later-array":      strings.Replace(base, "End Function", "Dim RoW() As String\nEnd Function", 1),
		"child":            strings.Replace(base, "Main = WidthOf(Trim$(row))", "If Len(row) > 0 Then\nMain = WidthOf(Trim$(row))\nEnd If", 1),
	} {
		t.Run(name, func(t *testing.T) {
			for _, mode := range issue72Modes {
				got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(" A "), 100000, mode.mode)
				if err == nil || got.Value.Type != "" {
					t.Fatalf("out-of-slice accepted: %+v %v", got, err)
				}
			}
		})
	}
}
