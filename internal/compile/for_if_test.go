package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestForIfStructureAndTargets(t *testing.T) {
	for _, function := range []bool{false, true} {
		head, tail, exit := "Sub Work()", "End Sub", "Exit Sub"
		if function {
			head, tail, exit = "Function Work() As Long", "End Function", "Exit Function"
		}
		for _, nl := range []string{"\n", "\r\n"} {
			text := "\ufeff" + strings.ReplaceAll("Option Explicit\n' 日本語😀\n"+head+"\nDim i As Long\nDim n As Long\nn = 0\nFor i = 2 To 1\nIf i > 1 Then\neXiT\tFoR\n"+exit+"\nn = i + 1\nElse\nExit For\n"+exit+"\nn = i + 2\nEnd If\nn = 3\nNext I\nn = 4\nFor i = 1 To 2\nIf True Then\nExit For\nEnd If\nNext i\n"+tail+"\n", "\n", nl)
			p, err := NewProject("ExperimentProject", []ModuleInput{{"FirstModule", text, true}, {"SecondModule", text, true}})
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				project, err := CheckProject(p)
				if err != nil {
					t.Fatal(err)
				}
				if len(project.Gaps) != 2 || project.ir.complete() {
					t.Fatal("project scope widened")
				}
				for _, r := range []Result{checked(t, text), project.Modules[0].Result, project.Modules[1].Result} {
					if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.exits) != 5 || !r.ir.coverage.complete() {
						t.Fatalf("FI01/02 %+v", r)
					}
					proc := r.ir.procedures[0]
					ops := proc.operations
					if len(ops) != 4 || ops[0].assignment == nil || ops[1].loop == nil || ops[2].assignment == nil || ops[3].loop == nil {
						t.Fatal("parent operations flattened/lost")
					}
					loop := ops[1]
					if len(loop.loop.body) != 2 || loop.loop.body[0].branch == nil || loop.loop.body[1].assignment == nil {
						t.Fatal("loop body flattened/lost")
					}
					branch := loop.loop.body[0].branch
					if branch.conversion == nil || branch.condition.typ != "Boolean" || branch.condition.binary == nil || len(branch.then) != 3 || len(branch.otherwise) != 3 {
						t.Fatalf("comparison/branches lost: %+v", branch)
					}
					if branch.condition.binary.left.declaration != loop.loop.counter.id {
						t.Fatal("condition/counter declaration identity lost")
					}
					a, b := loop.span.Bounds()
					if a != strings.Index(text, "For i = 2") || b != strings.Index(text, "Next I")+len("Next I") || branch.condition.site.Text != "i > 1" {
						t.Fatal("original loop or condition bounds lost")
					}
					for _, arm := range [][]boundOperation{branch.then, branch.otherwise} {
						if arm[0].exit == nil || arm[0].exit.kind != syntax.ExitFor || arm[0].exit.loop != loop.span || arm[0].exit.procedure != (boundID{}) || arm[0].exit.loop == loop.loop.counter.id.declaration || arm[0].exit.loop == loop.loop.next.declaration {
							t.Fatal("loop target confused")
						}
						if arm[1].exit == nil || arm[1].exit.procedure != proc.id || arm[1].exit.loop != (source.Span{}) || arm[1].exit.procedure == proc.result || arm[2].assignment == nil {
							t.Fatal("procedure target or post-Exit statement lost")
						}
						for _, op := range arm {
							if op.span.Source() != r.ir.source {
								t.Fatal("source identity lost")
							}
						}
					}
					other := ops[3].loop.body[0].branch.then[0].exit
					if other == nil || other.loop != ops[3].span || other.loop == loop.span {
						t.Fatal("sibling loop merged")
					}
					for _, fact := range r.exits {
						a, b := fact.span.Bounds()
						if fact.span.Source() != r.ir.source || !strings.HasPrefix(strings.ToLower(text[a:b]), "exit") {
							t.Fatal("original Exit site lost")
						}
					}
				}
				if project.Modules[0].Result.exits[0].loop == project.Modules[1].Result.exits[0].loop {
					t.Fatal("module loop identities merged")
				}
			}
		}
	}
}

func TestForIfUnknownConditionKeepsChecks(t *testing.T) {
	for _, condition := range []string{"False", "True", "i > 1", "unresolved", "1", `"text"`, "unresolved > 1"} {
		text := "Option Explicit\nSub Work()\nDim i As Long\nDim j As Long\nFor i = 2 To 1\nIf " + condition + " Then\nExit For\nExit Function\ni = Calc(1, 2)\nElse\nExit Sub\ni = Calc(3, 4)\nEnd If\ni = Calc(5, 6)\nNext j\ni = Calc(7, 8)\nEnd Sub\nFunction Calc(ByVal x As Long) As Long\nEnd Function\n"
		r := checked(t, text)
		want := []diagnostic.Code{"compile.argument-count", "compile.argument-count", "compile.argument-count", "compile.argument-count", "compile.exit-procedure-mismatch", "compile.for-next-mismatch"}
		got := codes(r)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) || len(r.exits) != 2 {
			t.Fatalf("FI03/04 %s: %v exits=%d gaps=%v", condition, got, len(r.exits), r.Gaps)
		}
		branch := r.ir.procedures[0].operations[0].loop.body[0].branch
		known := condition == "False" || condition == "True" || condition == "i > 1"
		if (branch.conversion != nil) != known || (len(r.Gaps) == 0) != known || branch.condition.site.Text != condition {
			t.Fatalf("FI03 condition evidence %s: %+v", condition, branch)
		}
		if !known && (len(r.ir.coverage.holes) == 0 || r.ir.coverage.complete()) {
			t.Fatal("incomplete condition became complete")
		}
		if !known && !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
			return g.Code == "compile.if-condition-unverified" && g.Span == branch.condition.site.Span
		}) {
			t.Fatal("condition diagnostic lost")
		}
		if condition == "1" && branch.condition.typ != "Integer" || condition == `"text"` && branch.condition.typ != "String" {
			t.Fatal("known condition source type lost")
		}
		for _, v := range r.Violations {
			if !v.Span.HasLocation() || !v.Previous.HasLocation() || v.Span.Source() != r.ir.source {
				t.Fatal("violation sites lost")
			}
		}
	}
}

func TestForIfLexicalEvidenceAndEmptyBranches(t *testing.T) {
	// Unknown For operands do not erase a certain lexical target through If.
	r := checked(t, body("Dim i As Long\nFor i = unresolved To 2\nIf True Then\nExit For\nElse\nExit Sub\nEnd If\nNext i\n"))
	if len(r.exits) != 2 || len(r.Gaps) == 0 || len(r.Violations) != 0 {
		t.Fatal("unknown loop operand erased lexical evidence")
	}
	op := r.ir.procedures[0].operations[0]
	if op.loop.start.conversion != nil || op.loop.body[0].branch.then[0].exit.loop != op.span {
		t.Fatal("operand conversion or loop identity invented")
	}
	// Empty arms, omitted Else and sibling Ifs retain their separate structures.
	r = checked(t, body("Dim i As Long\nFor i = 1 To 2\nIf True Then\nEnd If\nIf False Then\nElse\nEnd If\nNext\n"))
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
		t.Fatal("empty or sibling branches unsupported")
	}
	ops := r.ir.procedures[0].operations[0].loop.body
	if len(ops) != 2 || ops[0].branch == nil || ops[1].branch == nil || ops[0].branch.elseSite.Span.HasLocation() || !ops[1].branch.elseSite.Span.HasLocation() {
		t.Fatal("empty branch identities lost")
	}
	// Labels/jumps retain their old gate; nested support does not generalize CFG.
	for _, outside := range []string{"GoTo missing\n", "outside:\n"} {
		r = checked(t, body("Dim i As Long\n"+outside+"For i = 1 To 2\nIf True Then\nExit For\nEnd If\nNext i\n"))
		if len(r.Violations) != 0 || len(r.Jumps) != 0 || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool { return g.Code == "compile.for-control-unverified" }) {
			t.Fatal("label/jump contract widened")
		}
	}
}

func TestForIfUncertainBoundaries(t *testing.T) {
	for _, uncertain := range []string{"Const hidden As Long = 1\n", "If True Then\nIf False Then\nExit For\nEnd If\nEnd If\n", "If True Then\nFor i = 1 To 2\nExit For\nNext i\nEnd If\n", "If True Then\nExit For: Exit Sub\nEnd If\n", "If True Then\nExit _\nFor\nEnd If\n", "If True Then\nExit For\nElse\nExit Sub\nElseIf False Then\nExit Function\nEnd If\n"} {
		for _, before := range []bool{false, true} {
			stmts := "If unresolved Then\nExit Function\nElse\nExit For\nEnd If\n"
			if before {
				stmts = uncertain + stmts
			} else {
				stmts += uncertain
			}
			r := checked(t, body("Dim i As Long\nDim I As Long\nFor i = 1 To 2\n"+stmts+"Next i\n"))
			if !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local"}) || len(r.exits) != 0 || len(r.Gaps) == 0 || r.ir.coverage.complete() {
				t.Fatalf("FI05/06 %q: codes=%v exits=%d gaps=%v", stmts, codes(r), len(r.exits), r.Gaps)
			}
		}
	}
	text := body("Dim i As Long\nFor i = 1 To 2\nIf True Then\nExit Function\nElse\nExit For\nEnd If\nNext i\n")
	unknown, err := Check(Input{"ExperimentProject", "ModuleOne", text, false})
	if err != nil || len(unknown.exits) != 0 || len(unknown.Violations) != 0 || len(unknown.Gaps) == 0 {
		t.Fatal("unknown attributes acquired Exit proof")
	}
	for _, outside := range []string{"Const hidden As Long = 1\n", "Sub Broken()\n", "x =\n"} {
		for _, module := range []string{outside + text, text + outside} {
			r := checked(t, module)
			if len(r.exits) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
				t.Fatal("unknown module acquired Exit proof")
			}
		}
	}
	// A copied If still checks its condition when its other arm hides a declaration.
	// IX01: only the later, independently bounded If proves a procedure mismatch;
	// the Exit inside the unknown For/If remains deferred.
	r := checked(t, body("Dim i As Long\nDim I As Long\nFor i = 1 To 2\nIf unresolved Then\nExit Function\nElse\nConst hidden As Long = 1\nEnd If\nNext i\nIf unresolved Then\nExit Function\nEnd If\n"))
	conditions := 0
	for _, g := range r.Gaps {
		if g.Code == "compile.if-condition-unverified" {
			conditions++
		}
	}
	if conditions != 2 || len(r.exits) != 0 || !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local", "compile.exit-procedure-mismatch"}) {
		t.Fatal("condition/following checks or independent duplicate lost")
	}
	a, b := r.Violations[1].Span.Bounds()
	if a != strings.LastIndex(r.ir.source.Text(), "Exit Function") || b-a != len("Exit Function") {
		t.Fatal("mismatch escaped its known sibling boundary")
	}
}

func TestForIfExistingCallsAndProcedureIdentity(t *testing.T) {
	caller := "Option Explicit\nFunction Work() As Long\nDim i As Long\nDim n As Long\nFor i = 1 To 2\nIf i > 0 Then\nn = Calc(i)\nCall Other.Accept(i)\nExit Function\nElse\nWork = i + 1\nCall Other.Accept(1)\nExit For\nEnd If\nNext i\nEnd Function\nFunction Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\nSub Another()\nDim i As Long\nFor i = 1 To 2\nIf True Then\nExit Sub\nElse\nExit For\nEnd If\nNext i\nEnd Sub\n"
	p, err := NewProjectWithReferenceNames("ExperimentProject", []ModuleInput{{"FirstModule", caller, true}, {"Other", "Option Explicit\nSub Accept(ByVal x As Long)\nEnd Sub\n", true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	r := pr.Modules[0].Result
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.Calls) != 3 || len(r.ValueAssignments) != 3 || len(r.exits) != 4 || !r.ir.coverage.complete() {
		t.Fatalf("FI01/02: %+v", r)
	}
	first, last := r.ir.procedures[0], r.ir.procedures[2]
	if first.operations[0].loop.body[0].branch.then[2].exit.procedure != first.id || last.operations[0].loop.body[0].branch.then[0].exit.procedure != last.id || first.id == last.id || first.operations[0].span == last.operations[0].span {
		t.Fatal("procedure identities merged")
	}
}

func TestForIfSyntheticAbsencePreservesIndependentChecks(t *testing.T) {
	text := body("Dim i As Long\nFor i = 2 To 1\nIf unresolved Then\nExit For\ny = 1\nElse\ny = 2\nEnd If\ny = 3\nNext i\ny = 4\n")
	p := targetProject(t, text)
	assertUndeclared(t, p, 0)
	r := assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "y")}), 4).Modules[0].Result
	if len(r.exits) != 1 || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool { return g.Code == "compile.if-condition-unverified" }) || r.ir.coverage.complete() {
		t.Fatal("synthetic absence erased independent lexical/condition evidence")
	}
	// The same synthetic fact cannot establish absence through a hidden declaration.
	p = targetProject(t, strings.Replace(text, "Else\n", "Else\nConst hidden As Long = 1\n", 1))
	r = assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "y")}), 0).Modules[0].Result
	if len(r.exits) != 0 || len(r.Gaps) == 0 {
		t.Fatal("unknown scope acquired name/Exit proof")
	}
}
