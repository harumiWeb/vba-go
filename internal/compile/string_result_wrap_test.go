package compile

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const stringWrapHeader = "Option Explicit\nPublic Function Main(ByVal row As String) As String\n"

func TestStringResultWrapSourceAndLowering(t *testing.T) {
	text := stringWrapHeader + "Dim part As String\nMain = Trim$(row)\n" +
		"Let part = \"「\"\"\" & mAiN & \"\"\"」xyz\"\nMain = \"changed\"\nMain = part\nEnd Function\n"
	for _, mode := range issue72Modes {
		t.Run(mode.name, func(t *testing.T) {
			r := issue72Checked(t, mode.check, text)
			m := r.ir
			if !m.coverage.complete() || len(m.original.stringResultWraps) != 1 {
				t.Fatalf("wrapper evidence: gaps=%+v violations=%+v", r.Gaps, r.Violations)
			}
			raw := m.original.module.Items[1]
			item := raw.Body[2]
			p, ok := r.stringResultWrapSource(raw, item)
			proc := &m.procedures[0]
			if !ok || p != m.original.stringResultWraps[item.Span] || p.sourceIndex != 2 || p.index != 1 ||
				p.owner != proc.id || p.result.id != proc.result || p.formal.id != proc.parameters[0] ||
				p.local.id.role != boundLocalRole || p.local.id == p.result.id || p.local.id == p.formal.id {
				t.Fatalf("source owner, roles or positions: %+v", p)
			}
			for _, a := range []syntax.Atom{p.result.name, p.result.typ, p.formal.name, p.formal.typ, p.formal.passing, p.local.name, p.local.typ, p.target} {
				lo, hi := a.Span.Bounds()
				if a.Span.Source() != m.source || text[lo:hi] != a.Text {
					t.Fatalf("source declaration token: %+v", a)
				}
			}
			original := checkedStringAssignment(&r, item.Span)
			retained := checkedStringAssignment(&m.original.checks, item.Span)
			op := proc.operations[p.index]
			expected := p.assignment()
			if original == nil || retained == nil || op.assignment == nil ||
				!reflect.DeepEqual(*retained, expected) || !reflect.DeepEqual(*original, expected) ||
				!reflect.DeepEqual(*op.assignment.association, expected) || boundOperationPayloadCount(op) != 1 {
				t.Fatalf("source/checked/retained/Bound assignment did not match: %+v", op)
			}
			nodes := func(e *checkedExpression) [5]*checkedExpression {
				return [5]*checkedExpression{e.left.left, e.left.right, e.left, e.right, e}
			}
			checkedNodes, keptNodes := nodes(original.expression), nodes(retained.expression)
			boundNodes := nodes(op.assignment.association.expression)
			for i, e := range keptNodes {
				if e == checkedNodes[i] || e == boundNodes[i] {
					t.Fatalf("retained node %d still shares checked/Bound storage", i)
				}
				want := p.nodes[i]
				for _, a := range []syntax.Atom{want.site, want.operator} {
					if a.Span.HasLocation() {
						lo, hi := a.Span.Bounds()
						if a.Span.Source() != m.source || text[lo:hi] != a.Text {
							t.Fatalf("node %d origin: %+v", i, a)
						}
					}
				}
			}
			programs, entry, err := prepareCallableModule(m, "Main")
			if err != nil {
				t.Fatal(err)
			}
			program := programs[entry]
			store := program.Code[p.index]
			rhs := store.Value
			wantOps := []vm.Op{vm.PushString, vm.LoadString, vm.ConcatString, vm.PushString, vm.ConcatString}
			if len(rhs) != len(wantOps) || store.Op != vm.AssignString || store.Location == program.Result ||
				store.Span != item.Span || store.ValueSpan != item.Value.Span || rhs[1].Location != program.Result {
				t.Fatalf("wrapper lowering: %+v", store)
			}
			for i, wantOp := range wantOps {
				wantSpan := p.nodes[i].site.Span
				if wantOp == vm.ConcatString {
					wantSpan = p.nodes[i].operator.Span
				}
				if rhs[i].Op != wantOp || rhs[i].Span != wantSpan {
					t.Fatalf("instruction %d: %+v", i, rhs[i])
				}
			}
			got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(" 猫😀 "), 100000, mode.mode)
			if err != nil || got.Value != (ExecutionValue{Type: "String", String: "「\"猫😀\"」xyz"}) {
				t.Fatalf("typed result: %+v %v", got, err)
			}
			t.Logf("wrapper full API instruction count=%d", got.Instructions)
		})
	}
}

func TestStringResultWrapOtherOwnersAndEdges(t *testing.T) {
	text := stringWrapHeader + `Dim bare As String
Dim one As String
Dim part As String
Dim first As String
Dim second As String
Main = row
bare = Main
one = Main & "!"
part = "[" & Main & "]"
Main = "<" & Main & ">"
first = Decorate(part)
second = Decorate(one)
Main = first & second
End Function
Private Function Decorate(ByVal value As String) As String
Dim part As String
Decorate = value
part = "{" & Decorate & "}"
Decorate = "changed"
Decorate = part
End Function
Public Function Unrelated(ByVal value As String) As String
Dim part As String
part = "" & Unrelated & "猫😀"
Unrelated = part
End Function
Public Function AddOne(ByVal n As Long) As Long
AddOne = n + 1
End Function
`
	for _, mode := range issue72Modes {
		t.Run(mode.name, func(t *testing.T) {
			r := issue72Checked(t, mode.check, text)
			m := r.ir
			if !m.coverage.complete() || len(m.original.stringResultCopies) != 1 ||
				len(m.original.stringLocals) != 1 || len(m.original.stringResultWraps) != 3 ||
				len(m.procedures[0].stringChains) != 1 {
				t.Fatalf("finite proof coverage: gaps=%+v violations=%+v", r.Gaps, r.Violations)
			}
			for _, tc := range []struct {
				entry    string
				args     []ExecutionArgument
				value    ExecutionValue
				programs int
			}{
				{"Main", issue72Args("cat"), ExecutionValue{Type: "String", String: "{[cat]}{cat!}"}, 2},
				{"Unrelated", issue72Args("cat"), ExecutionValue{Type: "String", String: "猫😀"}, 1},
				{"AddOne", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 8}}, ExecutionValue{Type: "Long", Long: 9}, 1},
			} {
				programs, _, err := prepareCallableModule(m, tc.entry)
				if err != nil || len(programs) != tc.programs {
					t.Fatalf("%s prepared %d: %v", tc.entry, len(programs), err)
				}
				got, err := ExecuteFunction(t.Context(), issue72Input(text), tc.entry, tc.args, 100000, mode.mode)
				if err != nil || got.Value != tc.value {
					t.Fatalf("%s: %+v %v", tc.entry, got, err)
				}
			}
		})
	}
}

func TestStringResultWrapExcludedShapes(t *testing.T) {
	for _, tc := range []struct{ name, assignment string }{
		{"left-result", "part = Main & \"[\" & \"]\""},
		{"right-result", "part = \"[\" & \"]\" & Main"},
		{"formal-peer", "part = row & Main & \"]\""},
		{"local-peer", "part = part & Main & \"]\""},
		{"group", "part = (\"[\" & Main) & \"]\""},
		{"right-association", "part = \"[\" & (Main & \"]\")"},
		{"extra-operator", "part = \"[\" & Main & \"]\" & \"!\""},
		{"extra-result", "part = \"[\" & Main & Main"},
		{"qualified", "part = \"[\" & M.Main & \"]\""},
		{"call", "part = \"[\" & Main(row) & \"]\""},
		{"child", "If row = \"x\" Then\npart = \"[\" & Main & \"]\"\nEnd If"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := stringWrapHeader + "Dim part As String\n" + tc.assignment + "\nMain = part\nEnd Function\n"
			for _, mode := range issue72Modes {
				r := issue72Checked(t, mode.check, text)
				if len(r.ir.original.stringResultWraps) != 0 {
					t.Fatalf("%s unexpectedly retained a wrapper", mode.name)
				}
				if !strings.Contains(tc.assignment, "If ") {
					for _, fact := range r.ValueAssignments {
						if fact.Span.Source().Text() == text && fact.Target.Text == "part" {
							t.Fatalf("%s unexpectedly checked the excluded assignment: %+v", mode.name, fact)
						}
					}
				}
			}
		})
	}
}

func TestStringResultWrapRejectsFormalCollision(t *testing.T) {
	text := stringWrapHeader + "Dim part As String\npart = \"[\" & Main & \"]\"\nDim ROW As String\nMain = part\nEnd Function\n"
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if len(r.ir.original.stringResultWraps) != 0 {
			t.Fatalf("%s retained a wrapper after a later formal collision", mode.name)
		}
		for _, fact := range r.ValueAssignments {
			if fact.Target.Text == "part" {
				t.Fatalf("%s checked a wrapper after a later formal collision", mode.name)
			}
		}
		found := false
		for _, v := range r.Violations {
			if v.Code == "compile.duplicate-local" {
				lo, hi := v.Span.Bounds()
				prevLo, prevHi := v.Previous.Bounds()
				found = text[lo:hi] == "ROW" && text[prevLo:prevHi] == "row"
			}
		}
		if !found {
			t.Fatalf("%s lost source duplicate/previous: %+v", mode.name, r.Violations)
		}
	}
}

func TestStringResultWrapTypedVMChargesAndAtomicStore(t *testing.T) {
	for _, tc := range []struct{ name, left, result, right string }{
		{"empty", "", "", ""},
		{"initial-empty", "[", "", "猫😀"},
		{"non-bmp", "「\"", "猫😀", "\"」xyz"},
		{"empty-right", "abcde", "A", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			literal := func(s string) string { return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\"" }
			text := stringWrapHeader + "Dim part As String\nMain = " + literal(tc.result) +
				"\npart = \"old\"\npart = " + literal(tc.left) + " & Main & " + literal(tc.right) + "\nEnd Function\n"
			r := issue72Checked(t, Check, text)
			programs, entry, err := prepareCallableModule(r.ir, "Main")
			if err != nil {
				t.Fatal(err)
			}
			program := programs[entry]
			store := program.Code[2]
			argSlot := program.Parameters[0]
			toUTF16 := func(s string) []uint16 { return utf16.Encode([]rune(s)) }
			arg := toUTF16("caller")
			result := toUTF16(tc.result)
			old := toUTF16("old")
			newSlots := func() vm.Storage {
				slots := make(vm.Storage, len(program.Slots))
				for location, v := range program.Slots {
					v.String = slices.Clone(v.String)
					slots[location] = v
				}
				slots[argSlot] = vm.Value{Kind: vm.ValueKindString, String: slices.Clone(arg)}
				if _, err := vm.Execute(t.Context(), program.Code[:2], slots, 1000); err != nil {
					t.Fatal(err)
				}
				return slots
			}
			x, y, z := uint64(len(toUTF16(tc.left))), uint64(len(result)), uint64(len(toUTF16(tc.right)))
			innerCopy, outerCopy, storeCopy := x+y, x+y+z, x+y+z
			other := 6 + x + z // One store tick and five expression instruction ticks, plus literal generation.
			want := other + innerCopy + outerCopy + storeCopy
			slots := newSlots()
			success, err := vm.Execute(t.Context(), program.Code[2:], slots, want)
			if err != nil || success.Used != want || !slices.Equal(slots[store.Location].String, toUTF16(tc.left+tc.result+tc.right)) ||
				!slices.Equal(slots[program.Result].String, result) || !slices.Equal(slots[argSlot].String, arg) {
				t.Fatalf("full typed step: used=%d want=%d slots=%+v err=%v", success.Used, want, slots, err)
			}
			full, err := vm.ExecuteFunctionValues(t.Context(), programs, entry, []vm.Value{{Kind: vm.ValueKindString, String: arg}}, 100000, 32)
			if err != nil || full.ResultSpan != program.Code[0].ValueSpan || !slices.Equal(full.Value.String, result) {
				t.Fatalf("local store changed Function result or original result span: %+v %v", full, err)
			}
			api, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("caller"), 100000, ExecutionCheckBasic)
			outputCost := 2*y + uint64(len(tc.result))
			if err != nil || api.Instructions != full.Used+outputCost {
				t.Fatalf("typed API output conversion: result=%+v VM=%d want output=%d err=%v", api, full.Used, outputCost, err)
			}
			if outputCost != 0 {
				_, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("caller"), api.Instructions-1, ExecutionCheckBasic)
				failure, ok := errors.AsType[*ExecutionError](err)
				if !ok || failure.Code != ExecutionBudget || failure.Span.Source().Text() != text {
					t.Fatalf("output budget failure at result span: %v", err)
				}
				lo, hi := failure.Span.Bounds()
				wantLo, wantHi := full.ResultSpan.Bounds()
				if lo != wantLo || hi != wantHi {
					t.Fatalf("output budget span=[%d,%d) want [%d,%d)", lo, hi, wantLo, wantHi)
				}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				_, _, err = encodeUTF16Result(ctx, full.Value.String, full.Used, 100000, full.ResultSpan)
				failure, ok = errors.AsType[*ExecutionError](err)
				if !ok || failure.Code != ExecutionCancelled || failure.Span != full.ResultSpan || !errors.Is(err, context.Canceled) {
					t.Fatalf("output cancellation at result span: %v", err)
				}
			}
			t.Logf("entry copy=%d units API output=%d ticks", len(arg), api.Instructions-full.Used)
			t.Logf("UTF-16 lengths=%d/%d/%d wrapper=%d ticks copy subtotal=%d other=%d full frame=%d",
				x, y, z, success.Used, success.Used-other, other, full.Used)
			stages := []struct {
				name         string
				before, copy uint64
				instruction  vm.Instruction
			}{
				{"left-literal-op", 1, 1, store.Value[0]},
				{"left-literal-copy", 2, x, store.Value[0]},
				{"result-load", 2 + x, 1, store.Value[1]},
				{"inner-copy", 4 + x, innerCopy, store.Value[2]},
				{"right-literal", 5 + x + innerCopy, z, store.Value[3]},
				{"outer-copy", other + innerCopy, outerCopy, store.Value[4]},
				{"local-store", other + innerCopy + outerCopy, storeCopy, store},
			}
			for _, stage := range stages {
				if stage.copy == 0 {
					continue
				}
				for _, cancelRun := range []bool{false, true} {
					ctx, cancel := context.WithCancel(t.Context())
					var active context.Context = ctx
					budget := stage.before + stage.copy - 1
					if cancelRun {
						active = &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: int(stage.before + stage.copy)}
						budget = 10000
					}
					slots := newSlots()
					_, err := vm.Execute(active, program.Code[2:], slots, budget)
					cancel()
					fail, ok := errors.AsType[*vm.ExecutionError](err)
					wantCode := vm.ErrorBudget
					if cancelRun {
						wantCode = vm.ErrorCancelled
					}
					if !ok || fail.Code != wantCode || fail.Span != stage.instruction.Span || cancelRun && !errors.Is(err, context.Canceled) ||
						!slices.Equal(slots[store.Location].String, old) || !slices.Equal(slots[program.Result].String, result) ||
						!slices.Equal(slots[argSlot].String, arg) {
						t.Fatalf("stage=%s cancelled=%t: error=%v slots=%+v", stage.name, cancelRun, err, slots)
					}
					lo, hi := fail.Span.Bounds()
					t.Logf("stage=%s cancelled=%t budget=%d span=[%d,%d) old local, result and ByVal cells preserved",
						stage.name, cancelRun, budget, lo, hi)
				}
			}
		})
	}
}
