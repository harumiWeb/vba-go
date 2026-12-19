package compile

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// ML expectations are specified in m1-module-long-expectations.md, not observed
// Microsoft results. simpleResults exercises Check and repeated CheckProject.
func TestModuleLongFileAndIR(t *testing.T) {
	data, err := os.ReadFile("../cmd/compilecheck/testdata/module-long.bas")
	if err != nil {
		t.Fatal(err)
	}
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", nl)
		for _, r := range simpleResults(t, text, true) {
			if len(r.Violations) != 0 || len(r.Gaps) != 0 || len(r.Assignments) != 1 || len(r.ValueAssignments) != 4 || len(r.Calls) != 1 || !r.Calls[0].ArgumentsChecked || !r.ir.coverage.complete() {
				t.Fatalf("ML01/07/12 facts: %+v", r)
			}
			ops := r.ir.procedures[0].operations
			if len(ops) != 4 || len(r.ir.procedures[1].operations) != 1 {
				t.Fatal("module declarations became executable operations")
			}
			total := ops[0].assignment.target.id
			offset := ops[1].assignment.target.id
			requireBoundSymbol(t, r.ir, total, boundModuleVariableRole, "total")
			requireBoundSymbol(t, r.ir, offset, boundModuleVariableRole, "offset")
			if ops[1].assignment.value.declaration != total || ops[2].assignment.target.id != total || ops[2].assignment.value.binary.left.declaration != total || ops[2].assignment.value.binary.right.binary.left.declaration != offset || ops[3].assignment.target.id != total || ops[3].assignment.value.call.arguments[0].value.declaration != total || r.ir.procedures[1].operations[0].assignment.value.binary.left.declaration != total {
				t.Fatal("module values/locations/arguments lost shared declaration IDs")
			}
			for _, id := range []boundID{total, offset} {
				s := r.ir.symbols[id]
				if s.typ.Text != "Long" || s.owner != (boundID{}) || s.kind != syntax.ModuleVariable {
					t.Fatalf("module symbol scope/type: %+v", s)
				}
				assertFunctionSite(t, s.name.Span, r.ir.source, s.name.Text, strings.Index(text, s.name.Text+" As Long"))
			}
		}
	}
}

func TestModuleLongPrecedingLocalAndParameterPriority(t *testing.T) {
	text := "Option Explicit\nPrivate total As Long\nSub Work()\ntotal = 1\nDim total As Long\ntotal = 2\nDim copy As Long\ncopy = total\nEnd Sub\nSub Other(ByVal total As Long)\ntotal = total + 1\nEnd Sub\n"
	for _, r := range simpleResults(t, text, true) {
		if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
			t.Fatalf("ML02/03: %+v", r)
		}
		ops := r.ir.procedures[0].operations
		requireBoundSymbol(t, r.ir, ops[0].assignment.target.id, boundModuleVariableRole, "total")
		requireBoundSymbol(t, r.ir, ops[1].assignment.target.id, boundLocalRole, "total")
		if ops[2].assignment.value.declaration != ops[1].assignment.target.id {
			t.Fatal("local did not shadow module after declaration")
		}
		other := r.ir.procedures[1]
		if other.operations[0].assignment.target.id != other.parameters[0] || other.operations[0].assignment.value.binary.left.declaration != other.parameters[0] {
			t.Fatal("ByVal parameter did not win module tier")
		}
	}
	for _, parameter := range []string{"ByRef total As Long", "total As Long"} {
		text := "Option Explicit\nPrivate total As Long\nSub Work(" + parameter + ")\ntotal = total + 1\nEnd Sub\n"
		for _, r := range simpleResults(t, text, true) {
			if len(r.ValueAssignments) != 1 || len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() || len(r.ir.procedures[0].operations) != 1 || r.ir.procedures[0].operations[0].assignment.target.id != r.ir.procedures[0].parameters[0] || r.ir.procedures[0].operations[0].assignment.value.binary.left.declaration != r.ir.procedures[0].parameters[0] {
				t.Fatalf("ML02 ByRef fell through to module: %+v", r)
			}
		}
	}
	for _, typ := range []string{"Boolean", "String"} {
		text := "Option Explicit\nPrivate total As Long\nSub Work()\nDim total As " + typ + "\nDim x As Long\nx = total + 1\nEnd Sub\n"
		for _, r := range simpleResults(t, text, true) {
			if len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 || len(r.Violations) != 0 {
				t.Fatalf("ML02 non-Long local fell through to module: %+v", r)
			}
		}
	}
}

func TestModuleLongDeclarationCollisions(t *testing.T) {
	for _, rest := range []string{
		"Dim TOTAL As Long\nSub Work()\ntotal = 1\nEnd Sub\n",
		"Function TOTAL() As Long\nTOTAL = 1\nEnd Function\nSub Work()\nDim x As Long\nx = total(1, 2)\nEnd Sub\n",
		"Sub TOTAL()\nEnd Sub\nSub Work()\ntotal = 1\nEnd Sub\n",
	} {
		for _, r := range simpleResults(t, "Option Explicit\nPrivate total As Long\n"+rest, true) {
			if !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-module-member"}) || r.ir.coverage.complete() {
				t.Fatalf("ML04/05 collision facts: %+v", r)
			}
			v := r.Violations[0]
			if !v.Span.HasLocation() || !v.Previous.HasLocation() || v.Span == v.Previous || v.Previous.Source() != r.ir.source {
				t.Fatal("declaration conflict lost both source sites")
			}
			if len(r.Calls) != 0 {
				t.Fatal("module variable/procedure collision became indexed Function violation")
			}
			for _, p := range r.ir.procedures {
				for _, op := range p.operations {
					if op.assignment != nil && op.assignment.target.id.role == boundModuleVariableRole {
						t.Fatal("ambiguous module variable emitted as location")
					}
				}
			}
		}
	}
	// Reverse source order is still a proved conflict; the implicit result's ID
	// remains distinct from the conflicting module-variable inventory entry.
	text := "Option Explicit\nFunction total() As Long\ntotal = 1\nEnd Function\nPrivate total As Long\n"
	for _, r := range simpleResults(t, text, true) {
		if !slices.Contains(codes(r), diagnostic.Code("compile.duplicate-module-member")) || len(r.Gaps) == 0 || r.ir.procedures[0].result.role != boundResultRole {
			t.Fatalf("ML04 reverse declaration/result: %+v", r)
		}
	}
}

func TestModuleLongIncompleteDeclarationsStayPending(t *testing.T) {
	for _, extra := range []string{
		"Private hidden As Long, total As Long\n", "Public hidden As Long, other As Long\n", "Static hidden As Long\n",
		"Private hidden() As Long\n", "Private hidden&\n", "Private hidden As String\n",
		"Private hidden As\n", "#If Unknown Then\nPrivate total As Long\n#End If\n",
		"#If True Then\nPrivate selected As Long\n#Else\nPublic hidden As Object\n#End If\n",
	} {
		text := "Option Explicit\nPrivate total As Long\n" + extra + "Sub Work()\ntotal = 1\nEnd Sub\n"
		for _, r := range simpleResults(t, text, true) {
			if len(r.Assignments) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 || r.ir.coverage.complete() {
				t.Fatalf("ML06/11 incomplete module became binding: %s %+v", extra, r)
			}
		}
	}
	for _, text := range []string{
		"Private total As Long\nSub Work()\ntotal = 1\nEnd Sub\n",
		"Option Explicit\nPrivate total As Long\nSub Work()\nConst unknown = 1\ntotal = 1\nEnd Sub\n",
	} {
		for _, r := range simpleResults(t, text, true) {
			if len(r.Assignments) != 0 || len(r.Gaps) == 0 || len(r.Violations) != 0 {
				t.Fatalf("ML11 scope/mode: %+v", r)
			}
		}
	}
	text := "Option Explicit\nPrivate total As Long\nSub Work()\ntotal = 1\nDim local As Long\nlocal = 2\nEnd Sub\n"
	for _, r := range simpleResults(t, text, false) {
		if len(r.Assignments) != 1 || r.Assignments[0].Target.Text != "local" || len(r.Gaps) == 0 {
			t.Fatalf("ML11 independent local facts lost: %+v", r)
		}
	}
}

func TestModuleLongCallClassification(t *testing.T) {
	// A scalar module variable in an index-expression CST is not a Function;
	// no Function arity/index diagnosis is justified, including unknown names.
	for _, expression := range []string{"total(1, 2)", "unknown(1, 2)"} {
		for _, r := range simpleResults(t, "Option Explicit\nPrivate total As Long\nSub Work()\nDim x As Long\nx = "+expression+"\nEnd Sub\n", true) {
			if len(r.Calls) != 0 || len(r.Violations) != 0 || len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 {
				t.Fatalf("ML07 variable/unknown classified as Function: %+v", r)
			}
		}
	}
	for _, declaration := range []string{"Private Provider As Long\n", "Dim Provider As Long\n"} {
		p, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{
			{"Caller", "Option Explicit\n" + declaration + "Sub Work()\nCall Provider.Target(1, 2)\nEnd Sub\n", true},
			{"Provider", "Option Explicit\nSub Target(ByVal value As Long)\nEnd Sub\n", true},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := targetChecked(t, p).Modules[0].Result
		if len(r.Calls) != 0 || len(r.Violations) != 0 || !slices.Contains(gapCodes(r), diagnostic.Code("compile.call-lookup-unverified")) {
			t.Fatalf("ML08 variable qualifier used as module: %+v", r)
		}
	}
}

func TestModuleLongPrivateAndUndeclaredEvidence(t *testing.T) {
	caller := "Option Explicit\nPrivate total As Long\nSub Work()\ntotal = 1\nmissing = total\nEnd Sub\n"
	p := targetProject(t, caller, ModuleInput{"Other", "Option Explicit\nPrivate missing As Long\n", true})
	p = p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "total"), targetEvidence(p, 0, "missing")})
	r := assertUndeclared(t, p, 1).Modules[0].Result
	if len(r.Assignments) != 1 || r.Assignments[0].Declaration.Text != "total" || len(r.ValueAssignments) != 0 || !slices.Equal(codes(r), []diagnostic.Code{"compile.undeclared-name"}) {
		t.Fatalf("ML09/10 private visibility/absence: %+v", r)
	}
	// Without synthetic environment evidence, even the private inaccessible name
	// leaves the caller pending; it is never borrowed from another module.
	p = targetProject(t, caller, ModuleInput{"Other", "Option Explicit\nPrivate missing As Long\n", true})
	r = assertUndeclared(t, p, 0).Modules[0].Result
	if len(r.Assignments) != 1 || len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 {
		t.Fatalf("ML09 foreign private variable became a local target: %+v", r)
	}
	// The original concept retains its independently proved bad arity, while a
	// new real y declaration supersedes synthetic absence and binds y = x * 2.
	text := "Option Explicit\nPrivate y As Long\nSub Main()\nDim x As Long\nx = Calculate(10, 20)\ny = x * 2\nEnd Sub\nFunction Calculate(a As Long) As Long\nCalculate = a * 10\nEnd Function\n"
	p = targetProject(t, text)
	p = p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "y")})
	r = assertUndeclared(t, p, 0).Modules[0].Result
	if !slices.Equal(codes(r), []diagnostic.Code{"compile.argument-count"}) || len(r.Calls) != 1 || len(r.ValueAssignments) != 2 || r.ValueAssignments[0].Declaration.Text != "y" || !r.ValueAssignments[1].FunctionResult || slices.Contains(gapCodes(r), diagnostic.Code("compile.byref-parameter-unverified")) {
		t.Fatalf("ML07/10 concept with module variable lost independent facts: %+v", r)
	}
}

func TestModuleLongConditionalAndExpressionInteractions(t *testing.T) {
	text := "Option Explicit\n#If True Then\nPrivate total As Long\n#Else\nDim total As Long\n#End If\nSub Work()\nDim b As Boolean\nDim i As Long\nb = total > 0\nIf total > 0 Then\ntotal = total + 1\nElse\ntotal = 2\nEnd If\nFor i = total To total + 2\ntotal = i\nNext i\nEnd Sub\n"
	for _, r := range simpleResults(t, text, true) {
		if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() || len(r.ValueAssignments) != 3 || len(r.Assignments) != 1 {
			t.Fatalf("ML01/12 existing expression/control slices: %+v", r)
		}
		ops := r.ir.procedures[0].operations
		id := ops[0].assignment.value.binary.left.declaration
		requireBoundSymbol(t, r.ir, id, boundModuleVariableRole, "total")
		if ops[1].branch.condition.binary.left.declaration != id || ops[1].branch.then[0].assignment.target.id != id || ops[2].loop.start.value.declaration != id || ops[2].loop.body[0].assignment.target.id != id {
			t.Fatal("module identity lost across existing structured expressions")
		}
	}
	// A module variable is not a supported For counter or a direct Dim ByRef
	// argument merely because the expression binder can read its Long value.
	for _, statement := range []string{"For total = 1 To 2\ntotal = 1\nNext total\n", "Call Sample.Take(total)\n"} {
		text := "Option Explicit\nPrivate total As Long\nSub Work()\n" + statement + "End Sub\nSub Take(ByRef value As Long)\nEnd Sub\n"
		p, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{{"Sample", text, true}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := targetChecked(t, p).Modules[0].Result
		if len(r.Gaps) == 0 || len(r.Violations) != 0 || r.ir.coverage.complete() {
			t.Fatalf("module variable widened For/ByRef support: %+v", r)
		}
		for _, call := range r.Calls {
			if call.ArgumentsChecked || len(call.byrefLocals) != 0 {
				t.Fatal("module argument became a direct Dim local reference")
			}
		}
	}
}

func TestModuleLongQualifiedTargetAndIndependentScopes(t *testing.T) {
	for _, extra := range []string{"Private Target As Long\n", "Private other As Long\n"} {
		provider := "Option Explicit\n" + extra + "Sub Target(ByVal n As Long)\nEnd Sub\n"
		p, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{
			{"Caller", "Option Explicit\nPrivate total As Long\nSub Work()\nCall Provider.Target(total)\nEnd Sub\n", true},
			{"Provider", provider, true},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := targetChecked(t, p)
		c := r.Modules[0].Result
		if extra == "Private Target As Long\n" {
			if len(c.Calls) != 0 || len(c.Violations) != 0 || len(c.Gaps) == 0 || !slices.Contains(codes(r.Modules[1].Result), diagnostic.Code("compile.duplicate-module-member")) {
				t.Fatalf("ML08 conflicting target became procedure: %+v", r)
			}
		} else {
			if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || len(c.Gaps) != 0 || len(c.Violations) != 0 || !c.ir.coverage.complete() {
				t.Fatalf("ML07/08 unrelated variable blocked qualified call: %+v", c)
			}
			v := c.ir.procedures[0].operations[0].call.arguments[0].value
			requireBoundSymbol(t, c.ir, v.declaration, boundModuleVariableRole, "total")
		}
	}
	// A private name in another module neither supplies nor shadows a preceding
	// local; identical spelling across modules has different snapshot identities.
	p := targetProject(t, "Option Explicit\nPrivate total As Long\nSub Work()\ntotal = 1\nEnd Sub\n", ModuleInput{"Other", "Option Explicit\nPrivate total As Long\nSub Work()\nDim total As Long\ntotal = 1\nEnd Sub\n", true})
	r := targetChecked(t, p)
	first, second := r.Modules[0].Result, r.Modules[1].Result
	if len(first.Gaps) != 0 || len(second.Gaps) != 0 || first.Assignments[0].Declaration.Span.Source() == second.Assignments[0].Declaration.Span.Source() {
		t.Fatalf("ML09 cross-module snapshot contamination: %+v", r)
	}
	requireBoundSymbol(t, second.ir, second.ir.procedures[0].operations[0].assignment.target.id, boundLocalRole, "total")
}
