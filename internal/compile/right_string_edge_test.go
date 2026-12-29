package compile

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func readSubstringFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDeclaredStringSubstringExecution(t *testing.T) {
	order := readSubstringFixture(t, "order-tail")
	route := readSubstringFixture(t, "route-key")
	right := strings.Replace(regionCode, "Left$", "Right$", 1)
	for _, tc := range []struct {
		name, text, entry, input, want string
		ticks                          uint64
	}{
		{"suffix", order, "OrderTail", "  po-7az  ", "7AZ", 47},
		{"mixed", route, "RouteKey", "  jp-042-b7x  ", "JP-B7X", 101},
		{"region substitution", right, "RegionCode", "  jp-042  ", "42", 41},
		{"ignored non-ASCII", order, "OrderTail", "東abc", "ABC", 35},
	} {
		for _, explicit := range []bool{false, true} {
			name, text := tc.name, tc.text
			if explicit {
				name += "/explicit"
				text = "Option Explicit\n" + text
			}
			t.Run(name, func(t *testing.T) {
				got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), tc.entry, tc.input, tc.ticks)
				if err != nil || got.Value.Type != "String" || got.Value.String != tc.want || got.Instructions != tc.ticks {
					t.Fatalf("value=%+v error=%v, want %q at %d ticks", got, err, tc.want, tc.ticks)
				}
			})
		}
	}
}

func TestDeclaredStringSubstringLowering(t *testing.T) {
	text := readSubstringFixture(t, "route-key")
	r := checkRegionCodeForReview(t, text)
	program, _, _, err := prepareLongFunction(r.ir, "RouteKey")
	if err != nil || len(program) != 2 || program[0].Op != vm.AssignString || program[1].Op != vm.AssignString {
		t.Fatalf("program=%+v error=%v", program, err)
	}
	instructions := program[1].Value
	want := []vm.Op{vm.LoadString, vm.PushInteger, vm.Convert, vm.CallIntrinsic, vm.PushString, vm.ConcatString,
		vm.LoadString, vm.PushInteger, vm.Convert, vm.CallIntrinsic, vm.ConcatString, vm.CallIntrinsic}
	if len(instructions) != len(want) {
		t.Fatalf("instructions=%+v, want %d", instructions, len(want))
	}
	for i, op := range want {
		if instructions[i].Op != op {
			t.Fatalf("instruction %d: %+v, want %v", i, instructions[i], op)
		}
	}
	for _, tc := range []struct {
		read, push            int
		readStart, tokenStart int
		length                int64
		id                    intrinsic.ID
	}{
		{0, 1, 129, 135, 2, intrinsic.LeftString},
		{6, 7, 153, 159, 3, intrinsic.RightString},
	} {
		load, push, convert := instructions[tc.read], instructions[tc.push], instructions[tc.push+1]
		readStart, readEnd := load.Span.Bounds()
		lengthStart, lengthEnd := push.Span.Bounds()
		if readStart != tc.readStart || readEnd != tc.readStart+4 || load.Span.Source().Text() != text ||
			lengthStart != tc.tokenStart || lengthEnd != tc.tokenStart+1 || push.Span.Source() != load.Span.Source() ||
			push.Integer != tc.length || push.Type != "Integer" || convert.Span != push.Span ||
			convert.From != "Integer" || convert.To != "Long" || instructions[tc.push+2].Intrinsic != tc.id {
			t.Fatalf("wrong source occurrence or conversion: %+v %+v %+v", load, push, convert)
		}
	}
	if instructions[11].Intrinsic != intrinsic.UCaseString {
		t.Fatalf("final instruction=%+v", instructions[11])
	}
}

func TestDeclaredStringSubstringRejectsChangedArguments(t *testing.T) {
	// Equal length tokens and equal local names still belong to separate occurrences.
	text := strings.Replace(readSubstringFixture(t, "route-key"), "code, 3", "code, 2", 1)
	for _, tc := range []struct {
		name    string
		checked func(left, right *checkedExpression)
		bound   func(left, right *boundValue)
	}{
		{"opposite IDs", func(l, r *checkedExpression) { l.intrinsic, r.intrinsic = r.intrinsic, l.intrinsic },
			func(l, r *boundValue) { l.intrinsic, r.intrinsic = r.intrinsic, l.intrinsic }},
		{"local occurrence", func(l, r *checkedExpression) { r.arguments[0].site = l.arguments[0].site },
			func(l, r *boundValue) { r.arguments[0].site = l.arguments[0].site }},
		{"length occurrence", func(l, r *checkedExpression) { r.arguments[1].site = l.arguments[1].site },
			func(l, r *boundValue) { r.arguments[1].site = l.arguments[1].site }},
		{"argument order", func(_, r *checkedExpression) { r.arguments[0], r.arguments[1] = r.arguments[1], r.arguments[0] },
			func(_, r *boundValue) { r.arguments[0], r.arguments[1] = r.arguments[1], r.arguments[0] }},
		{"extra length payload", func(_, r *checkedExpression) { r.arguments[1].left = r.arguments[0] },
			func(_, r *boundValue) { r.arguments[1].group = &r.arguments[0] }},
	} {
		t.Run(tc.name+"/before assembly", func(t *testing.T) {
			r := checkRegionCodeForReview(t, text)
			checked := r.ValueAssignments[1].expression.arguments[0]
			tc.checked(checked.left.left, checked.right)
			requireSubstringAssemblyRejection(t, r.sourceModule, &r)
		})
		for _, mode := range []string{"checked", "Bound", "both"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				r := checkRegionCodeForReview(t, text)
				a := r.ir.procedures[0].operations[1].assignment
				if mode != "Bound" {
					checked := a.association.expression.arguments[0]
					tc.checked(checked.left.left, checked.right)
				}
				if mode != "checked" {
					b := a.value.arguments[0].binary
					tc.bound(&b.left.binary.left, &b.right)
				}
				requireSubstringPrepareRejection(t, r.ir)
			})
		}
	}
}

func TestDeclaredStringSubstringRejectsChangedSource(t *testing.T) {
	text := "Option Explicit\n" + readSubstringFixture(t, "route-key")
	for _, tc := range []struct {
		name string
		edit func(*syntax.Module)
	}{
		{"incomplete inventory", func(m *syntax.Module) { m.TokenInventoryComplete = false }},
		{"missing procedure", func(m *syntax.Module) { m.Items = m.Items[:1] }},
		{"foreign snapshot", func(m *syntax.Module) { m.Source, _ = source.NewSnapshot(m.Source.Text()) }},
		{"misplaced Option", func(m *syntax.Module) { m.Items = []syntax.Item{m.Items[1], m.Items[0]} }},
		{"surplus call branch", func(m *syntax.Module) {
			concat := m.Items[1].Body[2].Expression.Arguments[0].Expression
			concat.Right.Left = concat.Left
		}},
		{"partial name token", func(m *syntax.Module) {
			arg := &m.Items[1].Body[2].Expression.Arguments[0].Expression.Right.Call.Arguments[0]
			lo, hi := arg.Value.Span.Bounds()
			arg.Value.Span, _ = m.Source.Span(lo, hi-1)
			arg.Value.Text = arg.Value.Text[:len(arg.Value.Text)-1]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkRegionCodeForReview(t, text)
			raw := r.sourceModule
			tc.edit(&raw)
			r.declaredString = nil
			requireSubstringAssemblyRejection(t, raw, &r)
			r = checkRegionCodeForReview(t, text)
			m := r.ir
			tc.edit(&m.original.module)
			m.original.checks.declaredString, m.declaredString = nil, boundID{}
			requireSubstringPrepareRejection(t, m)
		})
	}
}

func TestDeclaredStringSubstringRejectsChangedStorage(t *testing.T) {
	text := readSubstringFixture(t, "route-key")
	for _, tc := range []struct {
		name string
		edit func(*boundModule, *boundProcedure, *boundAssignment)
	}{
		{"missing checked marker", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) { m.original.checks.declaredString = nil }},
		{"missing Bound marker", func(m *boundModule, _ *boundProcedure, _ *boundAssignment) { m.declaredString = boundID{} }},
		{"owner", func(m *boundModule, p *boundProcedure, _ *boundAssignment) {
			id := p.parameters[0]
			symbol := m.symbols[id]
			symbol.owner = boundID{}
			m.symbols[id] = symbol
		}},
		{"slot", func(_ *boundModule, p *boundProcedure, _ *boundAssignment) { p.parameters[0] = p.result }},
		{"role", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.target.id.role = boundLocalRole }},
		{"type", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.target.typ = "Long" }},
		{"Let conversion", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) { a.conversion.from = "Long" }},
		{"concat conversion", func(_ *boundModule, _ *boundProcedure, a *boundAssignment) {
			a.value.arguments[0].binary.rightConversion.to = "Long"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkRegionCodeForReview(t, text)
			p := &r.ir.procedures[0]
			tc.edit(r.ir, p, p.operations[1].assignment)
			requireSubstringPrepareRejection(t, r.ir)
		})
	}
}

func requireSubstringAssemblyRejection(t *testing.T, raw syntax.Module, r *Result) {
	t.Helper()
	assembled := buildBoundModule(raw, r, boundSymbols(r.sourceModule))
	if assembled.coverage.complete() || assembled.original != nil {
		t.Fatal("invalid evidence survived the pre-assembly source checks")
	}
}

func requireSubstringPrepareRejection(t *testing.T, m *boundModule) {
	t.Helper()
	_, _, callable := prepareCallableModule(m, "RouteKey")
	_, _, _, direct := prepareLongFunction(m, "RouteKey")
	for _, err := range []error{callable, direct} {
		failure, ok := errors.AsType[*ExecutionError](err)
		if !ok || failure.Code != ExecutionUnsupported {
			t.Errorf("expected unsupported at both preparation entries, got callable=%v, direct=%v", callable, direct)
			return
		}
	}
}
