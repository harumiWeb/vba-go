package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestIssue71LaterArrayConflict(t *testing.T) {
	const stmt = "Normalize = Normalize & item"
	const prefix = issue71Header + "Dim item As String\n" + stmt + "\n"
	const text = prefix + "Dim ItEm() As String\nEnd Function\n"
	for _, r := range issue69Checks(t, prefix+"End Function\n") {
		if !r.ir.coverage.complete() || len(r.ValueAssignments) != 1 || len(r.ir.procedures[0].operations) != 1 {
			t.Fatalf("unique scalar: %+v", r)
		}
		assertFunctionSite(t, r.ValueAssignments[0].expression.right.declaration.Span, r.ir.source, "item", 77)
	}
	for _, r := range issue69Checks(t, text) {
		if len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-local" {
			t.Fatalf("duplicate diagnostic: %+v", r.Violations)
		}
		assertFunctionSite(t, r.Violations[0].Span, r.ir.source, "ItEm", 125)
		assertFunctionSite(t, r.Violations[0].Previous, r.ir.source, "item", 77)
		if len(r.ValueAssignments) != 0 || len(r.ir.procedures[0].operations) != 0 || len(r.ir.coverage.holes) != 1 {
			t.Fatalf("ambiguous peer: %+v, %+v", r, r.ir)
		}
		assertFunctionSite(t, r.ir.coverage.holes[0], r.ir.source, stmt, 92)
	}

	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		got, err := issue71Run(t.Context(), text, "Normalize", "AB", 100, mode)
		if issue69Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput).HasLocation() {
			t.Fatal("duplicate local gained an execution site")
		}
	}

	// Assemble facts checked before the later array was visible.
	in := issue69Input(text)
	snap, err := source.NewSnapshot(text)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := parseSource(snap)
	if err != nil {
		t.Fatal(err)
	}
	proc := &mod.Items[1]
	body := proc.Body
	if len(body) != 3 || !body[2].DynamicArrayDeclaration {
		t.Fatalf("missing array declaration: %+v", body)
	}
	proc.Body = body[:2]
	facts := check(in, mod)
	symbols := boundSymbols(mod)
	if len(facts.ValueAssignments) != 1 || !buildBoundModule(mod, &facts, symbols).coverage.complete() {
		t.Fatal("expected a checked scalar before restoring the array")
	}
	proc.Body = body
	m := buildBoundModule(mod, &facts, symbols)
	if len(m.procedures[0].operations) != 0 || !slices.Equal(m.coverage.holes, []source.Span{body[1].Span}) {
		t.Fatalf("stale scalar binding: %+v", m)
	}
}

func TestIssue71RetainedModuleDeclaration(t *testing.T) {
	for _, name := range []string{"nOrMaLiZe", "unrelated"} {
		t.Run(name, func(t *testing.T) {
			text := strings.Replace(issue71Initial, "Public", "Private "+name+" As String\nPublic", 1)
			in := issue69Input(text)
			r, err := Check(in)
			if err != nil {
				t.Fatal(err)
			}
			mod, err := parseSource(r.ir.source)
			if err != nil || len(mod.Items) != 3 {
				t.Fatalf("module: %+v, %v", mod, err)
			}
			decl, proc := mod.Items[1], mod.Items[2]
			if decl.Kind != syntax.Unknown || decl.Name.Text != name || decl.Type.Text != "String" || proc.Kind != syntax.Function {
				t.Fatalf("unexpected declaration: %+v", decl)
			}
			site := proc.Body[0].Span
			assertFunctionSite(t, site, mod.Source, "Normalize = Normalize & row", 101)
			if len(r.Violations) != 0 || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
				return g.Code == "compile.unsupported" && g.Reason == diagnostic.Unsupported && g.Span == decl.Span
			}) {
				t.Fatalf("module diagnostic: %+v", r)
			}
			wantOps := 1
			holes := []source.Span{decl.Span}
			if name == "nOrMaLiZe" {
				wantOps = 0
				holes = append(holes, site)
			}
			if len(r.ValueAssignments) != wantOps || len(r.ir.procedures[0].operations) != wantOps || !slices.Equal(r.ir.coverage.holes, holes) {
				t.Fatalf("source check: %+v, %+v", r, r.ir)
			}
			got, err := executeBoundFunction(t.Context(), r.ir, "Normalize", vm.Value{Kind: vm.ValueKindString}, 100)
			if span := issue69Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported); span != decl.Span {
				t.Fatalf("first hole: %v", span)
			}

			// Keep the same snapshot and restore the original item only for
			// assembly. Its name must be checked independently of Result.
			control := mod
			control.Items = []syntax.Item{mod.Items[0], proc}
			facts := check(in, control)
			symbols := boundSymbols(control)
			if len(facts.ValueAssignments) != 1 || !buildBoundModule(control, &facts, symbols).coverage.complete() {
				t.Fatal("missing positive control")
			}
			m := buildBoundModule(mod, &facts, symbols)
			if len(m.procedures[0].operations) != wantOps || !slices.Equal(m.coverage.holes, holes) {
				t.Fatalf("reassembled with original declaration: %+v", m)
			}
		})
	}
}

func TestIssue71StringOperandEvidence(t *testing.T) {
	const stmt = "Normalize = Normalize & row"
	const text = issue71Header + "Dim held As String\nNormalize = \"X\"\n" + stmt + "\nEnd Function\n"
	in := issue69Input(text)
	r, err := Check(in)
	if err != nil || !r.ir.coverage.complete() || len(r.ValueAssignments) != 2 {
		t.Fatalf("control: %+v, %v", r, err)
	}
	input := vm.Value{Kind: vm.ValueKindString, String: []uint16{'A', 'B'}}
	got, err := executeBoundFunction(t.Context(), r.ir, "Normalize", input, 100)
	if err != nil || got.Value != (ExecutionValue{Type: "String", String: "XAB"}) {
		t.Fatalf("current result: %+v, %v", got, err)
	}
	for _, fault := range []string{"lost-kind-and-id", "raw-site-only", "checked-site-only", "foreign-byval"} {
		t.Run(fault, func(t *testing.T) {
			mod, err := parseSource(r.ir.source)
			if err != nil {
				t.Fatal(err)
			}
			facts := check(in, mod)
			symbols := boundSymbols(mod)
			proc := mod.Items[1]
			site := proc.Body[2].Span
			assertFunctionSite(t, site, mod.Source, stmt, 108)
			if fault == "foreign-byval" {
				other, err := Check(in)
				if err != nil || other.ir.source == mod.Source {
					t.Fatalf("distinct snapshot required: %v", err)
				}
				id := r.ir.procedures[0].parameters[0]
				s := symbols[id]
				s.passing = other.ir.symbols[other.ir.procedures[0].parameters[0]].passing
				symbols[id] = s
			} else {
				raw := proc.Body[2].Arithmetic.Left
				left := facts.ValueAssignments[1].expression.left
				held := proc.Body[0].Name
				raw.Kind = syntax.QualifiedNameExpression
				left.result, left.declaration = boundID{}, held
				switch fault {
				case "raw-site-only":
					left.site = held
				case "checked-site-only":
					raw.Site = held
				}
			}
			m := buildBoundModule(mod, &facts, symbols)
			ops := m.procedures[0].operations
			if len(ops) != 1 || ops[0].assignment == nil || ops[0].span != proc.Body[1].Span ||
				ops[0].assignment.target.id != m.procedures[0].result || !slices.Equal(m.coverage.holes, []source.Span{site}) {
				t.Fatalf("expected only the initial result assignment: %+v", m)
			}
			got, err := executeBoundFunction(t.Context(), m, "Normalize", input, 100)
			if span := issue69Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported); span != site {
				t.Fatalf("unsupported at %v, want %v", span, site)
			}
		})
	}
}
