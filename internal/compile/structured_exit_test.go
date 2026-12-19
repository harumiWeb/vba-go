package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestStructuredExitAssociation(t *testing.T) {
	for _, function := range []bool{false, true} {
		head, tail, exit := "Sub Work()", "End Sub", "Exit Sub"
		if function {
			head, tail, exit = "Function Work() As Long", "End Function", "Exit Function"
		}
		for _, nl := range []string{"\n", "\r\n"} {
			text := "\ufeff" + strings.ReplaceAll("Option Explicit\n' 日本語😀\n"+head+"\nDim i As Long\nIf False Then\n"+exit+"\ni = 1\nElse\n"+exit+"\ni = 2\nEnd If\nFor i = 2 To 1\n"+exit+"\neXiT\tFoR\ni = 3\nNext i\ni = 4\n"+tail+"\n", "\n", nl)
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
					if len(r.exits) != 4 || len(r.Assignments) != 4 || len(r.Violations) != 0 || len(r.Gaps) != 0 || !r.ir.coverage.complete() {
						t.Fatalf("SX01/04: %+v", r)
					}
					ops := r.ir.procedures[0].operations
					if len(ops) != 3 || ops[0].branch == nil || ops[1].loop == nil || ops[2].assignment == nil || len(ops[0].branch.then) != 2 || len(ops[0].branch.otherwise) != 2 || len(ops[1].loop.body) != 3 {
						t.Fatal("structured exits flattened or later statements lost")
					}
					for i, op := range []boundOperation{ops[0].branch.then[0], ops[0].branch.otherwise[0], ops[1].loop.body[0], ops[1].loop.body[1]} {
						if op.exit == nil || op.span != r.exits[i].span || op.span.Source() != r.ir.source || op.assignment != nil {
							t.Fatal("Exit span/ownership lost")
						}
						a, b := op.span.Bounds()
						if i == 3 {
							if op.exit.kind != syntax.ExitFor || op.exit.loop != ops[1].span || op.exit.procedure != (boundID{}) || text[a:b] != "eXiT\tFoR" {
								t.Fatal("Exit For did not select the containing loop")
							}
						} else {
							if op.exit.procedure != r.ir.procedures[0].id || op.exit.loop != (source.Span{}) || op.exit.procedure == r.ir.procedures[0].result || text[a:b] != exit {
								t.Fatal("procedure termination confused with loop or result")
							}
						}
					}
				}
				if project.Modules[0].Result.exits[3].loop == project.Modules[1].Result.exits[3].loop {
					t.Fatal("same bytes in different modules merged loop targets")
				}
			}
		}
	}
}

func TestStructuredExitMismatchAndUnknown(t *testing.T) {
	for _, statement := range []string{"Exit Function", "Exit For"} {
		code := diagnostic.Code("compile.exit-procedure-mismatch")
		if statement == "Exit For" {
			code = "compile.exit-for-without-loop"
		}
		for _, condition := range []string{"False", "unresolved", "1", "True And False"} {
			text := body("If " + condition + " Then\n" + statement + "\nElse\n" + statement + "\nEnd If\n")
			r := checked(t, text)
			if !slices.Equal(codes(r), []diagnostic.Code{code, code}) || len(r.exits) != 0 {
				t.Fatalf("SX02/03 %s: %+v", condition, r)
			}
			for _, v := range r.Violations {
				a, b := v.Span.Bounds()
				c, d := v.Previous.Bounds()
				if text[a:b] != statement || text[c:d] != "Calculate" {
					t.Fatal("violation sites lost")
				}
			}
		}
		for _, uncertain := range []string{"Const hidden As Long = 1\n", "If True Then\nIf False Then\nExit Sub\nEnd If\nEnd If\n", "For Each i In items\nExit For\nNext i\n", "Do\nExit For\nLoop\n", "#If FLAG Then\nExit Sub\n#End If\n", "x =\n"} {
			for _, before := range []bool{false, true} {
				selected := "If True Then\n" + statement + "\nEnd If\n"
				if before {
					selected = uncertain + selected
				} else {
					selected += uncertain
				}
				r := checked(t, body(selected))
				if len(r.Violations) != 0 || len(r.exits) != 0 || len(r.Gaps) == 0 || r.ir.coverage.complete() {
					t.Fatalf("SX03 %q: %+v", selected, r)
				}
			}
		}
	}
	// A sibling loop never encloses this Exit For.
	r := checked(t, body("Dim i As Long\nFor i = 1 To 2\nNext i\nExit For\n"))
	if !slices.Equal(codes(r), []diagnostic.Code{"compile.exit-for-without-loop"}) || len(r.exits) != 0 {
		t.Fatalf("SX02 sibling: %+v", r)
	}
}

func TestStructuredExitContinuesChecking(t *testing.T) {
	text := "Option Explicit\nSub Work()\nDim i As Long\nIf unresolved Then\nExit Function\ni = Calculate(1, 2)\nElse\nExit Sub\ni = Calculate(3, 4)\nEnd If\nFor i = 2 To 1\nExit For\ni = Calculate(5, 6)\nNext i\ni = Calculate(7, 8)\nEnd Sub\nFunction Calculate(ByVal incoming As Long) As Long\nEnd Function\n"
	r := checked(t, text)
	if slices.Index(codes(r), diagnostic.Code("compile.exit-procedure-mismatch")) < 0 || len(r.Violations) != 5 || len(r.exits) != 2 || len(r.Gaps) == 0 {
		t.Fatalf("SX03/04: %+v", r)
	}
	if r.ir.procedures[0].operations[0].branch.conversion != nil {
		t.Fatal("unknown condition conversion invented")
	}
	for _, stmt := range []string{"Exit Sub", "Exit Function", "Exit For"} {
		r := checked(t, body("Dim i As Long\nDim I As Long\nIf unresolved Then\n"+stmt+"\nElse\nConst hidden As Long = 1\nEnd If\n"))
		if !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local"}) || len(r.exits) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("SX03 independent duplicate: %+v", r)
		}
	}
	// The inverse procedure mismatch also survives an unknown Boolean conversion.
	r = checked(t, "Option Explicit\nFunction Work() As Long\nIf unresolved Then\nExit Sub\nEnd If\nEnd Function\n")
	if !slices.Equal(codes(r), []diagnostic.Code{"compile.exit-procedure-mismatch"}) {
		t.Fatalf("SX02 inverse: %+v", r)
	}
}

func TestStructuredExitPendingShapes(t *testing.T) {
	for _, stmts := range []string{"If True Then\nIf False Then\nExit Do\nEnd If\nEnd If\n", "If True Then\nExit Property\nEnd If\n", "If True Then Exit Sub\n", "If True Then\nExit Sub\nElse\nExit Sub\nElseIf False Then\nExit Sub\nEnd If\n", "If True Then\nExit Sub: Exit Sub\nEnd If\n", "If True Then\nExit _\nSub\nEnd If\n", "For i = 1 To 2\nIf True Then\nIf False Then\nExit For\nEnd If\nEnd If\nNext i\n", "If True Then\nFor i = 1 To 2\nExit For\nNext i\nEnd If\n"} {
		r := checked(t, body("Dim i As Long\n"+stmts))
		if len(r.exits) != 0 || len(r.Gaps) == 0 || len(r.Violations) != 0 {
			t.Fatalf("SX06 %q: %+v", stmts, r)
		}
	}
}

func TestStructuredExitLoopTargetsAndEvidence(t *testing.T) {
	// Reusing the counter never merges separate lexical loop targets.
	text := body("Dim i As Long\nFor i = 1 To 2\nExit For\nExit Sub\nNext i\nFor i = 2 To 1\nExit For\nExit Sub\nNext i\n") + "Sub Other()\nDim i As Long\nFor i = 1 To 2\nExit For\nExit Sub\nNext i\nEnd Sub\n"
	r := checked(t, text)
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.exits) != 6 {
		t.Fatalf("SX01 targets: exits=%d gaps=%v codes=%v", len(r.exits), r.Gaps, codes(r))
	}
	seen := map[source.Span]bool{}
	for _, proc := range r.ir.procedures {
		for _, op := range proc.operations {
			if op.loop == nil || len(op.loop.body) != 2 {
				t.Fatal("loop structure lost")
			}
			x, ret := op.loop.body[0].exit, op.loop.body[1].exit
			if x == nil || ret == nil || x.loop != op.span || seen[x.loop] || ret.procedure != proc.id || x.loop == op.loop.counter.id.declaration || x.loop == op.loop.next.declaration {
				t.Fatal("target priority or distinct loop/procedure identities lost")
			}
			seen[x.loop] = true
		}
	}
	// A known lexical For remains a target despite incomplete operand lookup.
	r = checked(t, body("Dim i As Long\nFor i = unresolved To 2\nExit For\nNext i\n"))
	if len(r.exits) != 1 || len(r.Gaps) == 0 || len(r.Violations) != 0 || r.ir.coverage.complete() || r.ir.procedures[0].operations[0].loop.start.conversion != nil {
		t.Fatal("unknown For expression erased lexical evidence or its gap")
	}
	// An independent Next identity mismatch survives Exit For in the body.
	r = checked(t, body("Dim i As Long\nDim j As Long\nFor i = 1 To 2\nExit For\nNext j\n"))
	if len(r.exits) != 1 || !slices.Equal(codes(r), []diagnostic.Code{"compile.for-next-mismatch"}) {
		t.Fatalf("existing Next mismatch lost: %v", codes(r))
	}
	for _, stmts := range []string{"If True Then\nExit Function\nEnd If\n", "For i = 1 To 2\nExit For\nNext i\n", "If True Then\nExit For\nEnd If\n"} {
		text := body(stmts)
		unknown, err := Check(Input{"ExperimentProject", "ModuleOne", text, false})
		if err != nil || len(unknown.exits) != 0 || len(unknown.Violations) != 0 || len(unknown.Gaps) == 0 {
			t.Fatal("unknown attributes acquired a target/negative proof")
		}
		for _, outside := range []string{"Const hidden As Long = 1\n", "Sub Broken()\n"} {
			for _, module := range []string{outside + text, text + outside} {
				unknown := checked(t, module)
				if len(unknown.exits) != 0 || len(unknown.Violations) != 0 || len(unknown.Gaps) == 0 {
					t.Fatal("unknown module acquired a target/negative proof")
				}
			}
		}
	}
}
