package compile

import (
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

// IR01..IR07: independent expectations are in m1-bound-ir-slice.md and the
// preceding specification-derived fixtures. These tests do not execute VBA.
func requireBoundSymbol(t *testing.T, m *boundModule, id boundID, role boundRole, name string) boundSymbol {
	t.Helper()
	s, ok := m.symbols[id]
	if !ok || s.id != id || id.role != role || s.name.Text != name || id.declaration != s.name.Span {
		t.Fatalf("missing/mismatched declaration %q role %d: %+v", name, role, s)
	}
	if text := mustSpanText(t, s.name.Span); text != name {
		t.Fatalf("declaration spelling lost its snapshot: %q", text)
	}
	return s
}

func TestBoundLocalParameterAndResult(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		for _, literal := range []string{"0", "32767"} {
			t.Run(literal+map[string]string{"\n": "LF", "\r\n": "CRLF"}[newline], func(t *testing.T) {
				text := "Option Explicit\n' 日本語\nFunction Calculate(ByVal amount As Long) As Long\nDim total As Long\ntOtAl = " + literal + "\namount = 1\ncAlCuLaTe = amount\nEnd Function\n"
				r := checked(t, strings.ReplaceAll(text, "\n", newline))
				m := r.ir
				if m == nil || !m.coverage.complete() || len(m.procedures) != 1 {
					t.Fatalf("IR01 missing complete local representation: %+v", m)
				}
				p := m.procedures[0]
				if len(p.operations) != 3 || len(p.parameters) != 1 || p.id == p.result || p.id.declaration != p.result.declaration {
					t.Fatalf("result/procedure identity or operation order: %+v", p)
				}
				requireBoundSymbol(t, m, p.id, boundProcedureRole, "Calculate")
				requireBoundSymbol(t, m, p.result, boundResultRole, "Calculate")
				requireBoundSymbol(t, m, p.parameters[0], boundParameterRole, "amount")
				a := p.operations[0].assignment
				if a == nil || a.integer != &r.Assignments[0] || a.target.typ != "Long" || a.value.typ != "Integer" || a.value.site.Text != literal || a.value.declaration != (boundID{}) || a.value.call != nil {
					t.Fatalf("constant/target association changed: %+v", a)
				}
				requireBoundSymbol(t, m, a.target.id, boundLocalRole, "total")
				if a.target.site.Text != "tOtAl" || a.target.site.Span == a.target.id.declaration {
					t.Fatal("reference and declaration sites merged")
				}
				if p.operations[1].assignment.target.id != p.parameters[0] {
					t.Fatal("parameter assignment became a local")
				}
				result := p.operations[2].assignment
				if result.target.id != p.result || result.value.declaration != p.parameters[0] || result.value.typ != "Long" || result.association != &r.ValueAssignments[0] || !result.association.FunctionResult {
					t.Fatalf("Function result/source classification: %+v", result)
				}
				// Check returned after Document.Close. Exercise its detached data after
				// another parse/check and a collection, without borrowing a native node.
				checked(t, body("Dim other As Long\nother = 2\n"))
				runtime.GC()
				for _, op := range p.operations {
					if text := mustSpanText(t, op.span); text == "" || op.span.Source() != m.source {
						t.Fatal("CST closure lost source ownership")
					}
				}
			})
		}
	}
}

func TestBoundCallsPreserveSourceOrderAndFormalAssociation(t *testing.T) {
	consumer := ModuleInput{"Consumer", body("Dim total As Long\ntotal = 1\nCall Provider.Work(second:=total, first:=32767)\ntotal = Provider.Calculate(second:=2, first:=total)\nCall Provider.Calculate(1, 2)\n"), true}
	provider := ModuleInput{"Provider", "Option Explicit\nSub Work(ByVal first As Long, ByVal second As Long)\nEnd Sub\nFunction Calculate(ByVal first As Long, ByVal second As Long) As Long\nCalculate = second\nEnd Function\n", true}
	for _, reverse := range []bool{false, true} {
		modules := []ModuleInput{consumer, provider}
		caller, callee := 0, 1
		if reverse {
			slices.Reverse(modules)
			caller, callee = 1, 0
		}
		p, err := NewProjectWithReferenceNames("ExperimentProject", modules, nil)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			r, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			m := r.Modules[caller].Result.ir
			if m == nil || m != r.ir.modules[caller] || m.source != p.modules[caller].source || !m.coverage.complete() || r.ir.complete() || len(r.ir.coverage.gaps) != len(r.Gaps) {
				t.Fatal("IR02/06/07 module evidence became project completeness or lost ownership")
			}
			ops := m.procedures[0].operations
			if len(ops) != 4 || ops[0].assignment == nil || ops[1].call == nil || ops[2].assignment == nil || ops[2].call != nil || ops[3].call == nil {
				t.Fatalf("value call duplicated or statement order lost: %+v", ops)
			}
			for i, call := range []*boundCall{ops[1].call, ops[2].assignment.value.call} {
				if call == nil || len(call.arguments) != 2 || call.arguments[0].parameter.site.Text != "second" || call.arguments[1].parameter.site.Text != "first" {
					t.Fatalf("named arguments reordered to formal order: %+v", call)
				}
				name, targetIndex := "Work", 0
				if i == 1 {
					name, targetIndex = "Calculate", 1
				}
				target := requireBoundSymbol(t, m, call.target, boundProcedureRole, name)
				if target.name.Span.Source() != r.Modules[callee].Source || call.target != r.Modules[callee].Result.ir.procedures[targetIndex].id {
					t.Fatal("call target detached from declaring module")
				}
				for j, arg := range call.arguments {
					formal := requireBoundSymbol(t, m, arg.parameter.id, boundParameterRole, []string{"second", "first"}[j])
					if formal.owner != call.target || arg.parameter.typ != "Long" || arg.value.site.Span.Source() != m.source {
						t.Fatal("actual/formal source owners or types merged")
					}
				}
				if i == 0 && (call.result != (boundID{}) || call.arguments[0].value.typ != "Long" || call.arguments[1].value.typ != "Integer") {
					t.Fatal("Sub manufactured a result or source types changed")
				}
				if i == 1 {
					requireBoundSymbol(t, m, call.result, boundResultRole, "Calculate")
					if call.result != r.Modules[callee].Result.ir.procedures[1].result || ops[2].assignment.value.typ != "Long" {
						t.Fatal("Function value lost its result location/type")
					}
				}
			}
			if ops[1].call.fact != &r.Modules[caller].Result.Calls[0] || ops[2].assignment.value.call.fact != r.Modules[caller].Result.ValueAssignments[0].Call || ops[3].call.result == (boundID{}) {
				t.Fatal("existing call facts were replaced or discarded Function result lost")
			}
		}
	}
}

func TestBoundLabelsAndSelectedBranches(t *testing.T) {
	text := "Option Explicit\nSub Probe()\nDim total As Long\n#If True Then\nGoTo done\ntotal = 1\ndone:\n#Else\nGoTo absent\nDim total As Long\n#End If\ntotal = 0\nEnd Sub\n#If False Then\nSub Hidden()\nEnd Sub\n#End If\n"
	r := checked(t, text)
	m := r.ir
	if !m.coverage.complete() || len(m.procedures) != 1 || len(m.symbols) != 3 {
		t.Fatalf("IR03/05 excluded branch contaminated declarations: %+v", m)
	}
	ops := m.procedures[0].operations
	if len(ops) != 4 || ops[0].jump == nil || ops[1].assignment == nil || ops[2].label == nil || ops[3].assignment == nil || ops[0].target != ops[2].target || ops[0].jump != &r.Jumps[0] {
		t.Fatalf("jump/label/source order mismatch: %+v", ops)
	}
	s := requireBoundSymbol(t, m, ops[0].target, boundLabelRole, "done")
	if s.owner != m.procedures[0].id || s.typ.Text != "" {
		t.Fatal("label acquired a value type or wrong scope")
	}
	for _, op := range ops {
		start, _ := op.span.Bounds()
		if op.span.Source() != m.source || start != strings.Index(text, mustSpanText(t, op.span)) {
			t.Fatal("selected operation remapped source offsets")
		}
	}
	// A unique label without a jump still needs a checked marker.
	if got := checked(t, body("done:\n")).ir.procedures[0].operations; len(got) != 1 || got[0].label == nil {
		t.Fatal("standalone label dropped")
	}
}

func mustSpanText(t *testing.T, span source.Span) string {
	t.Helper()
	if !span.HasLocation() {
		t.Fatal("missing source span")
	}
	start, end := span.Bounds()
	return span.Source().Text()[start:end]
}

func TestBoundHolesDoNotBecomeOperations(t *testing.T) {
	for _, statements := range []string{
		"Dim total As Long\ntotal = 2147483647\n", // DL03: overlapping specification rows remain pending.
		"total = 1\nDim total As Long\n",
		"Dim total As Long\nDim TOTAL As Long\ntotal = 1\n",
		"Const total = 1\nGoTo done\ndone:\n",
		"Dim total As Long\ntotal =\n",
		"#If Unknown Then\nDim total As Long\ntotal = 1\n#Else\nDim total As Long\ntotal = 2\n#End If\n",
	} {
		t.Run(statements, func(t *testing.T) {
			r := checked(t, body(statements))
			m := r.ir
			if m.coverage.complete() || len(m.coverage.holes) == 0 || !reflect.DeepEqual(m.coverage.gaps, r.Gaps) || !reflect.DeepEqual(m.coverage.violations, r.Violations) {
				t.Fatalf("IR04 hole/diagnostic lost: %+v", m.coverage)
			}
			for _, p := range m.procedures {
				if len(p.operations) != 0 {
					t.Fatalf("pending binding became verified operations: %+v", p.operations)
				}
			}
		})
	}
	for _, statements := range []string{"Dim Calculate As Long\n", "Calculate = absent\n"} {
		r := checked(t, functionModule("", statements).Text)
		if r.ir.coverage.complete() || len(r.ir.procedures[0].operations) != 0 {
			t.Fatal("Function result collision/pending value hidden by declaration inventory")
		}
	}
}

func TestBoundPartialCallsAndCalleeCoverage(t *testing.T) {
	for _, statement := range []string{
		"Call Provider.Calculate()\n",                  // Required argument missing.
		"Call Provider.Calculate(32768)\n",             // Target known, argument pending.
		"Dim total As Long\ntotal = Provider.Work()\n", // Sub cannot be a value.
		"absent = Provider.Calculate(1)\n",             // Checked RHS, unchecked destination.
	} {
		provider := ModuleInput{"Provider", "Option Explicit\nSub Work()\nEnd Sub\nFunction Calculate(ByVal amount As Long) As Long\nCalculate = amount\nEnd Function\n", true}
		r := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Dim known As Long\nknown = 1\n" + statement), true}, provider)
		m := r.Modules[0].Result.ir
		if m.coverage.complete() || len(m.coverage.holes) != 1 || len(m.procedures[0].operations) != 1 || m.procedures[0].operations[0].assignment == nil {
			t.Fatalf("IR04 partial call promoted, or independent assignment lost: %+v", m)
		}
	}
	r := withReferenceNames(t, nil,
		ModuleInput{"Consumer", body("Dim total As Long\ntotal = Provider.Calculate()\n"), true},
		functionModule("", "Const value = 1\n"),
	)
	if !r.Modules[0].Result.ir.coverage.complete() || r.Modules[1].Result.ir.coverage.complete() || r.ir.complete() || len(r.Modules[0].Result.ir.procedures[0].operations) != 1 {
		t.Fatal("IR06 known callee signature hid incomplete callee body")
	}
	// Project context holes and violations are retained even for an empty body.
	r = projectChecked(t, ModuleInput{"Same", body(""), true}, ModuleInput{"same", body(""), true})
	if r.ir.complete() || !reflect.DeepEqual(r.ir.coverage.violations, r.Violations) {
		t.Fatal("project identity violation lost")
	}
}

func TestBoundSeparateDeclarationsAndEvidenceScopes(t *testing.T) {
	text := body("Dim total As Long\ntotal = 1\n") + "Sub Another()\nDim total As Long\ntotal = 2\nEnd Sub\n"
	r := projectChecked(t, ModuleInput{"First", text, true}, ModuleInput{"Second", text, true})
	seen := map[boundID]bool{}
	for _, module := range r.Modules {
		for _, proc := range module.Result.ir.procedures {
			id := proc.operations[0].assignment.target.id
			if seen[id] || module.Result.ir.symbols[id].owner != proc.id || id.declaration.Source() != module.Source {
				t.Fatal("IR07 identical spelling/text merged source or scope identity")
			}
			seen[id] = true
		}
	}
	// Unknown module declarations keep the overall scope incomplete while known
	// assignment facts in a supported procedure remain independently observable.
	x := checked(t, "Option Explicit\nPublic unknown As String\nSub Probe()\nDim total As Long\ntotal = 1\nEnd Sub\n")
	if x.ir.coverage.complete() || len(x.ir.procedures[0].operations) != 1 {
		t.Fatal("module gap erased independent procedure evidence or became complete")
	}
	// Context uncertainty also prevents coverage completion despite a known body.
	x, err := Check(Input{ProjectName: "ExperimentProject", ModuleName: "Example", Text: body("Dim total As Long\ntotal = 1\n")})
	if err != nil || x.ir == nil || x.ir.coverage.complete() || len(x.ir.procedures[0].operations) != 1 {
		t.Fatal("unknown attributes lost context gap or independent fact")
	}
}

func TestBoundLabelNamespacesAndUnknownModuleSelection(t *testing.T) {
	r := checked(t, "Option Explicit\nSub First()\nGoTo done\ndone:\nEnd Sub\nSub Second()\ndone:\nGoTo done\nEnd Sub\n")
	m := r.ir
	if !m.coverage.complete() || len(m.procedures) != 2 {
		t.Fatalf("IR03 independent label scopes: %+v", m)
	}
	first, second := m.procedures[0], m.procedures[1]
	if first.operations[0].target != first.operations[1].target || second.operations[0].target != second.operations[1].target || first.operations[0].target == second.operations[0].target {
		t.Fatal("same label spelling confused procedure-local targets")
	}
	for _, text := range []string{
		body("done:\nGoTo absent\n"),
		body("done:\nGoTo done\ndone:\n"),
		"Option Explicit\n#If Unknown Then\nSub Hidden()\nEnd Sub\n#Else\nSub Other()\nEnd Sub\n#End If\n",
	} {
		m := checked(t, text).ir
		if m.coverage.complete() || len(m.coverage.holes) == 0 {
			t.Fatal("IR04/05 invalid label or unknown selection became complete")
		}
		for _, p := range m.procedures {
			for _, op := range p.operations {
				if op.jump != nil || op.call != nil || op.assignment != nil {
					t.Fatal("unresolved target became checked operation")
				}
			}
		}
		if strings.Contains(text, "#If") && (len(m.procedures) != 0 || len(m.symbols) != 0) {
			t.Fatal("unknown module condition contributed declarations")
		}
	}
}
