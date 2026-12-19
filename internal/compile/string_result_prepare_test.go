package compile

import (
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestStringResultPrepareEvidence(t *testing.T) {
	const text = "Option Explicit\nPublic Function Normalize(ByVal row As String) As String\nDim held As String\nDim i As Long\nNormalize = Normalize & row\nIf row = \"A\" Then\nNormalize = \"X\"\nElse\nheld = \"else\"\nEnd If\nFor i = 1 To 1\nheld = \"for\"\nNext i\nDo While row = \"A\"\nheld = \"do\"\nExit Do\nLoop\nEnd Function\n"
	for _, fault := range []string{
		"control", "result-to-parameter", "result-to-local-role", "local-target", "same-span-literal",
		"move-to-then", "move-to-else", "move-to-for", "move-to-do", "duplicate-root", "duplicate-then", "duplicate-else", "duplicate-for", "duplicate-do", "reorder",
		"missing-association", "checked-id", "checked-kind-and-id", "missing-source-evidence", "missing-checked-evidence",
		"result-role", "parameter-role", "symbol-owner", "symbol-type", "symbol-id", "symbol-snapshot", "symbol-passing", "source-snapshot",
		"conversion", "operand-conversion", "operator", "extra-payload",
	} {
		t.Run(fault, func(t *testing.T) {
			r, err := Check(Input{ProjectName: "Prepare", ModuleName: "M", Text: text, AttributesKnownEmpty: true})
			if err != nil || !r.ir.coverage.complete() {
				t.Fatalf("control check: %+v, %v", r, err)
			}
			m := r.ir
			p := &m.procedures[0]
			if len(p.operations) != 4 || p.operations[0].assignment == nil || p.operations[1].branch == nil || p.operations[2].loop == nil || p.operations[3].doWhile == nil {
				t.Fatal("unexpected control structure")
			}
			op := p.operations[0]
			a := op.assignment
			mutateSymbol := func(id boundID, change func(*boundSymbol)) {
				s := m.symbols[id]
				change(&s)
				m.symbols[id] = s
			}
			switch fault {
			case "result-to-parameter":
				a.value.binary.left.declaration = p.parameters[0]
			case "result-to-local-role":
				id := boundID{p.result.declaration, boundLocalRole}
				s := m.symbols[p.result]
				s.id = id
				m.symbols[id] = s
				a.value.binary.left.declaration = id
			case "local-target":
				for id, s := range m.symbols {
					if s.name.Text == "held" {
						a.target.id = id
					}
				}
			case "same-span-literal":
				a.value.binary.right.declaration = boundID{}
				a.value.binary.right.site.Text = "\"evil\""
			case "move-to-then", "duplicate-then":
				p.operations[1].branch.then = []boundOperation{op}
			case "move-to-else", "duplicate-else":
				p.operations[1].branch.otherwise = []boundOperation{op}
			case "move-to-for", "duplicate-for":
				p.operations[2].loop.body = []boundOperation{op}
			case "move-to-do", "duplicate-do":
				p.operations[3].doWhile.body = []boundOperation{op}
			case "duplicate-root":
				p.operations = append(p.operations, op)
			case "reorder":
				p.operations[0], p.operations[1] = p.operations[1], p.operations[0]
			case "missing-association":
				a.association = nil
			case "checked-id":
				a.association.expression.left.result = boundID{}
			case "checked-kind-and-id":
				a.association.expression.left.result = boundID{}
				a.association.expression.left.kind = syntax.StringExpression
			case "missing-source-evidence":
				m.original = nil
			case "missing-checked-evidence":
				m.original.checks.ValueAssignments = nil
			case "result-role":
				p.result.role = boundLocalRole
			case "parameter-role":
				p.parameters[0].role = boundLocalRole
			case "symbol-owner":
				mutateSymbol(p.result, func(s *boundSymbol) { s.owner = boundID{} })
			case "symbol-type":
				mutateSymbol(p.result, func(s *boundSymbol) { s.typ.Text = "Long" })
			case "symbol-id":
				mutateSymbol(p.result, func(s *boundSymbol) { s.id = p.parameters[0] })
			case "symbol-snapshot":
				other, err := Check(Input{Text: text, AttributesKnownEmpty: true})
				if err != nil {
					t.Fatal(err)
				}
				mutateSymbol(p.result, func(s *boundSymbol) { s.typ = other.ir.symbols[other.ir.procedures[0].result].typ })
			case "symbol-passing":
				mutateSymbol(p.parameters[0], func(s *boundSymbol) { s.passingMode = syntax.ByRef })
			case "source-snapshot":
				m.source, err = source.NewSnapshot(text)
				if err != nil {
					t.Fatal(err)
				}
			case "conversion":
				a.conversion.from = "Long"
			case "operand-conversion":
				a.value.binary.leftConversion.from = "Long"
			case "operator":
				a.value.binary.operator.Text = "+"
			case "extra-payload":
				p.operations[0].branch = p.operations[1].branch
			}
			switch fault {
			case "move-to-then", "move-to-else", "move-to-for", "move-to-do":
				p.operations = p.operations[1:]
			}
			programs, _, prepErr := prepareCallableModule(m, "Normalize")
			code, _, _, directErr := prepareLongFunction(m, "Normalize")
			got, runErr := executeBoundFunction(t.Context(), m, "Normalize", vm.Value{Kind: vm.ValueKindString, String: []uint16{'B'}}, 1000)
			if fault == "control" {
				if prepErr != nil || programs == nil || directErr != nil || len(code) == 0 || runErr != nil || got.Value != (ExecutionValue{Type: "String", String: "B"}) {
					t.Fatalf("positive control: prep=%v direct=%v got=%+v run=%v", prepErr, directErr, got, runErr)
				}
				return
			}
			if prepErr == nil || programs != nil || directErr == nil || code != nil {
				t.Fatalf("mutated Bound reached lowering: prep=%v direct=%v", prepErr, directErr)
			}
			issue69Failure(t, got, runErr, vm.ErrorClassUnsupported, ExecutionUnsupported)
		})
	}
}

func TestStringResultPrepareOriginalStructure(t *testing.T) {
	for _, test := range []struct{ name, body, want string }{
		{"then-and-else", "If row = \"B\" Then\nNormalize = Normalize & row\nElse\nNormalize = row & Normalize\nEnd If\n", "B"},
		{"unselected-then", "If row = \"A\" Then\nNormalize = Normalize & row\nElse\nNormalize = row & Normalize\nEnd If\n", "B"},
		{"for", "Dim i As Long\nFor i = 1 To 2\nNormalize = Normalize & row\nNext i\n", "BB"},
		{"do-while", "Do While row = \"B\"\nNormalize = Normalize & row\nExit Do\nLoop\n", "B"},
		{"do-until", "Do Until row = \"A\"\nNormalize = Normalize & row\nExit Do\nLoop\n", "B"},
	} {
		t.Run(test.name, func(t *testing.T) {
			text := "Option Explicit\nPublic Function Normalize(ByVal row As String) As String\n" + test.body + "End Function\n"
			for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
				got, err := issue71Run(t.Context(), text, "Normalize", "B", 1000, mode)
				if err != nil || got.Value != (ExecutionValue{Type: "String", String: test.want}) {
					t.Fatalf("mode %v: %+v, %v", mode, got, err)
				}
			}
		})
	}
}
