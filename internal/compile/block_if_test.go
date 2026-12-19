package compile

import (
	"context"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// BI01/02/06: verify normal entry points and Go-owned, structurally branched IR.
func TestBlockIfBooleanConditions(t *testing.T) {
	for _, condition := range []string{"True", "fAlSe", "FlAg"} {
		for _, alternative := range []string{"", "Else\ns = \"日本語😀\"\nb = flag\nn = 2\n"} {
			for _, eol := range []string{"\n", "\r\n"} {
				text := strings.ReplaceAll(body("Dim flag As Boolean\nDim b As Boolean\nDim s As String\nDim n As Long\nflag = False\nIf "+condition+" Then\nb = True\ns = \"yes\"\nn = 1\n"+alternative+"End If\nb = False\n"), "\n", eol)
				p := projectChecked(t, ModuleInput{"Sample", text, true}, ModuleInput{"Other", text, true})
				for _, r := range []Result{checked(t, text), p.Modules[0].Result, p.Modules[1].Result} {
					if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
						t.Fatalf("BI01: %+v", r)
					}
					ops := r.ir.procedures[0].operations
					if len(ops) != 3 || ops[0].assignment == nil || ops[1].branch == nil || ops[2].assignment == nil {
						t.Fatalf("BI02 flattened If: %+v", ops)
					}
					b := ops[1].branch
					wantElse := 0
					if alternative != "" {
						wantElse = 3
					}
					if b.condition.typ != "Boolean" || b.contextType != "Boolean" || b.conversion == nil || *b.conversion != (letConversion{"Boolean", "Boolean"}) || len(b.then) != 3 || len(b.otherwise) != wantElse || b.elseSite.Span.HasLocation() != (alternative != "") {
						t.Fatalf("BI02: %+v", b)
					}
					if condition == "FlAg" && b.condition.declaration != ops[0].assignment.target.id {
						t.Fatal("BI02 lost condition identity")
					}
					for _, children := range [][]boundOperation{b.then, b.otherwise} {
						for _, op := range children {
							if op.assignment == nil || op.assignment.target.id == (boundID{}) || op.span.Source() != r.ir.source || op.assignment.value.site.Span.Source() != r.ir.source {
								t.Fatalf("BI02 branch lost binding/location: %+v", op)
							}
						}
						if len(children) > 0 && (children[2].assignment.target.typ != "Long" || children[2].assignment.value.typ != "Integer") {
							t.Fatal("BI02 Integer->Long evidence lost")
						}
					}
					for _, atom := range []syntax.Atom{b.condition.site, b.endSite} {
						start, end := atom.Span.Bounds()
						if text[start:end] != atom.Text || atom.Span.Source() != r.ir.source {
							t.Fatalf("BI06: %+v", atom)
						}
					}
				}
			}
		}
	}
}

func TestExecuteBlockIfElseIfFunction(t *testing.T) {
	const text = "Option Explicit\nPublic Function Main(ByVal price As Long, ByVal qty As Long) As Long\n" +
		"If price < 0 Then\nMain = 0\nExit Function\n" +
		"ElseIf qty <= 0 Then\nMain = 1\nExit Function\n" +
		"ElseIf qty = 1 Then\nMain = 2\nExit Function\n" +
		"Else\nMain = 3\nEnd If\nEnd Function\n"
	input := Input{ProjectName: "Demo", ModuleName: "Sales", Text: text, AttributesKnownEmpty: true}
	for _, tc := range []struct {
		price, qty int32
		want       int32
	}{
		{-1, 0, 0},
		{1, 0, 1},
		{1, 1, 2},
		{1, 2, 3},
	} {
		got, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: tc.price}, {Kind: ExecutionArgumentLong, Long: tc.qty}}, 1000, ExecutionCheckRuntime)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Fatalf("Main(%d,%d) = %+v, %v; want Long %d", tc.price, tc.qty, got.Value, err, tc.want)
		}
	}
}

func TestExecuteBlockIfElseIfWithoutElseAndSkipsLaterOverflow(t *testing.T) {
	const noElse = "Option Explicit\nPublic Function Probe(ByVal mode As Long) As Long\n" +
		"If mode = 0 Then\nProbe = 10\nElseIf mode = 1 Then\nProbe = 20\n" +
		"ElseIf mode = 2 Then\nProbe = 30\nEnd If\nEnd Function\n"
	input := Input{ProjectName: "Demo", ModuleName: "Sales", Text: noElse, AttributesKnownEmpty: true}
	for _, tc := range []struct{ mode, want int32 }{{0, 10}, {1, 20}, {2, 30}, {3, 0}} {
		got, err := ExecuteFunction(t.Context(), input, "Probe", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: tc.mode}}, 1000, ExecutionCheckRuntime)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Fatalf("Probe(%d) = %+v, %v; want Long %d", tc.mode, got.Value, err, tc.want)
		}
	}
	if _, err := ExecuteFunction(t.Context(), input, "Probe", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 0}}, 1, ExecutionCheckRuntime); err == nil {
		t.Fatal("budget exhaustion in an ElseIf chain was ignored")
	} else if runtimeErr, ok := err.(*ExecutionError); !ok || runtimeErr.Code != ExecutionBudget {
		t.Fatalf("budget failure = %v; want ExecutionBudget", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ExecuteFunction(cancelled, input, "Probe", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 0}}, 1000, ExecutionCheckRuntime); err == nil {
		t.Fatal("cancellation in an ElseIf chain was ignored")
	} else if runtimeErr, ok := err.(*ExecutionError); !ok || runtimeErr.Code != ExecutionCancelled {
		t.Fatalf("cancelled execution = %v; want ExecutionCancelled", err)
	}

	const guarded = "Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\n" +
		"If n < 0 Then\nProbe = 7\nElseIf n * 32767 * 32767 * 3 > 0 Then\nProbe = 8\nEnd If\nEnd Function\n"
	guardedInput := Input{ProjectName: "Demo", ModuleName: "Sales", Text: guarded, AttributesKnownEmpty: true}
	got, err := ExecuteFunction(t.Context(), guardedInput, "Probe", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: -1}}, 1000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "Long" || got.Value.Long != 7 {
		t.Fatalf("guarded Probe(-1) = %+v, %v; want Long 7 without evaluating later overflow", got.Value, err)
	}
	_, err = ExecuteFunction(t.Context(), guardedInput, "Probe", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 1}}, 1000, ExecutionCheckRuntime)
	if runtimeErr, ok := err.(*ExecutionError); !ok || runtimeErr.Code != ExecutionOverflow || !runtimeErr.Span.HasLocation() {
		t.Fatalf("unguarded later overflow = %v; want source-located VBA overflow", err)
	} else {
		start, end := runtimeErr.Span.Bounds()
		want := strings.LastIndex(guarded, "*")
		if start != want || end != want+1 || guarded[start:end] != "*" {
			t.Fatalf("later overflow span = [%d,%d) %q; want second ElseIf multiplication", start, end, guarded[start:end])
		}
	}
}

func TestExecuteBlockIfRejectsMalformedElseIfChains(t *testing.T) {
	for _, body := range []string{
		"If mode = 0 Then\nProbe = 1\nElse\nProbe = 2\nElseIf mode = 1 Then\nProbe = 3\nEnd If\n",
		"If mode = 0 Then\nProbe = 1\nElseIf Then\nProbe = 2\nEnd If\n",
	} {
		text := "Option Explicit\nPublic Function Probe(ByVal mode As Long) As Long\n" + body + "End Function\n"
		input := Input{ProjectName: "Demo", ModuleName: "Sales", Text: text, AttributesKnownEmpty: true}
		_, err := ExecuteFunction(t.Context(), input, "Probe", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 0}}, 1000, ExecutionCheckRuntime)
		if runtimeErr, ok := err.(*ExecutionError); !ok || runtimeErr.Code != ExecutionUnsupported {
			t.Fatalf("malformed ElseIf chain executed or lost classification: %v", err)
		}
	}
}

func TestBlockIfEmptyAndSequential(t *testing.T) {
	r := checked(t, body("If False Then\nElse\nEnd If\nIf True Then\nEnd If\n"))
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() || len(r.ir.procedures[0].operations) != 2 {
		t.Fatalf("BI01: %+v", r)
	}
}

func TestBlockIfBothBranchesChecked(t *testing.T) {
	for _, condition := range []string{"False", "True", "1", "unknown"} {
		text := body("Dim n As Long\nIf "+condition+" Then\nn = Calc(1, 2)\nElse\nn = Calc(3, 4)\nEnd If\n") + "Function Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\n"
		p := projectChecked(t, ModuleInput{"Sample", text, true})
		for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
			if len(r.Violations) != 2 || r.Violations[0].Code != "compile.argument-count" || r.Violations[1].Code != "compile.argument-count" || r.ir.coverage.complete() {
				t.Fatalf("BI03 branch was pruned: %+v", r)
			}
			for i, needle := range []string{"Calc(1, 2)", "Calc(3, 4)"} {
				start, end := r.Violations[i].Span.Bounds()
				if start != strings.Index(text, needle) || text[start:end] != needle {
					t.Fatalf("BI03 violation span: %+v", r.Violations[i])
				}
			}
		}
		// Unknown RHS checks in both branches also survive literal conditions.
		r := checked(t, body("Dim b As Boolean\nIf "+condition+" Then\nb = 1\nElse\nb = \"True\"\nEnd If\n"))
		count := 0
		for _, g := range r.Gaps {
			if g.Code == "compile.value-assignment-unverified" {
				count++
			}
		}
		if count != 2 || len(r.Violations) != 0 || r.ir.coverage.complete() {
			t.Fatalf("BI03 gaps lost: %+v", r)
		}
	}
}

func TestBlockIfKnownTypeUnverifiedConversion(t *testing.T) {
	for _, tc := range []struct{ declarations, condition, typ string }{
		{"", "1", "Integer"}, {"", `"True"`, "String"},
		{"Dim n As Long\n", "n", "Long"}, {"Dim s As String\n", "s", "String"},
		{"", "unknown", ""}, {"", "Null", ""},
		{"Dim flag As Variant\n", "flag", ""}, {"", "(True)", ""},
	} {
		text := body(tc.declarations + "Dim b As Boolean\nIf " + tc.condition + " Then\nb = True\nElse\nb = False\nEnd If\n")
		p := projectChecked(t, ModuleInput{"Sample", text, true})
		for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
			if len(r.Gaps) == 0 || len(r.Violations) != 0 || r.ir.coverage.complete() || len(r.ValueAssignments) != 2 {
				t.Fatalf("BI04 false rejection/success or missing bodies: %+v", r)
			}
			b := r.ir.procedures[0].operations[0].branch
			if b == nil || b.condition.typ != tc.typ || b.contextType != "Boolean" || b.conversion != nil || len(b.then) != 1 || len(b.otherwise) != 1 {
				t.Fatalf("BI04 source/context types confused: %+v", b)
			}
		}
	}
}

func TestBlockIfUnverifiedScopes(t *testing.T) {
	for _, statements := range []string{
		"If True Then\nDim hidden As Boolean\nEnd If\n",
		"If True Then\ninside:\nEnd If\n",
		"If True Then\nGoTo missing\nEnd If\n",
		"If True Then\nIf False Then\nb = True\nEnd If\nEnd If\n",
		"If True Then\nConst c = 1\nEnd If\n",
		"If True Then\nb = True\nElse\nb = False\nElseIf False Then\nb = True\nEnd If\n",
		"If True Then\nb = True\nElse\nDim hidden As Boolean\nEnd If\n",
		"If True Then\nb = True\n", "If True Then b = True\n",
		"If True Then\nb = True: b = False\nEnd If\n",
		"If True Then\nb =\nEnd If\n",
		"If True Then\nb = True\nEnd If\nEnd If\n",
		"If True Then\nb = True\nElse\nb = False\nElse\nb = True\nEnd If\n",
		"If True _\nThen\nb = True\nEnd If\n",
	} {
		for _, before := range []bool{false, true} {
			prefix, suffix := "", statements
			if before {
				prefix, suffix = statements, ""
			}
			text := body("Dim b As Boolean\nDim n As Long\n" + prefix + "b = True\nn = 1\nGoTo missing\n" + suffix)
			p := projectChecked(t, ModuleInput{"Sample", text, true})
			for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
				if len(r.Gaps) == 0 || len(r.Violations) != 0 || len(r.Assignments) != 0 || len(r.ValueAssignments) != 0 || len(r.Jumps) != 0 || r.ir.coverage.complete() || len(r.ir.coverage.holes) == 0 {
					t.Fatalf("BI05 scope hidden (%q): %+v", statements, r)
				}
			}
		}
	}
}

func TestBlockIfLocalConditionBindingLimits(t *testing.T) {
	for _, statements := range []string{
		"If flag Then\nEnd If\nDim flag As Boolean\n",
		"Dim flag As Boolean\nIf flag Then\nEnd If\nDim FLAG As Boolean\n",
		"If flag Then\nEnd If\n",
	} {
		text := body(statements) + "Sub Other()\nDim flag As Boolean\nEnd Sub\n"
		r := checked(t, text)
		if len(r.Gaps) == 0 || r.ir.coverage.complete() || len(r.conditions) != 1 || r.conditions[0].conversion != nil {
			t.Fatalf("BI04 condition bound through incomplete scope: %+v", r)
		}
	}
}

func TestBlockIfConditionalCompilationDistinct(t *testing.T) {
	r := checked(t, body("Dim n As Long\n#If False Then\nn = 32768\n#Else\nn = 1\n#End If\nIf False Then\nn = 32768\nElse\nn = 1\nEnd If\n"))
	if len(r.Violations) != 0 || len(r.Gaps) != 1 || r.Gaps[0].Code != "compile.unsupported-literal" || len(r.Assignments) != 2 || len(r.ir.procedures[0].operations) != 2 || r.ir.procedures[0].operations[1].branch == nil || r.ir.coverage.complete() {
		t.Fatalf("BI07 mixed normal and preprocessing If: %+v", r)
	}
}

func TestBlockIfExistingOperations(t *testing.T) {
	text := "Option Explicit\nFunction Work(ByVal n As Long) As Long\nDim flag As Boolean\nDim value As Long\nIf flag Then\nvalue = n + 1\nWork = n\nElse\nvalue = Calc(n)\nWork = 2\nEnd If\nEnd Function\nFunction Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\n"
	p := projectChecked(t, ModuleInput{"Sample", text, true})
	for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
		if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
			t.Fatalf("BI02 Long Function/arithmetic/call: %+v", r)
		}
		b := r.ir.procedures[0].operations[0].branch
		if b == nil || len(b.then) != 2 || len(b.otherwise) != 2 || b.then[0].assignment.value.binary == nil || b.otherwise[0].assignment.value.call == nil || b.then[1].assignment.target.id != r.ir.procedures[0].result || b.otherwise[1].assignment.target.id != r.ir.procedures[0].result {
			t.Fatalf("BI02 existing operation evidence: %+v", b)
		}
	}
	caller := body("If False Then\nCall Other.Accept(1)\nElse\nCall Other.Accept(2)\nEnd If\n")
	other := "Option Explicit\nSub Accept(ByVal x As Long)\nEnd Sub\n"
	project, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{{"Sample", caller, true}, {"Other", other, true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := CheckProject(project)
	if err != nil {
		t.Fatal(err)
	}
	qualified := result.Modules[0].Result
	if len(qualified.Gaps) != 0 || len(qualified.Violations) != 0 || len(qualified.Calls) != 2 || !qualified.ir.coverage.complete() {
		t.Fatalf("BI03 qualified calls: %+v", qualified)
	}
	b := qualified.ir.procedures[0].operations[0].branch
	if len(b.then) != 1 || len(b.otherwise) != 1 || b.then[0].call == nil || b.otherwise[0].call == nil {
		t.Fatal("BI02 call operations lost branch ownership")
	}
}

func TestBlockIfSyntheticTargetEvidenceBothBranches(t *testing.T) {
	for _, condition := range []string{"True", "False", "unknown"} {
		p := targetProject(t, body("If "+condition+" Then\ny = 1\nElse\ny = 2\nEnd If\n"))
		assertUndeclared(t, p, 0) // Ordinary input still has incomplete environment.
		p = p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "y")})
		r := assertUndeclared(t, p, 2).Modules[0].Result
		if len(r.Assignments) != 0 || len(r.ir.procedures[0].operations) != 1 || r.ir.procedures[0].operations[0].branch == nil || len(r.ir.coverage.holes) < 2 {
			t.Fatalf("BI03 fabricated target or missing holes: %+v", r)
		}
	}
	// An unsupported branch declaration prevents source-tier absence proofs
	// even in the opposite branch and before/after the If.
	p := targetProject(t, body("y = 0\nIf False Then\ny = 1\nElse\nDim y As Long\nEnd If\ny = 2\n"))
	assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "y")}), 0)
}

func TestBlockIfUnknownBodyBlocksCallResolvers(t *testing.T) {
	for _, hidden := range []string{"Dim Calc As Long", "Dim Other As Long", "inside:", "GoTo missing", "Const hidden = 1"} {
		caller := body("Dim n As Long\nn = Calc(1)\nCall Other.Accept(1)\nIf True Then\n"+hidden+"\nEnd If\nn = Calc(2)\nCall Other.Accept(2)\n") + "Function Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\n"
		p, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{{"Sample", caller, true}, {"Other", "Option Explicit\nSub Accept(ByVal x As Long)\nEnd Sub\n", true}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := targetChecked(t, p).Modules[0].Result
		if len(r.Gaps) == 0 || len(r.Violations) != 0 || len(r.Calls) != 0 || r.ir.coverage.complete() {
			t.Fatalf("BI05 hidden scope leaked through resolver: %q %+v", hidden, r)
		}
	}
}
