package compile

import (
	"strings"
	"testing"
)

func TestForNextNumericContextsAndStructure(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		for _, step := range []string{"", " Step 0", " Step 0 - 1", " Step (i + 1)"} {
			text := strings.ReplaceAll(body("' 日本語😀\nDim i As Long\nDim n As Long\nn = 0\nFor i = (32767 + 1) To n * 2"+step+"\nn = i + 1\nNext I\nn = 2\n"), "\n", eol)
			p := projectChecked(t, ModuleInput{"Sample", text, true})
			for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
				if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.loops) != 1 || !r.ir.coverage.complete() {
					t.Fatalf("FN01/03/07: %+v", r)
				}
				ops := r.ir.procedures[0].operations
				if len(ops) != 3 || ops[0].assignment == nil || ops[1].loop == nil || ops[2].assignment == nil {
					t.Fatalf("FN04 flattened loop: %+v", ops)
				}
				b := ops[1].loop
				if len(b.body) != 1 || b.body[0].assignment.value.binary == nil || b.counter.id != b.next || b.counter.id != b.body[0].assignment.value.binary.left.declaration {
					t.Fatalf("FN02/04 declaration identity: %+v", b)
				}
				if b.start.value.typ != "Integer" || b.start.value.group.binary.operator.Text != "+" || b.limit.value.typ != "Long" || *b.start.conversion != (letConversion{"Integer", "Double"}) || *b.limit.conversion != (letConversion{"Long", "Double"}) {
					t.Fatalf("FN01 conversion/context: %+v", b)
				}
				if step == "" {
					if !b.defaultStep || b.step.value.site.Span.HasLocation() || b.step.value.typ != "Integer" || *b.step.conversion != (letConversion{"Integer", "Double"}) {
						t.Fatalf("FN03 default: %+v", b)
					}
				} else if b.defaultStep || !b.step.value.site.Span.HasLocation() || b.step.conversion.to != "Double" {
					t.Fatalf("FN03 explicit step: %+v", b)
				}
				for _, site := range []boundValue{b.start.value, b.limit.value, b.step.value} {
					if !site.site.Span.HasLocation() {
						continue
					}
					start, end := site.site.Span.Bounds()
					if text[start:end] != site.site.Text || site.site.Span.Source() != r.ir.source {
						t.Fatal("FN07 expression source")
					}
				}
				start, end := b.nextSite.Span.Bounds()
				if text[start:end] != "Next I" || b.nextSite.Span.Source() != r.ir.source {
					t.Fatal("FN07 Next source")
				}
			}
		}
	}
}

func TestForNextOmittedNameEmptyBodyAndSequential(t *testing.T) {
	r := checked(t, body("Dim i As Long\nFor i = 0 To 0\nNext\nFor i = 2 To 1 Step 0\nNext i\n"))
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() || len(r.ir.procedures[0].operations) != 2 {
		t.Fatalf("FN02/03: %+v", r)
	}
	b := r.ir.procedures[0].operations[0].loop
	if b == nil || b.next != (boundID{}) || b.nextName.Span.HasLocation() || len(b.body) != 0 {
		t.Fatalf("FN02 omitted name fabricated: %+v", b)
	}
}

func TestForNextMismatchOnlyResolvedIdentity(t *testing.T) {
	text := body("Dim i As Long\nDim j As Long\nFor i = 1 To 2\nNext j\n")
	for _, r := range []Result{checked(t, text), projectChecked(t, ModuleInput{"Sample", text, true}).Modules[0].Result} {
		if len(r.Violations) != 1 || r.Violations[0].Code != "compile.for-next-mismatch" || len(r.Gaps) != 0 || r.ir.coverage.complete() {
			t.Fatalf("FN02 definite mismatch: %+v", r)
		}
		v := r.Violations[0]
		a, b := v.Span.Bounds()
		c, d := v.Previous.Bounds()
		if text[a:b] != "j" || text[c:d] != "i" || a != strings.LastIndex(text, "j") {
			t.Fatal("FN02 mismatch sites")
		}
	}
	for _, statements := range []string{
		"Dim i As Long\nFor i = 1 To 2\nNext unknown\n",
		"For i = 1 To 2\nNext j\nDim i As Long\nDim j As Long\n",
		"Dim i As Long\nDim j As Long\nFor i = 1 To 2\nConst hidden = 1\nNext j\n",
		"Dim i As Long\nDim j As Long\nFor i = 1 To 2\nNext j\nGoTo missing\n",
		"Dim i As Long\nDim j As Long\nbefore:\nFor i = 1 To 2\nNext j\n",
	} {
		r := checked(t, body(statements))
		if len(r.Gaps) == 0 || len(r.Violations) != 0 || r.ir.coverage.complete() {
			t.Fatalf("FN05/06 guessed mismatch %q: %+v", statements, r)
		}
	}
}

func TestForNextUnsupportedIsIncomplete(t *testing.T) {
	for _, statements := range []string{
		"Dim i As Boolean\nFor i = 1 To 2\nNext i\n",
		"Dim i As Long\nFor i = True To 2\nNext i\n",
		"Dim i As Long\nFor i = 1 To 32768\nNext i\n",
		"Dim i As Long\nFor i = 1 To 2 Step Null\nNext i\n",
		"Dim i As Long\nFor i = 1 To missing\nNext i\n",
		"Dim i As Long\nFor i = 1 To 2\nIf True Then\nIf False Then\ni = 1\nEnd If\nEnd If\nNext i\n",
		"Dim i As Long\nFor i = 1 To 2\nDim hidden As Long\nNext i\n",
		"Dim i As Long\nFor i = 1 To 2\ninside:\ni = 1\nNext i\n",
		"Dim i As Long\nFor i = 1 To 2\nFor j = 1 To 2\ni = 1\nNext j, i\n",
		"Dim i As Long\nFor Each i In things\ni = 1\nNext i\n",
		"Dim i As Long\nFor i = 1 To 2\nNext i, j\n",
		"Dim i As Long\nFor i = 1 To 2: i = 1: Next i\n",
		"Dim i As Long\nFor i = 1 To 2\ni = 1\nNext obj.i\n",
	} {
		r := checked(t, body(statements))
		if len(r.Gaps) == 0 || len(r.Violations) != 0 || r.ir.coverage.complete() {
			t.Fatalf("FN05 unsupported accepted %q: %+v", statements, r)
		}
	}
	r := checked(t, "Option Explicit\nSub Work(ByVal i As Long)\nFor i = 1 To 2\nNext i\nEnd Sub\n")
	if len(r.Gaps) == 0 || len(r.Violations) != 0 || r.ir.coverage.complete() {
		t.Fatalf("FN05 parameter counter: %+v", r)
	}
	r = checked(t, body("Dim i As Long\nDim i As Long\nFor i = 1 To 2\nNext i\n"))
	if len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-local" || len(r.Gaps) == 0 || r.ir.coverage.complete() {
		t.Fatalf("FN05 duplicate counter: %+v", r)
	}
}

func TestForNextBodyCheckedWithoutExecution(t *testing.T) {
	r := checked(t, body("Dim i As Long\nFor i = 2 To 1\ni = 32768\nNext i\n"))
	if len(r.Gaps) != 1 || r.Gaps[0].Code != "compile.unsupported-literal" || len(r.Violations) != 0 || r.ir.coverage.complete() || len(r.ir.procedures[0].operations) != 1 || r.ir.procedures[0].operations[0].loop == nil {
		t.Fatalf("FN04 skipped body: %+v", r)
	}
	text := "Option Explicit\nFunction Work(ByVal n As Long) As Long\nDim i As Long\nDim flag As Boolean\nDim value As Long\nFor i = n To n + 1\nflag = i > n\nvalue = Calc(i)\nWork = i\nNext i\nEnd Function\nFunction Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\n"
	for _, r := range []Result{checked(t, text), projectChecked(t, ModuleInput{"Sample", text, true}).Modules[0].Result} {
		if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
			t.Fatalf("FN01/04 existing Function/comparison: %+v", r)
		}
		b := r.ir.procedures[0].operations[0].loop
		if len(b.body) != 3 || b.body[0].assignment.value.typ != "Boolean" || b.body[1].assignment.value.call == nil || b.body[2].assignment.target.id != r.ir.procedures[0].result {
			t.Fatalf("FN04 existing evidence: %+v", b)
		}
	}
}

func TestForNextUnknownScopeBlocksExistingBindings(t *testing.T) {
	for _, hidden := range []string{"Dim Calc As Long", "Dim Other As Long", "inside:", "GoTo missing", "Const hidden = 1"} {
		text := body("Dim i As Long\nDim n As Long\nn = Calc(1)\nCall Other.Accept(1)\nFor i = 1 To 2\n"+hidden+"\nNext i\nn = Calc(2)\nCall Other.Accept(2)\n") + "Function Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\n"
		p, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{{"Sample", text, true}, {"Other", "Option Explicit\nSub Accept(ByVal x As Long)\nEnd Sub\n", true}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := targetChecked(t, p).Modules[0].Result
		if len(r.Gaps) == 0 || len(r.Violations) != 0 || len(r.Calls) != 0 || r.ir.coverage.complete() {
			t.Fatalf("FN06 hidden scope %q: %+v", hidden, r)
		}
	}
}

func TestForNextProjectCallsAndSnapshotOwnership(t *testing.T) {
	caller := body("Dim i As Long\nFor i = 0 To 1\nCall Other.Accept(i)\nNext\n")
	callee := "Option Explicit\nSub Accept(ByVal x As Long)\nEnd Sub\n"
	p, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{{"Sample", caller, true}, {"Other", callee, true}, {"Again", caller, true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []ProjectResult{a, b} {
		for _, index := range []int{0, 2} {
			r := result.Modules[index].Result
			if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() || len(r.Calls) != 1 {
				t.Fatalf("FN04/07 qualified: %+v", r)
			}
			loop := r.ir.procedures[0].operations[0].loop
			if len(loop.body) != 1 || loop.body[0].call == nil || loop.body[0].call.arguments[0].value.declaration != loop.counter.id || loop.body[0].call.fact.Declaration.Span.Source() != result.Modules[1].Result.ir.source {
				t.Fatal("FN07 cross-module ownership")
			}
		}
		if result.Modules[0].Result.ir.procedures[0].operations[0].loop.counter.id == result.Modules[2].Result.ir.procedures[0].operations[0].loop.counter.id {
			t.Fatal("FN07 same text merged snapshots")
		}
	}
	if a.Modules[0].Result.ir.source != b.Modules[0].Result.ir.source || a.ir.complete() {
		t.Fatal("FN07 recheck source or whole-project claim")
	}
}

func TestForNextBodyViolationsAndSyntheticAbsence(t *testing.T) {
	text := body("Dim i As Long\nDim n As Long\nFor i = 2 To 1\nn = Calc(1, 2)\nNext\n") + "Function Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\n"
	r := checked(t, text)
	if len(r.Violations) != 1 || r.Violations[0].Code != "compile.argument-count" || r.ir.coverage.complete() {
		t.Fatalf("FN04 body violation: %+v", r)
	}
	p := targetProject(t, body("Dim i As Long\nFor i = 2 To 1\ny = 1\nNext\n"))
	assertUndeclared(t, p, 0)
	r = assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "y")}), 1).Modules[0].Result
	if r.ir.coverage.complete() || r.ir.procedures[0].operations[0].loop == nil {
		t.Fatal("FN04 synthetic absence lost coverage")
	}
}
