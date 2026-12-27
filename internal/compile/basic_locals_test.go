package compile

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// BL01/02/06/07: independently specified in m1-basic-local-expectations.md.
func TestBasicLocalAssignments(t *testing.T) {
	for _, tc := range []struct{ typ, literal string }{
		{"Boolean", "True"}, {"bOoLeAn", "fAlSe"},
		{"String", `""`}, {"sTrInG", `"hello"`}, {"String", `"a""b"`},
		{"String", `"日本語😀é"`}, {"String", `""""`},
	} {
		for _, eol := range []string{"\n", "\r\n"} {
			t.Run(tc.typ+tc.literal+eol, func(t *testing.T) {
				text := strings.ReplaceAll(body("' 日本語😀\nDim first As "+tc.typ+"\nDim second As "+tc.typ+"\nfirst = "+tc.literal+"\nSECOND = FiRsT\n"), "\n", eol)
				local := checked(t, text)
				project := projectChecked(t, ModuleInput{"Sample", text, true}, ModuleInput{"Other", text, true})
				for _, r := range []Result{local, project.Modules[0].Result, project.Modules[1].Result} {
					if len(r.Violations) != 0 || len(r.Gaps) != 0 || len(r.Assignments) != 0 || len(r.ValueAssignments) != 2 || !r.ir.coverage.complete() {
						t.Fatalf("BL01/07: %+v", r)
					}
					wantType := "Boolean"
					if strings.EqualFold(tc.typ, "String") {
						wantType = "String"
					}
					ops := r.ir.procedures[0].operations
					if len(ops) != 2 {
						t.Fatalf("BL02 operations: %+v", ops)
					}
					for i, a := range r.ValueAssignments {
						op := ops[i].assignment
						if a.SourceType != wantType || !strings.EqualFold(a.TargetType.Text, wantType) || op == nil || op.target.typ != wantType || op.value.typ != wantType || op.conversion != (letConversion{wantType, wantType}) || op.target.id.declaration != a.Declaration.Span || op.value.site != a.Value || op.target.site != a.Target {
							t.Fatalf("BL02 types/binding: %+v %+v", a, op)
						}
						if symbol := r.ir.symbols[op.target.id]; symbol.name != a.Declaration || !strings.EqualFold(symbol.typ.Text, wantType) {
							t.Fatalf("BL02 declaration inventory: %+v", symbol)
						}
						for _, atom := range []syntax.Atom{a.Target, a.Declaration, a.TargetType, a.Value} {
							start, end := atom.Span.Bounds()
							if atom.Span.Source() != r.ir.source || text[start:end] != atom.Text {
								t.Fatalf("BL06 atom: %+v", atom)
							}
						}
					}
					literal := r.ValueAssignments[0]
					start, end := literal.Value.Span.Bounds()
					wantStart := strings.Index(text, "first = ") + len("first = ")
					if start != wantStart || end != wantStart+len(tc.literal) || literal.Value.Text != tc.literal || literal.SourceDeclaration.Span.HasLocation() {
						t.Fatalf("BL06 literal: %+v", literal)
					}
					name := r.ValueAssignments[1]
					proc := r.ir.procedures[0]
					saved := r.ir.basicCopySource[proc.id]
					if saved == nil || len(saved.statements) != 1 ||
						!slices.Equal(r.ir.basicCopyChecked[proc.id], []int{1}) ||
						!slices.Equal(r.ir.basicCopyReceipts[proc.id], []basicCopyReceipt{{0, 1}}) {
						t.Fatal("plain local copy did not retain one source, checked fact and emission receipt")
					}
					nameStart, nameEnd := name.Value.Span.Bounds()
					if nameStart != strings.Index(text, "FiRsT") || nameEnd != nameStart+len("FiRsT") || name.SourceDeclaration != literal.Declaration || ops[1].assignment.value.declaration != ops[0].assignment.target.id {
						t.Fatal("BL02 lost source local identity")
					}
				}
				if local.ir.source == project.Modules[0].Source || project.Modules[0].Source == project.Modules[1].Source {
					t.Fatal("BL06 merged separate snapshots")
				}
			})
		}
	}
}

func TestBasicLocalCopySelectsOnlyOrdinaryDirectCopies(t *testing.T) {
	const text = `Option Explicit
Private Function Rewrite(ByVal token As String, ByVal number As Long) As Long
Dim first As String
first = token
Dim second As String
Let second = first
first = first
second = (first)
If number = 0 Then
    second = first
End If
Rewrite = Len(second)
End Function
`
	r := checked(t, text)
	if !r.ir.coverage.complete() {
		t.Fatalf("coverage: %+v", r.ir.coverage)
	}
	proc := &r.ir.procedures[0]
	saved := r.ir.basicCopySource[proc.id]
	if saved == nil || len(saved.statements) != 1 ||
		!slices.Equal(r.ir.basicCopyChecked[proc.id], []int{1}) ||
		!slices.Equal(r.ir.basicCopyReceipts[proc.id], []basicCopyReceipt{{0, 1}}) {
		t.Fatal("only the ordinary direct local-to-local Let should be selected")
	}
	s := saved.statements[0]
	start, end := s.span.Bounds()
	if s.grammar != basicCopyExplicit || s.position != (directStatementPosition{3, 1}) ||
		s.span.Source() != r.ir.source || text[start:end] != "Let second = first" {
		t.Fatalf("source evidence: %+v", s)
	}
	if _, err := procedureLocations(r.ir, proc); err != nil {
		t.Fatal(err)
	}
}

func TestBasicLocalPending(t *testing.T) {
	for _, statements := range []string{
		"Dim b As Boolean\nb = 1\n", "Dim s As String\ns = 1\n",
		"Dim b As Boolean\nb = \"True\"\n", "Dim s As String\ns = True\n",
		"Dim b As Boolean\nDim s As String\nb = s\n", "Dim b As Boolean\nDim s As String\ns = b\n",
		"Dim n As Long\nn = True\n", "Dim n As Long\nn = \"1\"\n",
		"Dim s As String * 3\ns = \"abc\"\n", "Dim b As Variant\nb = True\n",
		"Dim b As Boolean\nb = absent\n", "Dim b As Boolean\nb = later\nDim later As Boolean\n",
		"Dim b As Boolean\nDim x\nb = True\n", "Dim b As Boolean\nDim x As UnknownType\nb = x\n",
		"Dim b As Boolean\nb = True = False\n",
		"Dim b As Boolean\nb = True + False\n", "Dim b As Boolean\nb = (True)\n",
		"Dim s As String\ns = (\"abc\")\n",
		"Dim b As Boolean\nb = Null\n", "Dim s As String\ns = Empty\n",
		"Dim s As String\ns = \"open\n",
		"Dim b As Boolean\nb =\n", "Dim b As Boolean\nb = True\nDim s As String * 3\n",
	} {
		t.Run(statements, func(t *testing.T) {
			text := body(statements)
			p := projectChecked(t, ModuleInput{"Sample", text, true})
			for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
				want := []diagnostic.Code(nil)
				if statements == "Dim b As Boolean\nb =\n" {
					want = []diagnostic.Code{"compile.syntax.missing-let-expression"}
				}
				if !slices.Equal(codes(r), want) || len(r.Gaps) == 0 || len(r.Assignments) != 0 || len(r.ValueAssignments) != 0 || r.ir.coverage.complete() {
					t.Fatalf("BL04/05 became success/violation: %+v", r)
				}
			}
		})
	}
}

func TestBasicLocalBooleanNotAssignment(t *testing.T) {
	// MS-VBAL 5.6.9.8 assigns Boolean to unary logical operators on Boolean.
	const statements = "Dim b As Boolean\nb = Not True\n"
	text := body(statements)
	p := projectChecked(t, ModuleInput{"Sample", text, true})
	for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
		if r.ir == nil || !r.ir.coverage.complete() || len(r.ValueAssignments) != 1 || len(r.Assignments) != 0 {
			t.Fatalf("incomplete Boolean assignment: gaps=%+v violations=%+v values=%+v", r.Gaps, r.Violations, r.ValueAssignments)
		}
		a := r.ValueAssignments[0]
		declarationAt := strings.Index(text, "Dim b") + len("Dim ")
		targetAt := strings.Index(text, "b = Not True")
		rhsAt := targetAt + len("b = ")
		for _, site := range []struct {
			atom syntax.Atom
			want string
			at   int
		}{
			{a.Declaration, "b", declarationAt},
			{a.Target, "b", targetAt},
			{a.Value, "Not True", rhsAt},
		} {
			start, end := site.atom.Span.Bounds()
			if site.atom.Span.Source() != r.ir.source || site.atom.Text != site.want || start != site.at || end != site.at+len(site.want) {
				t.Fatalf("incorrect assignment site: %+v, want %q at %d", site.atom, site.want, site.at)
			}
		}
		if a.SourceType != "Boolean" || a.TargetType.Text != "Boolean" || a.FunctionResult {
			t.Fatalf("wrong assignment type or location: %+v", a)
		}
		ops := r.ir.procedures[0].operations
		if len(ops) != 1 || ops[0].assignment == nil {
			t.Fatalf("expected one bound assignment: %+v", ops)
		}
		op := ops[0].assignment
		if op.target.id != (boundID{a.Declaration.Span, boundLocalRole}) || op.conversion != (letConversion{"Boolean", "Boolean"}) ||
			op.value.typ != "Boolean" || op.value.unary == nil || op.value.unary.typ != "Boolean" || op.value.unary.site.Text != "True" {
			t.Fatalf("wrong bound Boolean assignment: %+v", op)
		}
		start, end := op.value.unarySpan.Bounds()
		if op.value.unarySpan.Source() != r.ir.source || start != rhsAt || end != rhsAt+len("Not") {
			t.Fatalf("wrong bound Not span: [%d,%d)", start, end)
		}
	}
}

func TestBasicLocalBooleanNotExecutionBoundary(t *testing.T) {
	const header = "Option Explicit\nPublic Function Probe() As Boolean\n"
	const footer = "\nEnd Function\n"
	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		for _, tc := range []struct {
			expression string
			want       bool
		}{{"Not True", false}, {"Not False", true}} {
			text := header + "Probe = " + tc.expression + footer
			got, err := ExecuteFunction(t.Context(), input(text), "Probe", nil, 1000, mode)
			if err != nil || got.Value.Type != "Boolean" || got.Value.Boolean != tc.want {
				t.Fatalf("result slot with %s, mode %v: got %+v, %v; want Boolean %t", tc.expression, mode, got, err, tc.want)
			}
		}
		text := header + "Dim b As Boolean\nb = Not True\nProbe = True" + footer
		r := checked(t, text)
		if r.ir == nil || !r.ir.coverage.complete() || len(r.ValueAssignments) != 2 {
			t.Fatalf("Boolean local should bind statically: gaps=%+v violations=%+v", r.Gaps, r.Violations)
		}
		got, err := ExecuteFunction(t.Context(), input(text), "Probe", nil, 1000, mode)
		var execution *ExecutionError
		if !errors.As(err, &execution) || execution.Code != ExecutionUnsupported || got.Value.Type != "" {
			t.Fatalf("Boolean local, mode %v: got %+v, %v; want unsupported with no value", mode, got, err)
		}
		want := strings.Index(text, "b As Boolean") + len("b As ")
		start, end := execution.Span.Bounds()
		if !execution.Span.HasLocation() || execution.Span.Source().Text() != text || start != want || end != want+len("Boolean") {
			t.Fatalf("Boolean local storage error range [%d,%d); want [%d,%d)", start, end, want, want+len("Boolean"))
		}
	}
}

func TestSameTypeStringConcatenationAssignment(t *testing.T) {
	text := body("Dim s As String\ns = \"a\" & \"b\"\n")
	r := checked(t, text)
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.ValueAssignments) != 1 || r.ValueAssignments[0].SourceType != "String" || r.ValueAssignments[0].TargetType.Text != "String" || !r.ir.coverage.complete() {
		t.Fatalf("same-type String concatenation was not completely bound: %+v", r)
	}
}

func TestLocalVariantVarTypeRuntimeSlice(t *testing.T) {
	text := "Option Explicit\nPublic Function Probe(ByVal mode As Long) As Long\nDim value As Variant\nDim zeroValue As Long\nIf mode = 0 Then\nProbe = VarType(value)\nExit Function\nEnd If\nIf mode = 1 Then\nvalue = \"\"\nElse\nzeroValue = 0\nvalue = zeroValue\nEnd If\nProbe = VarType(value)\nEnd Function\n"
	r, err := checkRuntime(input(text))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
		t.Fatalf("local Variant/VarType binding incomplete: %+v", r)
	}
	for _, tc := range []struct{ mode, want int32 }{{0, 0}, {1, 8}, {2, 3}} {
		got, err := ExecuteLongFunction(t.Context(), Input{ProjectName: "Sample", ModuleName: "SampleModule", Text: text, AttributesKnownEmpty: true}, "Probe", tc.mode, 1000)
		if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
			t.Fatalf("mode %d: got %+v, err %v; want Long %d", tc.mode, got, err, tc.want)
		}
	}
}

func TestLocalVariantUnsupportedValuesRemainIncomplete(t *testing.T) {
	for _, text := range []string{
		"Option Explicit\nSub Work()\nDim value As Variant\nvalue = True\nEnd Sub\n",
		"Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nProbe = VarType(1)\nEnd Function\n",
		"Option Explicit\nPublic Function Probe(ByVal n As Long) As Long\nDim value As Variant\nDim VarType As Long\nProbe = VarType(value)\nEnd Function\n",
	} {
		r := checked(t, text)
		if len(r.Gaps) == 0 || len(r.Violations) != 0 || r.ir.coverage.complete() {
			t.Fatalf("unsupported Variant/VarType case was accepted: %+v", r)
		}
	}
}

func TestBasicLocalScopeAndSignatureLimits(t *testing.T) {
	for _, text := range []string{
		body("Dim b As Boolean\nb = outside\n") + "Sub Other()\nDim outside As Boolean\nEnd Sub\n",
		"Option Explicit\nSub Work(ByVal b As Long)\nDim b As Boolean\nb = True\nEnd Sub\n",
		"Option Explicit\nSub Work(ByRef b As Long)\nDim b As Boolean\nb = False\nEnd Sub\n",
		"Option Explicit\nFunction Work() As Long\nDim Work As String\nWork = \"a\"\nEnd Function\n",
		"Option Explicit\nSub Work(ByVal b As Boolean)\nb = True\nEnd Sub\n",
		"Option Explicit\nSub Work(ByRef s As String)\ns = \"a\"\nEnd Sub\n",
	} {
		r := checked(t, text)
		if len(r.Gaps) == 0 || len(r.ValueAssignments) != 0 || r.ir.coverage.complete() {
			t.Fatalf("BL04/08 expanded scope/signature: %+v", r)
		}
	}
	// New locals also retain their meaning in an existing Long Function, without
	// widening its signature or changing the Integer->Long return assignment.
	r := checked(t, "Option Explicit\nFunction Work(ByVal n As Long) As Long\nDim b As Boolean\nDim s As String\nb = True\ns = \"a\"\nWork = 1\nEnd Function\n")
	if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.ValueAssignments) != 3 || !r.ir.coverage.complete() || !r.ValueAssignments[2].FunctionResult || r.ValueAssignments[2].SourceType != "Integer" {
		t.Fatalf("BL08 Long result interaction: %+v", r)
	}
}

func TestBasicLocalDuplicates(t *testing.T) {
	for _, statements := range []string{
		"Dim b As Boolean\nDim B As Boolean\nb = True\n",
		"Dim b As Boolean\nb = True\nDim B As String\n",
		"Dim b As Boolean\nDim B As Long\nb = False\n",
		"Dim b As Boolean\nDim B As Boolean\nDim c As Boolean\nc = b\n",
		"Dim s As String\nDim S As String\ns = \"a\"\n",
	} {
		r := checked(t, body(statements))
		if len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-local" || !r.Violations[0].Previous.HasLocation() || len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("BL03: %+v", r)
		}
	}
}
