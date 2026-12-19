package compile

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// EX01..07 expectations were derived independently in the design note.
func TestExitProcedureAssociation(t *testing.T) {
	for _, function := range []bool{false, true} {
		word, head, tail, kind := "Sub", "Sub Work()\n", "End Sub\n", syntax.ExitSub
		if function {
			word, head, tail, kind = "Function", "Function Work() As Long\n", "End Function\n", syntax.ExitFunction
		}
		for _, nl := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\ufeff"} {
				statement := "eXiT\t" + strings.ToUpper(word)
				text := bom + strings.ReplaceAll("Option Explicit\n' 日本語😀\n"+head+"Dim x As Long\nx = 1\n\t"+statement+" ' trailing\nx = 2\n"+statement+"\n"+tail, "\n", nl)
				p, err := NewProject("ExperimentProject", []ModuleInput{{"ModuleOne", text, true}})
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					project, err := CheckProject(p)
					if err != nil {
						t.Fatal(err)
					}
					single, err := Check(Input{"ExperimentProject", "ModuleOne", text, true})
					if err != nil {
						t.Fatal(err)
					}
					if len(project.Gaps) != 2 || project.ir.complete() {
						t.Fatal("EX07 project scope widened")
					}
					for _, r := range []Result{single, project.Modules[0].Result} {
						if len(r.exits) != 2 || len(r.Assignments) != 2 || len(r.Violations) != 0 || len(r.Gaps) != 0 || !r.ir.coverage.complete() {
							t.Fatalf("EX01: %+v", r)
						}
						proc := r.ir.procedures[0]
						if len(proc.operations) != 4 || proc.operations[0].assignment == nil || proc.operations[2].assignment == nil {
							t.Fatalf("EX04 operations: %+v", proc.operations)
						}
						for i, op := range []boundOperation{proc.operations[1], proc.operations[3]} {
							if op.exit == nil || op.exit.kind != kind || op.exit.procedure != proc.id || op.exit.procedure.role != boundProcedureRole || op.span != r.exits[i].span || op.assignment != nil {
								t.Fatalf("EX01 target: %+v", op)
							}
							start, end := op.span.Bounds()
							want := strings.Index(text, statement)
							if i == 1 {
								want = strings.LastIndex(text, statement)
							}
							if start != want || end != want+len(statement) || text[start:end] != statement || op.span.Source() != r.ir.source || r.exits[i].procedure.Span != proc.id.declaration {
								t.Fatal("EX03 original span/owner lost")
							}
						}
						if function && (proc.result.role != boundResultRole || proc.result == proc.operations[1].exit.procedure) {
							t.Fatal("EX01 result confused with termination target")
						}
					}
				}
			}
		}
	}
}

func TestExitMismatch(t *testing.T) {
	for _, tc := range []struct{ head, statement, tail string }{
		{"Sub Work()\n", "Exit Function", "End Sub\n"},
		{"Function Work() As Long\n", "Exit Sub", "End Function\n"},
	} {
		text := "\ufeffOption Explicit\r\n' 日本語😀\r\n" + strings.ReplaceAll(tc.head+tc.statement+"\n"+tc.tail, "\n", "\r\n")
		p, err := NewProject("ExperimentProject", []ModuleInput{{"ModuleOne", text, true}})
		if err != nil {
			t.Fatal(err)
		}
		project, err := CheckProject(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []Result{checked(t, text), project.Modules[0].Result} {
			if !slices.Equal(codes(r), []diagnostic.Code{"compile.exit-procedure-mismatch"}) || len(r.exits) != 0 || len(r.Gaps) != 0 || len(r.ir.coverage.holes) != 1 || len(r.ir.procedures[0].operations) != 0 {
				t.Fatalf("EX02: %+v", r)
			}
			v := r.Violations[0]
			start, end := v.Span.Bounds()
			ps, pe := v.Previous.Bounds()
			if start != strings.Index(text, tc.statement) || end != start+len(tc.statement) || text[ps:pe] != "Work" || v.Span.Source() != v.Previous.Source() || !reflect.DeepEqual(r.ir.coverage.violations, r.Violations) {
				t.Fatal("EX02 sites/evidence lost")
			}
		}
	}
}

func TestExitContinuesStaticChecking(t *testing.T) {
	// Function results remain ordinary checked assignments on both sides.
	result := checked(t, "Option Explicit\nFunction Work() As Long\nWork = 1\nExit Function\nWork = 2\nEnd Function\n")
	if len(result.ValueAssignments) != 2 || len(result.exits) != 1 || len(result.Gaps) != 0 || len(result.Violations) != 0 {
		t.Fatalf("EX04 Function result checks stopped: %+v", result)
	}
	proc := result.ir.procedures[0]
	if len(proc.operations) != 3 || proc.operations[0].assignment.target.id != proc.result || proc.operations[2].assignment.target.id != proc.result || proc.operations[1].exit.procedure != proc.id {
		t.Fatal("EX04 Function result/termination identities lost")
	}
	for _, before := range []bool{true, false} {
		statements := "Dim x As Long\nDim X As Long\n"
		if before {
			statements = "Exit Sub\n" + statements
		} else {
			statements += "Exit Sub\n"
		}
		r := checked(t, body(statements))
		if !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local"}) || len(r.exits) != 1 {
			t.Fatalf("EX04 duplicate: %+v", r)
		}
	}
	text := "Option Explicit\nSub Work()\nDim x As Long\nx = Calculate(1, 2)\nExit Sub\nx = Calculate(3, 4)\nEnd Sub\nFunction Calculate(ByVal incoming As Long) As Long\nEnd Function\n"
	r := checked(t, text)
	if !slices.Equal(codes(r), []diagnostic.Code{"compile.argument-count", "compile.argument-count"}) || len(r.exits) != 1 {
		t.Fatalf("EX04 calls: %+v", r)
	}
	for _, unknown := range []string{"Exit Sub", "Exit Function"} {
		for _, after := range []bool{true, false} {
			stmts := "Const hidden As Long = 1\nDim x As Long\nDim X As Long\n"
			if after {
				stmts += unknown + "\n"
			} else {
				stmts = unknown + "\n" + stmts
			}
			r := checked(t, body(stmts))
			if !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local"}) || len(r.exits) != 0 || len(r.Gaps) == 0 {
				t.Fatalf("EX05 independent violation lost: %+v", r)
			}
		}
	}
}

func TestExitUncertainContext(t *testing.T) {
	for _, statement := range []string{"Exit Sub\n", "Exit Function\n"} {
		for _, unknown := range []string{"Const hidden As Long = 1\n", "x =\n", "If True Then\nIf False Then\nEnd If\nEnd If\n", "For Each i In items\nNext i\n", "#If FLAG Then\nDim x As Long\n#End If\n"} {
			for _, before := range []bool{false, true} {
				statements := statement + unknown
				if before {
					statements = unknown + statement
				}
				r := checked(t, body(statements))
				want := []diagnostic.Code(nil)
				if unknown == "x =\n" {
					want = []diagnostic.Code{"compile.syntax.missing-let-expression"}
				}
				if len(r.exits) != 0 || !slices.Equal(codes(r), want) || len(r.Gaps) == 0 || r.ir.coverage.complete() {
					t.Fatalf("EX05 %q: %+v", statements, r)
				}
				for _, proc := range r.ir.procedures {
					for _, op := range proc.operations {
						if op.exit != nil {
							t.Fatal("EX05 unknown scope acquired termination")
						}
					}
				}
			}
		}
		for _, outside := range []string{"Const hidden As Long = 1\n", "Sub Broken()\n", "' continued _\nSub Broken()\n"} {
			for _, before := range []bool{false, true} {
				text := body(statement) + outside
				if before {
					text = outside + body(statement)
				}
				r := checked(t, text)
				if len(r.exits) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
					t.Fatalf("EX05 module boundary %q: %+v", text, r)
				}
			}
		}
		r, err := Check(Input{"ExperimentProject", "ModuleOne", body(statement), false})
		if err != nil || len(r.exits) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("EX05 attributes: %+v %v", r, err)
		}
	}
}

func TestExitPreservesFlatLabelNamespace(t *testing.T) {
	r := checked(t, body("GoTo finish\nExit Sub\nfinish:\nExit Sub\n"))
	if len(r.exits) != 2 || len(r.Jumps) != 1 || len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
		t.Fatalf("EX04 flat label namespace changed: %+v", r)
	}
	ops := r.ir.procedures[0].operations
	if len(ops) != 4 || ops[0].jump == nil || ops[1].exit == nil || ops[2].label == nil || ops[3].exit == nil {
		t.Fatal("EX04 selected source order changed")
	}
}

func TestExitDeferredShapesAndBranches(t *testing.T) {
	// The ordinary one-level If/For cases move to SX01..07 in item 160.
	for _, stmt := range []string{"Exit Property\n", "Exit _\nSub\n", "ExitSub\n", "Exit Sub: Exit Sub\n", "finish: Exit Sub\n", "Dim x As Long: Exit Sub\n", "Exit Sub Exit Function\n", "Exit Sub()\n", "If True Then Exit Sub\n", "Select Case 1\nCase 1\nExit Sub\nEnd Select\n"} {
		r := checked(t, body(stmt))
		if len(r.exits) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 || r.ir.coverage.complete() {
			t.Fatalf("EX06 %q: %+v", stmt, r)
		}
		var visit func([]boundOperation)
		visit = func(ops []boundOperation) {
			for _, op := range ops {
				if op.exit != nil {
					t.Fatal("EX06 nested exit leaked")
				}
				if op.branch != nil {
					visit(op.branch.then)
					visit(op.branch.otherwise)
				}
				if op.loop != nil {
					visit(op.loop.body)
				}
			}
		}
		for _, p := range r.ir.procedures {
			visit(p.operations)
		}
	}
	for _, text := range []string{"Option Explicit\nExit Sub\n", "Option Explicit\nProperty Get Work() As Long\nExit Function\nEnd Property\n"} {
		r := checked(t, text)
		if len(r.exits) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("EX06 outside supported procedure: %+v", r)
		}
	}
}

func TestExitProcedureAndModuleIdentity(t *testing.T) {
	text := body("Exit Sub\n") + "Function Evaluate() As Long\nExit Function\nEnd Function\nSub Other()\nConst hidden As Long = 1\nEnd Sub\n"
	p, err := NewProject("ExperimentProject", []ModuleInput{{"FirstModule", text, true}, {"SecondModule", text, true}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[boundID]bool{}
	for _, module := range r.Modules {
		c := module.Result
		if len(c.exits) != 2 || len(c.Violations) != 0 || len(c.Gaps) == 0 {
			t.Fatalf("EX07: %+v", c)
		}
		for _, proc := range c.ir.procedures[:2] {
			id := proc.operations[0].exit.procedure
			if id != proc.id || ids[id] || id.declaration.Source() != module.Source {
				t.Fatal("EX07 target identities merged")
			}
			ids[id] = true
		}
	}
}

func TestExitKeepsInitialBodyScope(t *testing.T) {
	for _, text := range []string{body("Dim x As Long\nx = 1\nExit Sub\n"), "Option Explicit\nFunction Work() As Long\nExit Function\nEnd Function\n"} {
		p, err := NewProject("ExperimentProject", []ModuleInput{{"ModuleOne", text, true}})
		if err != nil {
			t.Fatal(err)
		}
		r, err := CheckStandardModuleBody(p)
		if err != nil || r.Body.Complete() || r.Body.Verdict() != "indeterminate" || len(r.Body.Checks) != 6 || len(r.Project.Gaps) != 2 {
			t.Fatalf("EX07 initial scope widened: %+v %v", r, err)
		}
	}
}
