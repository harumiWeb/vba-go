package compile

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const regionCode = `Public Function RegionCode(ByVal raw As String) As String
    RegionCode = UCase$(Left$(Trim$(raw), 2))
End Function
`

func TestRegionCodeRuntimeAndBudget(t *testing.T) {
	for _, tc := range []struct {
		budget uint64
		code   ExecutionErrorCode
		span   [2]int
	}{
		{0, ExecutionInvalidInput, [2]int{}},
		{9, ExecutionBudget, [2]int{}},
		{26, ExecutionBudget, [2]int{100, 101}},
		{28, ExecutionBudget, [2]int{82, 102}},
		{29, ExecutionBudget, [2]int{82, 102}},
		{31, ExecutionBudget, [2]int{75, 103}},
		{32, ExecutionBudget, [2]int{75, 103}},
		{33, ExecutionBudget, [2]int{62, 103}},
		{34, ExecutionBudget, [2]int{62, 103}},
		{35, ExecutionBudget, [2]int{75, 103}},
		{40, ExecutionBudget, [2]int{75, 103}},
		{41, "", [2]int{}},
	} {
		t.Run(fmt.Sprint(tc.budget), func(t *testing.T) {
			got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(regionCode), "RegionCode", "  jp-042  ", tc.budget)
			if tc.code == "" {
				if err != nil || got.Value.Type != "String" || got.Value.String != "JP" || got.Instructions != 41 {
					t.Fatalf("value=%+v error=%v", got, err)
				}
				return
			}
			failure, ok := errors.AsType[*ExecutionError](err)
			if got != (ExecutionResult{}) || !ok || failure.Code != tc.code {
				t.Fatalf("value=%+v error=%v, expected %s", got, err, tc.code)
			}
			lo, hi := failure.Span.Bounds()
			if [2]int{lo, hi} != tc.span || failure.Span.HasLocation() != (tc.span != [2]int{}) {
				t.Fatalf("span=[%d,%d), expected %v", lo, hi, tc.span)
			}
			if n, guest := failure.Number(); guest {
				t.Fatalf("unexpected guest error number %d", n)
			}
		})
	}
	basic, err := ExecuteFunction(t.Context(), declaredStringInput(regionCode), "RegionCode",
		[]ExecutionArgument{{Kind: ExecutionArgumentString, String: "  jp-042  "}}, 41, ExecutionCheckBasic)
	if failure, ok := errors.AsType[*ExecutionError](err); basic != (ExecutionResult{}) || !ok || failure.Code != ExecutionUnsupported {
		t.Fatalf("basic value=%+v error=%v", basic, err)
	}
}

func TestRegionCodeRuntimeClosure(t *testing.T) {
	for _, tc := range []struct {
		name, old, replacement string
	}{
		{"qualified", "Left$(", "VBA.Left$("},
		{"base name", "Left$(", "Left("},
		{"named", "Trim$(raw), 2", "String:=Trim$(raw), Length:=2"},
		{"omitted first", "Trim$(raw), 2", ", 2"},
		{"omitted last", ", 2", ","},
		{"one actual", ", 2", ""},
		{"three actuals", ", 2", ", 2, 2"},
		{"argument order", "Trim$(raw), 2", "2, Trim$(raw)"},
		{"negative", ", 2", ", -2"},
		{"positive sign", ", 2", ", +2"},
		{"Long magnitude", ", 2", ", 32768"},
		{"Long suffix", ", 2", ", 2&"},
		{"grouped length", ", 2", ", (2)"},
		{"computed length", ", 2", ", 1+1"},
		{"read length", "    RegionCode = ", "    Dim n As Long\n    n = 2\n    RegionCode = "},
		{"variable length", "Left$(Trim$(raw), 2)", "Left$(Trim$(raw), Len(raw))"},
		{"prefixed shadow", "    RegionCode = ", "    Dim left As String\n    RegionCode = "},
		{"suffixed shadow", "    RegionCode = ", "    Dim Left$ As String\n    RegionCode = "},
		{"late duplicate", "End Function", "    Dim raw As String\nEnd Function"},
		{"unknown read", "Trim$(raw)", "Trim$(missing)"},
		{"unknown write", "    RegionCode = ", "    missing = "},
		{"result read", "Trim$(raw)", "Trim$(RegionCode)"},
		{"parameter write", "    RegionCode = ", "    raw = "},
		{"private helper", "End Function", "End Function\nPrivate Function helper(ByVal x As String) As String\nhelper = x\nEnd Function"},
		{"mid", "Left$", "Mid$"},
		{"side trim", "Trim$", "LTrim$"},
		{"sibling uppercase", "UCase$(Left$(Trim$(raw), 2))", "UCase$(raw) & Left$(Trim$(raw), 2)"},
		{"other statement cannot admit a computed operand", "    RegionCode = UCase$(Left$(Trim$(raw), 2))", "    Dim copy As String\n    copy = UCase$(raw)\n    RegionCode = Left$(Trim$(copy), 2)"},
		{"grouped literal has no authority", "UCase$(Left$(Trim$(raw), 2))", "(\"a\") & Left$(Trim$(raw), 2)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(regionCode, tc.old, tc.replacement, 1)
			if text == regionCode {
				t.Fatal("fixture edit did not apply")
			}
			if tc.name == "read length" {
				text = strings.Replace(text, ", 2)", ", n)", 1)
			}
			got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), "RegionCode", "  jp-042  ", 1000)
			if got != (ExecutionResult{}) || err == nil {
				t.Fatalf("unexpected execution: value=%+v error=%v", got, err)
			}
		})
	}

	for _, length := range []string{"2", "n"} {
		text := strings.Replace(regionCode, "    RegionCode = UCase$(Left$(Trim$(raw), 2))",
			"    Dim n As Long\n    n = 2\n    RegionCode = Left$(Trim$(raw), "+length+")", 1)
		got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput("Option Explicit\n"+text), "RegionCode", "  jp-042  ", 1000)
		if err != nil || got.Value.Type != "String" || got.Value.String != "jp" {
			t.Fatalf("ordinary explicit Left$ with %s: value=%+v error=%v", length, got, err)
		}
	}
}

func TestRegionCodeDeclaredSelectionAfterCaseStore(t *testing.T) {
	text := strings.Replace(regionCode, "    RegionCode = UCase$(Left$(Trim$(raw), 2))",
		"    Dim copy As String\n    copy = UCase$(raw)\n    RegionCode = Left$(copy, 2)", 1)
	requireRouteBudgetEdges(t, text, "RegionCode", "  jp-042  ", "  ", 48, 121, 135)
}

func TestRegionCodeLowering(t *testing.T) {
	checked, err := checkRuntime(declaredStringInput(regionCode))
	if err != nil || checked.declaredString == nil || !checked.ir.coverage.complete() {
		t.Fatalf("checking failed: %v, gaps=%+v", err, checked.Gaps)
	}
	program, _, _, err := prepareLongFunction(checked.ir, "RegionCode")
	if err != nil || len(program) != 1 || program[0].Op != vm.AssignString {
		t.Fatalf("program=%+v error=%v", program, err)
	}
	code := program[0].Value
	if len(code) != 6 || code[0].Op != vm.LoadString || code[1].Op != vm.CallIntrinsic ||
		code[1].Intrinsic != intrinsic.TrimString || code[2].Op != vm.PushInteger ||
		code[2].Type != "Integer" || code[2].Integer != 2 || code[3].Op != vm.Convert ||
		code[3].From != "Integer" || code[3].To != "Long" || code[4].Op != vm.CallIntrinsic ||
		code[4].Intrinsic != intrinsic.LeftString || code[5].Op != vm.CallIntrinsic || code[5].Intrinsic != intrinsic.UCaseString {
		t.Fatalf("unexpected operand instructions: %+v", code)
	}
	token := checked.ir.procedures[0].operations[0].assignment.value.arguments[0].arguments[1].site.Span
	lo, hi := token.Bounds()
	if lo != 100 || hi != 101 || code[2].Span != token || code[3].Span != token {
		t.Fatalf("unexpected length token or conversion span: [%d,%d)", lo, hi)
	}
}

func TestRegionCodePreparesRejectChangedEvidence(t *testing.T) {
	text := strings.Replace(regionCode, "    RegionCode = UCase$(Left$(Trim$(raw), 2))",
		"    Dim result As String\n    result = raw\n    RegionCode = UCase$(Left$(Trim$((result)), 2) & Left$(Trim$(raw), 2))", 1)
	type evidence struct {
		module      *boundModule
		proc        *boundProcedure
		checked     *checkedExpression
		value       *boundValue
		checkedTwin *checkedExpression
		boundTwin   *boundValue
		raw         *syntax.Item
	}
	for _, tc := range []struct {
		name string
		edit func(evidence)
	}{
		{"checked length type", func(e evidence) { e.checked.arguments[1].typ = "Long" }},
		{"checked length payload", func(e evidence) { e.checked.arguments[1].left = e.checked.arguments[0] }},
		{"bound length payload", func(e evidence) { e.value.arguments[1].declaration = e.proc.result }},
		{"bound wrong ID", func(e evidence) { e.value.intrinsic = intrinsic.RightString }},
		{"surplus Bound argument", func(e evidence) { e.value.arguments = append(e.value.arguments, e.value.arguments[1]) }},
		{"both argument order", func(e evidence) {
			a, b := e.checked.arguments, e.value.arguments
			a[0], a[1] = a[1], a[0]
			b[0], b[1] = b[1], b[0]
		}},
		{"both equal token at another occurrence", func(e evidence) {
			e.checked.arguments[1].site = e.checkedTwin.arguments[1].site
			e.value.arguments[1].site = e.boundTwin.arguments[1].site
		}},
		{"both foreign snapshot", func(e evidence) {
			atom := e.checked.arguments[1].site
			snapshot, _ := source.NewSnapshot(atom.Span.Source().Text())
			lo, hi := atom.Span.Bounds()
			atom.Span, _ = snapshot.Span(lo, hi)
			e.checked.arguments[1].site, e.value.arguments[1].site = atom, atom
		}},
		{"local read changed to parameter", func(e evidence) {
			e.checked.arguments[0].arguments[0].left.declaration = e.module.symbols[e.proc.parameters[0]].name
			e.value.arguments[0].arguments[0].group.declaration = e.proc.parameters[0]
		}},
		{"result written into local", func(e evidence) {
			store := e.proc.operations[1].assignment
			store.target.id = e.proc.operations[0].assignment.target.id
			store.association.FunctionResult = false
			store.association.Declaration = e.module.symbols[store.target.id].name
		}},
		{"owner missing", func(e evidence) {
			id := e.proc.parameters[0]
			symbol := e.module.symbols[id]
			symbol.owner = boundID{}
			e.module.symbols[id] = symbol
		}},
		{"parameter slot changed", func(e evidence) { e.proc.parameters[0] = e.proc.result }},
		{"original missing", func(e evidence) { e.module.original = nil }},
		{"bound group cycle", func(e evidence) {
			group := &e.value.arguments[0].arguments[0]
			group.group = group
		}},
		{"raw group and expression disagree", func(e evidence) {
			argument := &e.raw.Arguments[0].Expression.Call.Arguments[0]
			copy := *argument.Group
			argument.Group = &copy
		}},
		{"raw length expression was injected", func(e evidence) {
			argument := &e.raw.Arguments[1]
			argument.Expression = &syntax.Expression{Kind: syntax.NumberExpression, Site: argument.Value}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check, err := checkRuntime(declaredStringInput(text))
			if err != nil || !check.ir.coverage.complete() || check.ir.declaredString == (boundID{}) {
				t.Fatalf("check=%+v error=%v", check.Gaps, err)
			}
			proc := &check.ir.procedures[0]
			assignment := proc.operations[1].assignment
			c, b := assignment.association.expression.arguments[0], &assignment.value.arguments[0]
			original := check.ir.original.module.Items[0].Body[2].Expression.Arguments[0].Expression.Left.Call
			tc.edit(evidence{check.ir, proc, c.left, &b.binary.left, c.right, &b.binary.right, original})
			if _, _, err := prepareCallableModule(check.ir, "RegionCode"); err == nil {
				t.Fatal("invalid evidence passed callable preparation")
			}
			if _, _, _, err := prepareLongFunction(check.ir, "RegionCode"); err == nil {
				t.Fatal("invalid evidence passed direct preparation")
			}
		})
	}
}
