package compile

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

var trimSides = []struct {
	name string
	id   intrinsic.ID
	trim func(string) string
}{
	{"Trim$", intrinsic.TrimString, func(s string) string { return strings.Trim(s, " ") }},
	{"RTrim$", intrinsic.RTrimString, func(s string) string { return strings.TrimRight(s, " ") }},
	{"LTrim$", intrinsic.LTrimString, func(s string) string { return strings.TrimLeft(s, " ") }},
}

func TestTrimActualSidesFixtureCrossIDEdges(t *testing.T) {
	b, err := os.ReadFile("testdata/trim-sides-actual.bas")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if !r.ir.coverage.complete() || len(r.ir.original.trimActuals) != 2 {
			t.Fatalf("cross-ID edges: %+v %+v", r.Gaps, r.Violations)
		}
		programs, entry, err := prepareCallableModule(r.ir, "Main")
		if err != nil {
			t.Fatal(err)
		}
		for index, id := range []intrinsic.ID{intrinsic.LTrimString, intrinsic.RTrimString} {
			code := programs[entry].Code[index]
			if code.Value[0].Arguments[0][1].Intrinsic != id {
				t.Fatal("visited helper lost invocation ID")
			}
		}
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("  A "), 100000, mode.mode)
		if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: 3}) {
			t.Fatalf("cross-ID result: %+v %v", got, err)
		}
	}
}

func TestTrimActualSidesNormalValuesAndStructure(t *testing.T) {
	base := trimActualText(t)
	for _, side := range trimSides {
		for _, shape := range []string{"parameter", "local", "literal", "mixed", "long-local", "repeated", "caller-independent"} {
			for _, input := range []string{"  A ", "", "   ", "\tA ", "\u00a0 A \u00a0", "  猫😀 "} {
				call := side.name + "(row)"
				rhs := "WidthOf(" + call + ")"
				body := "Main = " + rhs
				want := int32(len(utf16.Encode([]rune(side.trim(input)))))
				switch shape {
				case "local":
					body = "Dim part As String\npart = row\nMain = WidthOf(" + side.name + "(part))"
				case "literal":
					body = "Main = WidthOf(" + side.name + "(\"" + input + "\"))"
				case "mixed":
					body = "Main = wIdThOf(" + strings.ToLower(side.name) + "(RoW))"
				case "long-local":
					body = "Dim width As Long\nwidth = " + rhs + "\nMain = width"
				case "repeated":
					body = "Dim width As Long\nwidth = " + rhs + "\nwidth = " + rhs + "\nMain = " + rhs
				case "caller-independent":
					body = "Dim width As Long\nwidth = " + rhs + "\nMain = Len(row)"
					want = int32(len(utf16.Encode([]rune(input))))
				}
				text := strings.Replace(base, "Main = WidthOf(Trim$(row))", body, 1)
				for _, mode := range issue72Modes {
					r := issue72Checked(t, mode.check, text)
					if !r.ir.coverage.complete() {
						t.Fatalf("%s/%s %q: %+v %+v", side.name, shape, input, r.Gaps, r.Violations)
					}
					programs, entry, err := prepareCallableModule(r.ir, "Main")
					if err != nil {
						t.Fatal(err)
					}
					wantEdges := 1
					if shape == "repeated" {
						wantEdges = 3
					}
					if len(r.ir.original.trimActuals) != wantEdges {
						t.Fatal("missing invocation edge")
					}
					for _, p := range r.ir.original.trimActuals {
						if p.intrinsicID != side.id || p.formal.id == p.leafDeclaration.id || p.destination.id == p.formal.id || p.owner.id == p.helper.id {
							t.Fatalf("source roles/ID: %+v", p)
						}
						for _, a := range []syntax.Atom{p.trim, p.actual, p.leaf, p.value, p.target, p.member} {
							lo, hi := a.Span.Bounds()
							if a.Span.Source() != r.ir.source || text[lo:hi] != a.Text {
								t.Fatal("original token lost")
							}
						}
						caller := &r.ir.procedures[0]
						op := caller.operations[p.index]
						if op.span != p.statement || op.assignment == nil || !p.matchesCall(p.assignmentCall(op.assignment.association)) || op.assignment.value.call.arguments[0].value.intrinsic != side.id {
							t.Fatal("checked/Bound/ordinal mismatch")
						}
						for i := range r.ir.original.checks.ValueAssignments {
							saved := &r.ir.original.checks.ValueAssignments[i]
							if saved.Span != p.statement {
								continue
							}
							left, right := p.assignmentCall(saved), p.assignmentCall(op.assignment.association)
							if left == right || left.Arguments[0].expression == right.Arguments[0].expression || left.Arguments[0].expression.arguments[0] == right.Arguments[0].expression.arguments[0] || !reflect.DeepEqual(left, right) {
								t.Fatal("retained copies alias")
							}
						}
						code := programs[entry].Code[p.index]
						if code.Op != vm.AssignLong || code.Span != p.statement || len(code.Value) != 1 || code.Value[0].Op != vm.CallFunction {
							t.Fatalf("Long store: %+v", code)
						}
						c := code.Value[0]
						if len(c.Arguments) != 1 || !reflect.DeepEqual(c.ArgumentParameters, []uint32{0}) || len(c.Arguments[0]) != 2 || c.Arguments[0][1].Op != vm.CallIntrinsic || c.Arguments[0][1].Intrinsic != side.id || c.Arguments[0][1].Span != p.actual.Span || c.Arguments[0][0].Span != p.leaf.Span {
							t.Fatalf("one evaluation: %+v", c)
						}
						leafOp := vm.LoadString
						if shape == "literal" {
							leafOp = vm.PushString
							if p.leafDeclaration != (longLocalDeclaration{}) {
								t.Fatal("literal has declaration")
							}
						}
						if c.Arguments[0][0].Op != leafOp {
							t.Fatal("leaf opcode")
						}
						helper := programs[c.CallTarget]
						if helper.ByRef[0] || helper.Parameters[0] == helper.Result || helper.Slots[helper.Parameters[0]].Kind != vm.ValueKindString || helper.Slots[helper.Result].Kind != vm.ValueKindLong {
							t.Fatal("frame roles/types")
						}
					}
					other := issue72Checked(t, mode.check, text)
					if other.ir.source == r.ir.source || other.ir.procedures[0].result == r.ir.procedures[0].result {
						t.Fatal("snapshots merged")
					}
					for repeat := 0; repeat < 2; repeat++ {
						got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(input), 100000, mode.mode)
						if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: want}) {
							t.Fatalf("%s/%s/%s %q: %+v %v", side.name, shape, mode.name, input, got, err)
						}
					}
					t.Logf("id=%d shape=%s mode=%s input=%q edges=%d sourceBytes=%d", side.id, shape, mode.name, input, wantEdges, len(text))
				}
			}
		}
	}
}

func TestTrimActualSidesBudgetAndCancellation(t *testing.T) {
	// Each row separates endpoint scan, retained-result copy and frame copy.
	// Counts refer to the generated direct pipeline, not temporary-local controls.
	for _, side := range trimSides {
		for _, input := range []string{"  A ", "", "   ", "\tA ", "\u00a0", "猫😀", strings.Repeat("A", 40), "  猫😀 "} {
			n := len(utf16.Encode([]rune(input)))
			kept := len(utf16.Encode([]rune(side.trim(input))))
			left := len(utf16.Encode([]rune(strings.TrimLeft(input, " "))))
			right := len(utf16.Encode([]rune(strings.TrimRight(input, " "))))
			scan := n - right
			if right > 0 {
				scan++
			}
			if side.id == intrinsic.LTrimString {
				scan = n - left
				if left > 0 {
					scan++
				}
			}
			if side.id == intrinsic.TrimString {
				scan = n - left
				if left > 0 {
					scan++
				}
				if left > 1 {
					scan += n - right
					if kept > 1 {
						scan++
					}
				}
			}
			text := strings.ReplaceAll(trimActualText(t), "Trim$", side.name)
			for _, literal := range []bool{false, true} {
				entryN, generation := n, 0
				arg := input
				if literal {
					text = strings.Replace(text, side.name+"(row)", side.name+"(\""+input+"\")", 1)
					entryN, generation, arg = 0, n, ""
				}
				bodyStart := entryN + 4 + generation + scan + 2*kept
				total := bodyStart + 3
				for _, mode := range issue72Modes {
					got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(arg), uint64(total), mode.mode)
					if err != nil || got.Instructions != uint64(total) || got.Value != (ExecutionValue{Type: "Long", Long: int32(kept)}) {
						t.Fatalf("id=%d input=%q literal=%t predicted=%d actual=%+v %v", side.id, input, literal, total, got, err)
					}
					// The public API rejects budget zero as invalid input before VM execution.
					for budget := max(1, entryN); budget < total; budget++ {
						want := side.name + "(row)"
						if literal {
							want = side.name + "(\"" + input + "\")"
						}
						lo := strings.Index(text, want)
						switch {
						case budget == entryN:
							want = "Main = WidthOf(" + want + ")"
							lo = strings.Index(text, want)
						case budget == entryN+1 || budget >= entryN+4+generation+scan+kept && budget < bodyStart:
							want = "WidthOf(" + want + ")"
							lo = strings.Index(text, want)
						case budget == entryN+2 || literal && budget >= entryN+3 && budget < entryN+3+generation:
							want = "row"
							if literal {
								want = "\"" + input + "\""
							}
							lo = strings.Index(text[lo:], want) + lo
						case budget == bodyStart:
							want = "WidthOf = Len(token)"
							lo = strings.Index(text, want)
						case budget == bodyStart+1:
							want = "token"
							lo = strings.LastIndex(text, want)
						case budget == bodyStart+2:
							want = "Len(token)"
							lo = strings.LastIndex(text, want)
						}
						got, err = ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(arg), uint64(budget), mode.mode)
						ee := issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget, 0)
						issue70Site(t, ee.Span, text, want, lo)
						ctx, cancel := context.WithCancel(t.Context())
						// encodeUTF16Argument checks at the first rune and after
						// encoding. Empty entry arguments only take the latter check.
						checks := budget + 3
						if arg == "" {
							checks--
						}
						hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: checks}
						got, err = ExecuteFunction(hook, issue72Input(text), "Main", issue72Args(arg), 100000, mode.mode)
						cancel()
						ee = issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
						if !errors.Is(err, context.Canceled) {
							t.Fatal("cancellation cause")
						}
						issue70Site(t, ee.Span, text, want, lo)
						// These are error/span observations, not proof of inaccessible frame state.
						t.Logf("id=%d input=%q literal=%t mode=%s budget=%d span=%v", side.id, input, literal, mode.name, budget, ee.Span)
					}
					t.Logf("COST id=%d input=%q literal=%t mode=%s entry=%d leafGeneration=%d scan=%d resultCopy=%d frameCopy=%d body=3 total=%d", side.id, input, literal, mode.name, entryN, generation, scan, kept, kept, total)
				}
			}
		}
	}
}

func TestTrimActualSidesNormalBoundaries(t *testing.T) {
	for _, side := range trimSides {
		base := strings.ReplaceAll(trimActualText(t), "Trim$", side.name)
		plain := strings.TrimSuffix(side.name, "$")
		for name, text := range map[string]string{
			"unsuffixed":            strings.ReplaceAll(base, side.name, plain),
			"registered-String":     strings.Replace(base, side.name+"(row)", "Left$(row, 1)", 1),
			"UCase":                 strings.Replace(base, side.name+"(row)", "UCase$(row)", 1),
			"qualified":             strings.Replace(base, side.name+"(row)", "VBA."+side.name+"(row)", 1),
			"named":                 strings.Replace(base, "WidthOf("+side.name+"(row))", "WidthOf(token:="+side.name+"(row))", 1),
			"inner-named":           strings.Replace(base, side.name+"(row)", side.name+"(string:=row)", 1),
			"group":                 strings.Replace(base, side.name+"(row)", "("+side.name+"(row))", 1),
			"later-local-shadow":    strings.Replace(base, "End Function", "Dim "+plain+" As String\nEnd Function", 1),
			"later-array-shadow":    strings.Replace(base, "End Function", "Dim "+plain+"() As String\nEnd Function", 1),
			"module-variable":       base + "Dim " + plain + " As String\n",
			"module-procedure":      base + "Private Function " + plain + "(ByVal s As String) As String\n" + plain + " = s\nEnd Function\n",
			"suffixed-procedure":    base + "Private Function " + side.name + "(ByVal s As String) As String\n" + side.name + " = s\nEnd Function\n",
			"helper-collision":      strings.ReplaceAll(base, "WidthOf", plain),
			"duplicate-leaf":        strings.Replace(base, "End Function", "Dim RoW As String\nEnd Function", 1),
			"Public":                strings.Replace(base, "Private Function WidthOf", "Public Function WidthOf", 1),
			"ByRef":                 strings.Replace(base, "ByVal token", "ByRef token", 1),
			"parameter-destination": strings.Replace(base, "Main = WidthOf", "row = WidthOf", 1),
		} {
			t.Run(side.name+"/"+name, func(t *testing.T) {
				for _, mode := range issue72Modes {
					got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("  A "), 100000, mode.mode)
					if err == nil || got.Value.Type != "" {
						t.Fatalf("accepted outside finite contract: %+v %v", got, err)
					}
				}
			})
		}
		// An unrelated intrinsic declaration does not shadow the selected token.
		unrelated := "LTrim"
		if side.id == intrinsic.LTrimString {
			unrelated = "RTrim"
		}
		text := strings.Replace(base, "Main = WidthOf", "Dim "+unrelated+" As String\nMain = WidthOf", 1)
		for _, mode := range issue72Modes {
			got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("  A "), 100000, mode.mode)
			if err != nil || got.Value.Type != "Long" {
				t.Fatalf("unrelated shadow: %+v %v", got, err)
			}
		}
	}
}

// Normal typed VM evaluation of the generated intrinsic actual independently
// observes destination and caller storage on every failure, without malformed IR.
func TestTrimActualSidesGeneratedActualStorage(t *testing.T) {
	for _, side := range trimSides {
		text := strings.ReplaceAll(trimActualText(t), "Trim$", side.name)
		r := issue72Checked(t, Check, text)
		programs, entry, err := prepareCallableModule(r.ir, "Main")
		if err != nil {
			t.Fatal(err)
		}
		actual := programs[entry].Code[0].Value[0].Arguments[0]
		input := vm.Value{Kind: vm.ValueKindString, String: utf16.Encode([]rune("  A "))}
		control := strings.Replace(text, "Main = WidthOf("+side.name+"(row))", "Dim part As String\npart = "+side.name+"(row)\nMain = Len(part)", 1)
		cr := issue72Checked(t, Check, control)
		cp, ce, err := prepareCallableModule(cr.ir, "Main")
		if err != nil {
			t.Fatal(err)
		}
		store := cp[ce].Code[0]
		if store.Op != vm.AssignString || !reflect.DeepEqual(store.Value, actual) {
			// Independent source snapshots intentionally give different spans.
			if store.Op != vm.AssignString || len(store.Value) != 2 || store.Value[1].Intrinsic != side.id {
				t.Fatal("normal temporary control")
			}
		}
		for budget := uint64(0); budget < 20; budget++ {
			// Execute the unchanged assignment generated by a normal temporary
			// control, with ordinary typed old storage supplied to the VM API.
			old := vm.Value{Kind: vm.ValueKindString, String: utf16.Encode([]rune("old"))}
			slots := vm.Storage{store.Value[0].Location: input, store.Location: old}
			_, err := vm.Execute(t.Context(), []vm.Instruction{store}, slots, budget)
			if !reflect.DeepEqual(slots[store.Value[0].Location], input) {
				t.Fatal("caller changed")
			}
			if err != nil && !reflect.DeepEqual(slots[store.Location], old) {
				t.Fatal("failed control replaced destination")
			}
			if err == nil && !reflect.DeepEqual(slots[store.Location], vm.Value{Kind: vm.ValueKindString, String: utf16.Encode([]rune(side.trim("  A ")))}) {
				t.Fatal("control result")
			}
		}
		// The typed Function API copies caller input before the normal frame;
		// inaccessible callee frame/destination state is not inferred from errors.
		before := append([]uint16(nil), input.String...)
		_, err = vm.ExecuteFunctionValue(t.Context(), programs, entry, input, 100000, 128)
		if err != nil || !reflect.DeepEqual(input.String, before) {
			t.Fatal("caller ByVal input changed")
		}
	}
}
