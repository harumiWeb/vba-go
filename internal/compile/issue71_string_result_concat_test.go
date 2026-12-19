package compile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const (
	issue71Header  = "Option Explicit\nPublic Function Normalize(ByVal row As String) As String\n"
	issue71Initial = issue71Header + "Normalize = Normalize & row\nEnd Function\n"
	issue71Frame   = issue71Header + "Normalize = Decorate(row) & Decorate(\"\")\nEnd Function\n" +
		"Private Function Decorate(ByVal part As String) As String\nIf Len(part) > 0 Then\n" +
		"Decorate = Trim$(part)\nEnd If\nDecorate = Decorate & \"!\"\nEnd Function\n"
)

func issue71Fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/issue71-string-result-concat.bas")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != "22713ce44788aa914cda83f1a282c3d2f2b5fe2819c808618f3f7dcf544ccce9" {
		t.Fatalf("original c-result bytes changed: %s", got)
	}
	return string(data)
}

func issue71Run(ctx context.Context, text, entry, row string, budget uint64, mode ExecutionCheckMode) (ExecutionResult, error) {
	in := Input{ProjectName: "Issue71", ModuleName: "Results", Text: text, AttributesKnownEmpty: true}
	return ExecuteFunction(ctx, in, entry, []ExecutionArgument{{Kind: ExecutionArgumentString, String: row}}, budget, mode)
}

// MS-VBAL 3.0 §§2.3, 5.3.1, 5.6.2.1, 5.6.10, String concatenation
// and Trim$. Expected values are specified, pending reference verification.
func TestIssue71StringResults(t *testing.T) {
	text := issue71Fixture(t)
	const repeat = issue71Header + "Normalize = Normalize & row\nNormalize = Normalize & \"!\"\nEnd Function\n"
	const right = issue71Header + "Normalize = Trim$(row)\nNormalize = \"!\" & nOrMaLiZe\nEnd Function\n"
	const local = issue71Header + "Dim token As String\ntoken = Trim$(row)\nNormalize = \"X\"\nnormalize = token & NORMALIZE\nEnd Function\n"
	// Former String boundary in TestIssue69Boundaries, now a positive case.
	const tally = "Option Explicit\nPublic Function Tally(ByVal row As String) As String\nTally = Tally & row\nEnd Function\n"
	for _, tc := range []struct{ text, entry, row, want string }{
		{text, "Normalize", " A ", "A!"},
		{text, "Normalize", "", "!"},
		{text, "Normalize", " x y ", "x y!"},
		{issue71Initial, "Normalize", "AB", "AB"},
		{issue71Initial, "Normalize", "", ""},
		{tally, "Tally", "AB", "AB"},
		{right, "Normalize", " A ", "!A"},
		{repeat, "Normalize", "", "!"},
		{repeat, "Normalize", "日本😀", "日本😀!"},
		{local, "Normalize", " AB ", "ABX"},
		{issue71Frame, "Normalize", "AB", "AB!!"},
	} {
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := issue71Run(t.Context(), tc.text, tc.entry, tc.row, 100000, mode)
			if err != nil || got.Value != (ExecutionValue{Type: "String", String: tc.want}) || got.Instructions == 0 {
				t.Fatalf("mode %d %s(%q) = %+v, %v, want %q\n%s", mode, tc.entry, tc.row, got, err, tc.want, tc.text)
			}
		}
	}
	for _, r := range issue69Checks(t, tally) {
		if !r.ir.coverage.complete() || len(r.ValueAssignments) != 1 || len(r.Calls) != 0 ||
			r.ValueAssignments[0].expression.left.result != r.ir.procedures[0].result {
			t.Fatalf("Tally result read: %+v", r)
		}
	}
	for _, r := range issue69Checks(t, text) {
		if !r.ir.coverage.complete() || len(r.ValueAssignments) != 2 || len(r.ir.procedures[0].operations) != 2 ||
			r.ValueAssignments[0].expression.intrinsic != intrinsic.TrimString ||
			r.ir.procedures[0].operations[0].assignment.target.id != r.ir.procedures[0].result {
			t.Fatalf("Trim$ must write the same result first: %+v", r)
		}
	}
	for _, inspect := range []func(*Project) (StaticProfileInspection, error){CheckStaticProfile, CheckLongFunctionFeaturesProfile} {
		p, err := inspect(profileProject(t, text, true))
		if err != nil || p.Verdict() != "indeterminate" || p.Result.ir == nil || !p.Result.ir.coverage.complete() {
			t.Fatalf("unexpected static profile: %+v, %v", p, err)
		}
		if l, v := LongFunctionExecutionSupport(p); l != "not_assessed" || v != "not_assessed" {
			t.Fatalf("unexpected support: %s %s", l, v)
		}
	}
}

func TestIssue71ResultIdentity(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, rhs := range []string{"nOrMaLiZe & row", "row & nOrMaLiZe"} {
			stmt := "Normalize = " + rhs
			text := strings.ReplaceAll(issue71Header+"' 日本😀\n"+stmt+"\nEnd Function\n", "\n", nl)
			for _, r := range issue69Checks(t, text) {
				m := r.ir
				if !m.coverage.complete() || len(m.procedures) != 1 || len(m.procedures[0].operations) != 1 ||
					len(r.ValueAssignments) != 1 || len(r.Calls) != 0 {
					t.Fatalf("incomplete: %+v", r)
				}
				p := &m.procedures[0]
				op := p.operations[0]
				a := op.assignment
				fact := r.ValueAssignments[0]
				identity := letConversion{"String", "String"}
				if a == nil || a.value.binary == nil || a.target.id != p.result || a.conversion != identity ||
					a.value.typ != "String" || !fact.FunctionResult || fact.Target != a.target.site || fact.Value != a.value.site ||
					p.result != (boundID{p.id.declaration, boundResultRole}) || p.id.role != boundProcedureRole ||
					fact.Declaration.Span != p.id.declaration || len(operationCalls(op)) != 0 {
					t.Fatalf("wrong result assignment: %+v", op)
				}
				for _, id := range []boundID{p.id, p.result} {
					s := m.symbols[id]
					if s.owner != p.id || s.id != id || s.name != fact.Declaration || s.typ != fact.TargetType || s.kind != syntax.Function {
						t.Fatalf("wrong symbol: %+v", s)
					}
				}
				b := a.value.binary
				if b.leftConversion != identity || b.rightConversion != identity || b.operator.Text != "&" {
					t.Fatalf("wrong concatenation: %+v", b)
				}
				start := strings.Index(text, stmt)
				assertFunctionSite(t, p.result.declaration, m.source, "Normalize", strings.Index(text, "Normalize"))
				assertFunctionSite(t, op.span, m.source, stmt, start)
				assertFunctionSite(t, a.target.site.Span, m.source, "Normalize", start)
				assertFunctionSite(t, a.value.site.Span, m.source, rhs, strings.Index(text, rhs))
				assertFunctionSite(t, b.operator.Span, m.source, "&", strings.Index(text, "&"))
				programs, entry, err := prepareCallableModule(m, "Normalize")
				program := programs[entry]
				if err != nil || len(program.Code) != 1 || len(program.Parameters) != 1 || program.Result == program.Parameters[0] ||
					program.Slots[program.Result].Kind != vm.ValueKindString || len(program.Slots[program.Result].String) != 0 {
					t.Fatalf("wrong frame: %+v, %v", program, err)
				}
				code := program.Code[0]
				if code.Op != vm.AssignString || code.Location != program.Result || code.Span != op.span ||
					code.ValueSpan != a.value.site.Span || len(code.Value) != 3 ||
					code.Value[2].Op != vm.ConcatString || code.Value[2].Span != b.operator.Span {
					t.Fatalf("wrong program: %+v", code)
				}
				for i, name := range strings.Split(rhs, " & ") {
					id, loc := p.parameters[0], program.Parameters[0]
					leaf := []*checkedExpression{fact.expression.left, fact.expression.right}[i]
					want := boundID{}
					if name != "row" {
						id, loc, want = p.result, program.Result, p.result
					}
					v := []boundValue{b.left, b.right}[i]
					load := code.Value[i]
					if leaf.result != want || leaf.site != v.site || leaf.declaration != m.symbols[id].name ||
						v.declaration != id || v.typ != "String" || load.Op != vm.LoadString || load.Location != loc || load.Span != v.site.Span {
						t.Fatalf("operand %d: %+v, %+v", i, v, load)
					}
					assertFunctionSite(t, load.Span, m.source, name, strings.LastIndex(text, name))
				}
				for _, slots := range []vm.Storage{{}, {program.Result: {Kind: vm.ValueKindLong}}} {
					slots[program.Parameters[0]] = vm.Value{Kind: vm.ValueKindString}
					_, err := vm.Execute(t.Context(), program.Code, slots, 100)
					failure, ok := errors.AsType[*ExecutionError](err)
					if !ok || failure.Code != ExecutionUnsupported {
						t.Fatalf("bad result slot: %v", err)
					}
					assertFunctionSite(t, failure.Span, m.source, "nOrMaLiZe", strings.Index(text, "nOrMaLiZe"))
				}
			}
		}
	}
}

func TestIssue71CorruptConcat(t *testing.T) {
	const text = issue71Header + "Dim held As String\nNormalize = Normalize & row\nEnd Function\n" +
		"Private Function Peer(ByVal s As String) As String\nEnd Function\n"
	in := issue69Input(text)
	r, err := Check(in)
	if err != nil || !r.ir.coverage.complete() || len(r.ValueAssignments) != 1 || len(r.ir.procedures) != 2 {
		t.Fatalf("control: %+v, %v", r, err)
	}
	other, err := Check(in)
	if err != nil || other.ir.source == r.ir.source {
		t.Fatalf("need a distinct snapshot: %v", err)
	}
	own, peer := r.ir.procedures[0], r.ir.procedures[1]
	for _, fault := range []string{
		"missing-fact", "missing-root", "missing-leaf", "missing-id", "procedure-id", "result-flag",
		"missing-symbol", "missing-procedure", "owner", "procedure-owner", "symbol-id", "procedure-symbol-id",
		"kind", "procedure-kind", "type", "procedure-type", "header", "procedure-header", "array",
		"target", "target-type", "target-site", "statement", "rhs", "root-kind", "root-site", "root-type", "operator",
		"use", "snapshot-use", "leaf-kind", "leaf-type", "call", "extra-id", "peer-site", "peer-decl", "peer-type",
		"both-peer", "both-snapshot", "local-fallback", "module-fallback", "raw-call", "raw-kind", "raw-operator",
		"raw-qualified", "raw-index", "raw-hidden-local", "raw-header", "raw-snapshot", "raw-scope", "raw-collision",
	} {
		t.Run(fault, func(t *testing.T) {
			mod, err := parseSource(r.ir.source)
			if err != nil {
				t.Fatal(err)
			}
			facts := check(in, mod)
			symbols := maps.Clone(r.ir.symbols)
			maps.Copy(symbols, other.ir.symbols)
			proc := &mod.Items[1]
			held := proc.Body[0].Name
			stmt := &proc.Body[1]
			site := stmt.Span
			a := &facts.ValueAssignments[0]
			root := a.expression
			left, right := root.left, root.right
			foreign := other.ValueAssignments[0]
			id := own.result
			if strings.HasPrefix(fault, "procedure-") {
				id = own.id
			}
			s := symbols[id]
			switch fault {
			case "missing-fact":
				facts.ValueAssignments = nil
			case "missing-root":
				a.expression = nil
			case "missing-leaf":
				root.left = nil
			case "missing-id":
				left.result = boundID{}
			case "procedure-id":
				left.result = own.id
			case "result-flag":
				a.FunctionResult, a.Declaration = false, held
			case "missing-symbol":
				delete(symbols, own.result)
			case "missing-procedure":
				delete(symbols, own.id)
			case "owner", "procedure-owner":
				s.owner = peer.id
				symbols[id] = s
			case "symbol-id", "procedure-symbol-id":
				s.id = peer.result
				symbols[id] = s
			case "kind", "procedure-kind":
				s.kind = syntax.Sub
				symbols[id] = s
			case "type", "procedure-type":
				s.typ = proc.Parameters[0].Type
				symbols[id] = s
			case "header", "procedure-header":
				s.name = a.Target
				symbols[id] = s
			case "array":
				s.dynamicArray = true
				symbols[id] = s
			case "target":
				a.Declaration = held
			case "target-type":
				a.TargetType = foreign.TargetType
			case "target-site":
				a.Target = left.site
			case "statement":
				a.Span = foreign.Span
			case "rhs":
				a.Value = foreign.Value
			case "root-kind":
				root.kind = syntax.ComparisonExpression
			case "root-site":
				root.site = left.site
			case "root-type":
				root.typ = "Long"
			case "operator":
				root.operator = foreign.expression.operator
			case "use":
				left.site = a.Target
			case "snapshot-use":
				left.site = foreign.expression.left.site
			case "leaf-kind":
				left.kind = syntax.StringExpression
			case "leaf-type":
				left.typ = "Long"
			case "call":
				left.call = &Call{}
			case "extra-id":
				right.result = own.result
			case "peer-site":
				right.site = left.site
			case "peer-decl":
				right.declaration = held
			case "peer-type":
				right.typ = "Long"
			case "both-peer", "both-snapshot":
				fake := peer.result
				if fault == "both-snapshot" {
					fake = other.ir.procedures[0].result
				}
				a.Declaration, a.TargetType = symbols[fake].name, symbols[fake].typ
				left.result, left.declaration = fake, a.Declaration
			case "local-fallback", "module-fallback":
				left.result, left.declaration = boundID{}, held
				if fault == "module-fallback" {
					delete(symbols, boundID{held.Span, boundLocalRole})
					fake := boundID{held.Span, boundModuleVariableRole}
					symbols[fake] = boundSymbol{id: fake, name: held, typ: proc.Body[0].Type, kind: syntax.ModuleVariable}
				}
			case "raw-call":
				stmt.Arithmetic.Left.Call = &syntax.Item{Kind: syntax.SimpleValueCall}
			case "raw-kind":
				stmt.Arithmetic.Kind = syntax.GroupExpression
			case "raw-operator":
				stmt.Arithmetic.Operator.Text = "+"
			case "raw-qualified":
				stmt.Arithmetic.Left.Qualifier = held
			case "raw-index":
				stmt.Indices = []*syntax.Expression{stmt.Arithmetic.Right}
			case "raw-hidden-local":
				proc.Body = append(proc.Body, syntax.Item{Kind: syntax.Local, Name: proc.Name})
			case "raw-header":
				proc.Type = proc.Parameters[0].Type
			case "raw-snapshot":
				stmt.Arithmetic.Right.Site = foreign.expression.right.site
			case "raw-collision":
				mod.Items[2].Name.Text = "nOrMaLiZe"
			case "raw-scope":
				proc.Body[0].Kind = syntax.Unknown
			default:
				t.Fatal(fault)
			}
			m := buildBoundModule(mod, &facts, symbols)
			if len(m.procedures[0].operations) != 0 || !slices.Contains(m.coverage.holes, site) {
				t.Fatalf("lost original hole: %+v", m)
			}
			got, err := executeBoundFunction(t.Context(), m, "Normalize", vm.Value{Kind: vm.ValueKindString}, 100)
			span := issue69Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported)
			if span != firstCoverageSpan(m.coverage) || fault != "raw-scope" && span != site {
				t.Fatalf("wrong first hole: %v", span)
			}
		})
	}
}

func TestIssue71SavedBoundaries(t *testing.T) {
	const initial = "Normalize = Normalize & row"
	const call = "If row = \"AB\" Then\nNormalize = Normalize(\"Z\") & \"!\"\nElse\nNormalize = row\nEnd If"
	for _, tc := range []struct {
		body       string
		start, end int
	}{
		{"Dim Normalize As String\n" + initial, 97, 124},
		{call, 92, 124},
		{"Normalize = (Normalize & row)", 73, 102},
		{"Normalize = (Normalize) & row", 73, 102},
		{"Normalize = Normalize & row & \"!\"", 73, 106},
		{"Normalize = row & \"!\" & Normalize", 73, 106},
		{"Normalize = \"X\"\nNormalize = Normalize & Normalize", 89, 122},
		{"Dim token As String\ntoken = Normalize & row\nNormalize = token", 93, 116},
		{"Normalize = Trim$(Normalize) & row", 73, 107},
		{initial + "\nDim nOrMaLiZe As String", 73, 100},
		{"Normalize = missing & row\n" + initial, 73, 98},
	} {
		text := issue71Header + tc.body + "\nEnd Function\n"
		for _, r := range issue69Checks(t, text) {
			site, err := r.ir.source.Span(tc.start, tc.end)
			if err != nil || !slices.Contains(r.ir.coverage.holes, site) ||
				slices.ContainsFunc(r.ValueAssignments, func(a ValueAssignment) bool { return a.Span == site }) {
				t.Fatalf("expected statement hole: %+v, %v\n%s", r, err, text)
			}
			if tc.body == call {
				mod, err := parseSource(r.ir.source)
				if err != nil {
					t.Fatal(err)
				}
				root := mod.Items[1].Body[0].Body[0].Arithmetic
				if root == nil || root.Left == nil || root.Left.Kind != syntax.FunctionCallExpression || root.Left.Call == nil ||
					root.Left.Call.Kind != syntax.SimpleValueCall || mustSpanText(t, root.Left.Call.Span) != "Normalize(\"Z\")" {
					t.Fatalf("explicit call lost: %+v", root)
				}
			}
		}
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := issue71Run(t.Context(), text, "Normalize", "AB", 100000, mode)
			span := issue69Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported)
			issue68RequireExecutionSite(t, span, text, tc.start, tc.end)
		}
	}

	array := strings.Replace(issue71Initial, ") As String", ") As String()", 1)
	for _, r := range issue69Checks(t, array) {
		mod, err := parseSource(r.ir.source)
		if err != nil || slices.ContainsFunc(mod.Items, func(item syntax.Item) bool {
			return item.Kind == syntax.Function && strings.EqualFold(item.Type.Text, "String")
		}) {
			t.Fatalf("array header became scalar: %+v, %v", mod, err)
		}
	}
	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		got, err := issue71Run(t.Context(), array, "Normalize", "AB", 100000, mode)
		span := issue69Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported)
		issue68RequireExecutionSite(t, span, array, 16, 115)
	}
	for _, tc := range []struct {
		text string
		code diagnostic.Code
	}{
		{strings.Replace(issue71Initial, "Public", "Private nOrMaLiZe As Long\nPublic", 1), "compile.duplicate-module-member"},
		{issue71Initial + "Private Function nOrMaLiZe(ByVal s As String) As String\nnOrMaLiZe = s\nEnd Function\n", "compile.duplicate-sub"},
		{strings.Replace(issue71Initial, "ByVal row", "ByVal nOrMaLiZe", 1), "compile.parameter-function-name"},
	} {
		for _, r := range issue69Checks(t, tc.text) {
			if !slices.Equal(codes(r), []diagnostic.Code{tc.code}) || len(r.ir.procedures[0].operations) != 0 ||
				!slices.ContainsFunc(r.ir.coverage.holes, func(s source.Span) bool { return mustSpanText(t, s) == initial }) {
				t.Fatalf("lost conflict or hole: %+v", r)
			}
		}
		for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
			got, err := issue71Run(t.Context(), tc.text, "Normalize", "AB", 100000, mode)
			if issue69Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput).HasLocation() {
				t.Fatal("proved violation gained an instruction site")
			}
		}
	}
}

func TestIssue71ExcludedContexts(t *testing.T) {
	for _, body := range []string{
		"Normalize = Normalize", "Normalize = Normalize + row", "Normalize = -Normalize & row",
		"Normalize = row & (Normalize)", "Normalize = Normalize & (row)",
		"Normalize = Normalize & Trim$(row)", "Normalize = Normalize & 1",
		"Normalize = Results.Normalize & row", "Results.Normalize = Normalize & row",
		"Normalize = Normalize() & row", "Normalize = Normalize(row) & row",
		"If Normalize = row Then\nEnd If", "If Normalize & row = row Then\nEnd If",
		"Dim a() As String\nNormalize = a(Normalize) & row",
		"Dim a() As String\na(0) = Normalize & row",
		"Dim a() As String\nNormalize = Normalize & a",
		"Normalize = Normalize & later\nDim later As String",
		"Const c = 1\nNormalize = Normalize & row",
		"Normalize = Echo(Normalize) & row\nEnd Function\nPrivate Function Echo(ByVal s As String) As String",
		"Normalize = (Normalize & row",
	} {
		text := issue71Header + body + "\nEnd Function\n"
		for _, r := range issue69Checks(t, text) {
			if r.ir.coverage.complete() || len(r.ValueAssignments) != 0 {
				t.Fatalf("excluded source gained facts: %+v\n%s", r, text)
			}
		}
	}
}

func TestIssue71StringCopyLimits(t *testing.T) {
	const text = issue71Initial
	const stmt = "Normalize = Normalize & row"
	const rhs = "Normalize & row"
	// Two UTF-16 units for the argument. VM ticks 1–2 clone the input,
	// 3 enters AssignString, 4–5 load results and row, 6 checks concat,
	// 7–8 copy the units and 9–10 charge assignment before the store.
	// Output conversion then needs 2*2 + 4 bytes of work.
	for _, mode := range []ExecutionCheckMode{ExecutionCheckBasic, ExecutionCheckRuntime} {
		for _, tc := range []struct {
			budget uint64
			site   string
			start  int
		}{
			{3, "Normalize", strings.LastIndex(text, "Normalize")},
			{4, "row", strings.LastIndex(text, "row")},
			{5, "&", strings.Index(text, "&")},
			{6, "&", strings.Index(text, "&")},
			{7, "&", strings.Index(text, "&")},
			{8, stmt, len(issue71Header)},
			{9, stmt, len(issue71Header)},
			{10, rhs, strings.Index(text, rhs)},
			{17, rhs, strings.Index(text, rhs)},
		} {
			got, err := issue71Run(t.Context(), text, "Normalize", "😀", tc.budget, mode)
			span := issue69Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget)
			issue70Site(t, span, text, tc.site, tc.start)
		}
		want := ExecutionResult{Value: ExecutionValue{Type: "String", String: "😀"}, Instructions: 18}
		got, err := issue71Run(t.Context(), text, "Normalize", "😀", 18, mode)
		if err != nil || got != want {
			t.Fatalf("exact budget: %+v, %v", got, err)
		}
		// Two API checks precede VM ticks. Checks 13–16 belong to output.
		for _, tc := range []struct {
			check int
			site  string
		}{{1, ""}, {7, "row"}, {8, "&"}, {9, "&"}, {10, "&"}, {11, stmt}, {12, stmt}, {13, rhs}, {16, rhs}, {17, ""}} {
			ctx, cancel := context.WithCancel(t.Context())
			if tc.check == 1 {
				cancel()
			}
			hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: tc.check}
			got, err := issue71Run(hook, text, "Normalize", "😀", 18, mode)
			cancel()
			if tc.check == 17 {
				if err != nil || got != want || hook.remaining != 1 {
					t.Fatalf("post-output control: %+v, %v, remaining %d", got, err, hook.remaining)
				}
				continue
			}
			span := issue69Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled)
			if tc.site != "" {
				issue70Site(t, span, text, tc.site, strings.LastIndex(text, tc.site))
			} else if span.HasLocation() {
				t.Fatal("input cancellation gained a source location")
			}
		}
	}
}

func TestIssue71StoreOnlyAfterCopy(t *testing.T) {
	r, err := Check(issue69Input(issue71Initial))
	if err != nil || !r.ir.coverage.complete() {
		t.Fatalf("control: %+v, %v", r, err)
	}
	programs, entry, err := prepareCallableModule(r.ir, "Normalize")
	p := programs[entry]
	if err != nil || len(p.Code) != 1 || len(p.Parameters) != 1 {
		t.Fatalf("control program: %+v, %v", p, err)
	}
	// Run the lowered statement directly, with a prior result already
	// present. No input clone or output conversion occurs in vm.Execute.
	for _, budget := range []uint64{5, 7, 8} {
		slots := vm.Storage{
			p.Result:        {Kind: vm.ValueKindString, String: []uint16{'A'}},
			p.Parameters[0]: {Kind: vm.ValueKindString, String: []uint16{'B'}},
		}
		got, err := vm.Execute(t.Context(), p.Code, slots, budget)
		if budget == 8 {
			if err != nil || got.Used != 8 || !slices.Equal(got.Slots[p.Result].String, []uint16{'A', 'B'}) {
				t.Fatalf("exact copy: %+v, %v", got, err)
			}
			continue
		}
		site := p.Code[0].Span
		if budget == 5 {
			site = p.Code[0].Value[2].Span
		}
		failure, ok := errors.AsType[*ExecutionError](err)
		if !ok || failure.Code != ExecutionBudget || failure.Span != site || got.Slots != nil || got.Used != 0 ||
			!slices.Equal(slots[p.Result].String, []uint16{'A'}) || !slices.Equal(slots[p.Parameters[0]].String, []uint16{'B'}) {
			t.Fatalf("budget %d: partial write or wrong failure: %+v, %+v, %v", budget, slots, got, err)
		}
	}
}
