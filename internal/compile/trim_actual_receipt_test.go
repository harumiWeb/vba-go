package compile

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestTrimActualRootReceiptAndPreparation(t *testing.T) {
	const text = "Option Explicit\nPublic Function Main(ByVal row As String) As Long\nDim width As Long\nwidth = 41\nMain = 17\nwidth = WidthOf(Trim$(row))\nMain = EchoCount(token:=row, count:=width)\nEnd Function\nPrivate Function WidthOf(ByVal token As String) As Long\nWidthOf = Len(token)\nEnd Function\nPrivate Function EchoCount(ByVal token As String, ByVal count As Long) As Long\nEchoCount = count\nEnd Function\n"

	for _, mode := range issue72Modes {
		t.Run(mode.name, func(t *testing.T) {
			m := issue72Checked(t, mode.check, text).ir
			if !m.coverage.complete() {
				t.Fatalf("incomplete coverage: %+v", m.coverage)
			}
			caller := &m.procedures[0]
			if len(caller.trimActuals) != 1 {
				t.Fatalf("Trim receipts: %+v", caller.trimActuals)
			}
			receipt := caller.trimActuals[0]
			original := m.original
			p, ok := original.trimActuals[receipt.statement]
			if !ok || p.sourceIndex != 3 || p.index != 2 || receipt.index != 2 || receipt.owner != caller.id {
				t.Fatalf("source and append positions: raw=%+v receipt=%+v", p, receipt)
			}
			if len(original.trimActualOrder[caller.id]) != 1 || len(original.trimCheckedOrder[caller.id]) != 1 {
				t.Fatal("missing source or checked occurrence")
			}
			c := original.trimChecks[receipt.statement]
			a := caller.operations[receipt.index].assignment
			if a == nil || a.association != c.live || c.assignments != 1 || c.calls != 1 {
				t.Fatal("missing exact live association or checked pair")
			}
			frozen := p.assignmentCall(&original.checks.ValueAssignments[c.assignment])
			listed := &original.checks.Calls[c.listed]
			live := p.assignmentCall(c.live)
			if frozen == nil || live == nil || live == frozen || frozen == listed || a.value.call.fact != live {
				t.Fatal("live call identity or independent checked copies lost")
			}
			checked := frozen.Arguments[0].expression
			if checked == live.Arguments[0].expression || checked == listed.Arguments[0].expression ||
				checked.arguments[0] == live.Arguments[0].expression.arguments[0] ||
				checked.arguments[0] == listed.Arguments[0].expression.arguments[0] {
				t.Fatal("retained Trim expression aliases another occurrence")
			}
			for range 2 {
				if _, err := procedureLocations(m, caller); err != nil {
					t.Fatal(err)
				}
				programs, entry, err := prepareCallableModule(m, "Main")
				if err != nil {
					t.Fatal(err)
				}
				code := programs[entry].Code
				if len(code) <= receipt.index || code[0].Op != vm.AssignLong || code[1].Op != vm.AssignLong ||
					code[receipt.index].Op != vm.AssignLong || code[receipt.index].Span != receipt.statement ||
					len(code[receipt.index].Value) != 1 || code[receipt.index].Value[0].Op != vm.CallFunction {
					t.Fatalf("expected preceding stores and one call-result store: %+v", code)
				}
			}
		})
	}
}
