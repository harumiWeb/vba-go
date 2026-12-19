package compile

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/testfixture"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func TestIssue72CaseOrigins(t *testing.T) {
	fixture := issue72Fixture(t)
	for _, token := range []string{"", "=", "<>"} {
		text, op, spelling := fixture, "=", "Case \"A\""
		start := strings.Index(text, spelling)
		if token != "" {
			text = testfixture.ReplaceOnce(t, fixture, issue72Select, strings.Replace(issue72If, "=", token, 1))
			start = strings.Index(text, "If mark ") + len("If mark ")
			op, spelling = token, token
		}
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, text)
			if !r.ir.coverage.complete() || len(r.conditions) != 1 {
				t.Fatalf("expected one checked condition: %+v", r)
			}
			c := r.conditions[0]
			b := r.ir.procedures[0].operations[1].branch.condition
			origin := syntax.Atom{Text: spelling, Span: issue72Span(t, r.ir.source, spelling, start)}
			want := origin
			if token == "" {
				want = syntax.Atom{}
				if c.singleCase == nil || c.value.site != origin || b.site != origin {
					t.Fatalf("missing Case origin: %+v / %+v", c, b)
				}
			} else if c.singleCase != nil {
				t.Fatal("explicit If gained a Case origin")
			}
			if c.value.operator != want || c.value.stringComparison != op || b.binary == nil ||
				b.binary.operator != want || b.binary.stringComparison != op {
				t.Fatalf("semantic operation %q and token %q diverged: %+v / %+v", op, token, c, b)
			}
			programs, id, err := prepareCallableModule(r.ir, "Score")
			if err != nil {
				t.Fatal(err)
			}
			code := programs[id].Code[1].Condition
			if len(code) != 3 || code[2].Op != vm.CompareString || code[2].Operator != op || code[2].Span != origin.Span {
				t.Fatalf("comparison lost origin: %+v", code)
			}
		}
	}
}

func TestIssue72CaseScopeAndLayout(t *testing.T) {
	fixture := issue72Fixture(t)
	empty := testfixture.ReplaceOnce(t, fixture, issue72Init+"\n", "")
	issue72Long(t, empty, "A", 7)
	issue72Long(t, testfixture.ReplaceOnce(t, empty, "Case \"A\"", "Case \"\""), "X", 3)
	other := testfixture.ReplaceOnce(t, fixture, issue72Init, "Dim other As String\nother = \"A\"\n"+issue72Init)
	issue72Long(t, other, "X", 7)
	issue72Long(t, testfixture.ReplaceOnce(t, other, "Select Case mark", "Select Case OTHER"), "X", 3)
	// Keep both operands String to isolate the storage-role exclusion.
	result := "Option Explicit\nPublic Function Score(ByVal row As String) As String\n" +
		"Score = \"A\"\nSelect Case Score\nCase \"A\"\nScore = \"yes\"\nCase Else\nScore = \"no\"\nEnd Select\nEnd Function\n"
	global := testfixture.ReplaceOnce(t, empty, "Dim mark As String\n", "")
	global = testfixture.ReplaceOnce(t, global, "Public Function", "Private mark As String\nPublic Function")
	for _, text := range []string{result, global} {
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, text)
			issue72RequireRejectedSelect(t, r, issue72SelectSpan(t, r.ir.source))
			issue72RejectProof(t, r.ir)
		}
	}
	for _, tc := range []struct{ name, old, replacement string }{
		{"long-with-string-case", "Dim mark As String\n" + issue72Init, "Dim mark As Long\nmark = 1"},
		{"result", "Select Case mark", "Select Case Score"},
		{"module", "Select Case mark", "Select Case sharedName"},
		{"qualified", "Score = 3", "SingleCase.k = 3"},
		{"indexed", "Score = 3", "k(0) = 3"},
		{"array", "Score = 3", "k = 3"},
		{"comparison", "Score = 7", "flag = mark = \"A\""},
		{"nested-call", "Score = 7", "Score = Len(row) + 1"},
		{"declaration", "Score = 7", "Dim k As Long\nScore = 7"},
		{"missing-end", "End Select\n", ""},
		{"missing-rhs", "Score = 7", "Score ="},
		{"colon", "Score = 3", "Score = 3: Score = 5"},
		{"adjacent", "Score = 7", "Score = 7 Score = 5"},
		{"continued", "Score = 3", "Score = 1 + _\n2"},
		{"header-continuation", "Select Case mark", "Select Case _\nmark"},
		{"label", "End Select", "End Select\nTail:"},
		{"omitted-explicit", "Option Explicit\n", ""},
		{"unknown-attributes", issue72Init, "mark = \"A\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := testfixture.ReplaceOnce(t, fixture, tc.old, tc.replacement)
			switch tc.name {
			case "module":
				text = testfixture.ReplaceOnce(t, text, "Public Function", "Private sharedName As Long\nPublic Function")
			case "indexed", "array":
				text = testfixture.ReplaceOnce(t, text, issue72Init, "Dim k(0 To 1) As Long\n"+issue72Init)
			case "qualified":
				text = testfixture.ReplaceOnce(t, text, "Public Function", "Public k As Long\nPublic Function")
			case "comparison":
				text = testfixture.ReplaceOnce(t, text, issue72Init, "Dim flag As Boolean\n"+issue72Init)
			}
			input := issue72Input(text)
			input.AttributesKnownEmpty = tc.name != "unknown-attributes"
			for _, mode := range issue72Modes {
				r, err := mode.check(input)
				if err != nil || r.ir == nil || r.ir.coverage.complete() {
					t.Fatalf("%s accepted incomplete source: %+v, %v", mode.name, r, err)
				}
				if _, _, err := prepareCallableModule(r.ir, "Score"); err == nil {
					t.Fatal("incomplete Select prepared")
				}
				switch tc.name {
				case "result", "long-with-string-case", "module", "unknown-attributes", "omitted-explicit", "label":
					issue72RequireNoSelectorFact(t, r, issue72SelectSpan(t, r.ir.source))
				case "indexed", "qualified", "comparison", "nested-call", "declaration":
					issue72RequireRejectedSelect(t, r, issue72SelectSpan(t, r.ir.source))
				}
			}
		})
	}
	// A bare array operand can pass the old Long name lookup. The
	// scalar storage slot must not be used, even on the unselected path.
	array := testfixture.ReplaceOnce(t, fixture, issue72Init, "Dim k(0 To 1) As Long\n"+issue72Init)
	array = testfixture.ReplaceOnce(t, array, "Score = 7", "Score = k + 1")
	for _, mode := range issue72Modes {
		issue72RejectProof(t, issue72Checked(t, mode.check, array).ir)
	}
	body, err := CheckStandardModuleBody(profileProject(t, fixture, true))
	if err != nil || body.Verdict() != "indeterminate" || body.Body.Assignment != nil ||
		!slices.ContainsFunc(body.Body.Checks, func(c BodyCheck) bool { return c.ID == "source-shape" && !c.Complete }) {
		t.Fatalf("ADR-0004 source gate: %+v, %v", body, err)
	}
}

func TestIssue72CaseSurroundingExits(t *testing.T) {
	text := testfixture.ReplaceOnce(t, issue72Fixture(t), issue72Init, "Dim k As Long\n"+issue72Init)
	text = testfixture.ReplaceOnce(t, text, "End Select", "End Select\n"+
		"For k = 1 To 2\nIf k = 1 Then\nExit For\nEnd If\nScore = 99\nNext k\n"+
		"Do While k = 1\nExit Do\nScore = 98\nLoop\nScore = Score + k")
	issue72Long(t, text, "A", 4)
	issue72Long(t, text, "X", 8)
}

func issue72RejectProof(t *testing.T, m *boundModule) {
	t.Helper()
	_, _, err := prepareCallableModule(m, "Score")
	failure, ok := errors.AsType[*ExecutionError](err)
	if !ok || failure.Code != ExecutionUnsupported {
		t.Fatalf("corrupted Case prepared or misclassified: %v", err)
	}
}

func TestIssue72CaseBeforeAssembly(t *testing.T) {
	text := issue72Fixture(t) + "Private Function Peer() As Long\nDim mark As String\nPeer = 1\nEnd Function\n"
	for _, mutation := range []string{
		"control", "missing", "foreign", "foreign-proof", "snapshot", "type", "array", "order", "duplicate-array",
		"conversion", "origin", "fake-token", "literal", "raw-literal", "missing-then", "missing-else", "lost-assignment",
	} {
		t.Run(mutation, func(t *testing.T) {
			s, err := source.NewSnapshot(text)
			if err != nil {
				t.Fatal(err)
			}
			module, err := parseSource(s)
			if err != nil || len(module.Items) != 3 {
				t.Fatalf("unexpected module: %+v, %v", module, err)
			}
			r := check(issue72Input(text), module)
			if len(r.conditions) != 1 || len(r.Gaps) != 0 || len(r.Violations) != 0 {
				t.Fatalf("control: %+v", r)
			}
			c := &r.conditions[0]
			proc := &module.Items[1]
			item := &proc.Body[2]
			foreign := module.Items[2].Body[0].Name
			switch mutation {
			case "missing":
				c.value.left.declaration = syntax.Atom{}
			case "foreign", "foreign-proof":
				c.value.left.declaration = foreign
				if mutation == "foreign-proof" {
					c.singleCase.variable = foreign
					c.singleCase.local = boundID{foreign.Span, boundLocalRole}
				}
			case "snapshot":
				other, err := source.NewSnapshot(text)
				if err != nil {
					t.Fatal(err)
				}
				c.value.left.declaration.Span = issue72Span(t, other, "mark", 71)
			case "type":
				proc.Body[0].Type = proc.Type
			case "array":
				proc.Body[0].DynamicArrayDeclaration = true
			case "order":
				proc.Body[0], proc.Body[2] = proc.Body[2], proc.Body[0]
			case "duplicate-array":
				d := proc.Body[0]
				d.DynamicArrayDeclaration = true
				proc.Body = append(proc.Body, d)
			case "conversion":
				c.conversion = nil
			case "origin":
				c.value.site = item.Else
			case "fake-token":
				c.value.operator = syntax.Atom{Text: "=", Span: item.Case.Header.Span}
			case "literal":
				c.value.right.site = item.Case.Header
			case "raw-literal":
				item.Case.Literal = item.Case.Selector
			case "missing-then":
				item.Body = nil
			case "missing-else":
				item.Alternative = nil
			case "lost-assignment":
				r.ValueAssignments = slices.DeleteFunc(r.ValueAssignments, func(a ValueAssignment) bool {
					return a.Span == item.Alternative[0].Span
				})
			}
			m := buildBoundModule(module, &r, boundSymbols(module))
			if mutation == "control" {
				if _, _, err := prepareCallableModule(m, "Score"); err != nil {
					t.Fatal(err)
				}
				return
			}
			if m.coverage.complete() {
				t.Fatal("lost evidence did not leave a hole")
			}
			issue72RejectProof(t, m)
		})
	}
}

func TestIssue72CaseAfterAssembly(t *testing.T) {
	text := issue72Fixture(t)
	for _, mutation := range []string{
		"missing", "id", "owner", "role", "snapshot", "type", "dynamic", "fixed", "duplicate", "redirect",
		"condition", "conversion", "operand", "origin", "literal", "else", "end", "then-body", "else-body", "swap", "operation", "proof", "destination",
	} {
		t.Run(mutation, func(t *testing.T) {
			r := issue72Checked(t, Check, text)
			m := r.ir
			if _, _, err := prepareCallableModule(m, "Score"); err != nil {
				t.Fatal(err)
			}
			proc := &m.procedures[0]
			b := proc.operations[1].branch
			binary := b.condition.binary
			id := binary.left.declaration
			sym := m.symbols[id]
			switch mutation {
			case "id":
				sym.id = boundID{}
			case "owner":
				sym.owner = proc.result
			case "role":
				sym.id.role = boundParameterRole
			case "snapshot":
				other, err := source.NewSnapshot(text)
				if err != nil {
					t.Fatal(err)
				}
				sym.name.Span = issue72Span(t, other, "mark", 71)
			case "type":
				sym.typ = m.symbols[proc.result].typ
			case "dynamic":
				sym.dynamicArray = true
			case "fixed":
				sym.arrayDimensions = []syntax.ArrayBound{{Upper: b.then[0].assignment.value.site}}
			case "duplicate":
				other := sym
				other.id.declaration = binary.left.site.Span
				other.name = binary.left.site
				m.symbols[other.id] = other
			case "redirect":
				binary.left.declaration = proc.parameters[0]
			case "condition":
				binary.stringComparison = "<>"
			case "conversion":
				b.conversion = &letConversion{"String", "Boolean"}
			case "operand":
				binary.rightConversion.from = "Long"
			case "origin":
				b.condition.site = b.elseSite
			case "literal":
				binary.right.site.Span = b.endSite.Span
			case "else":
				b.elseSite = syntax.Atom{}
			case "end":
				b.endSite = syntax.Atom{}
			case "then-body":
				b.then = nil
			case "else-body":
				b.otherwise = nil
			case "swap":
				b.then, b.otherwise = b.otherwise, b.then
			case "proof":
				proc.cases = nil
			case "destination":
				b.then[0].assignment.target.id = proc.parameters[0]
			case "operation":
				proc.operations = proc.operations[:1]
			}
			m.symbols[id] = sym
			if mutation == "missing" {
				delete(m.symbols, id)
			}
			issue72RejectProof(t, m)
		})
	}
}

// Exercise the actual prepared If separately from API argument validation.
// Each successful budget tick has one context check, before the budget gate.
func TestIssue72PreparedCaseLimits(t *testing.T) {
	text := testfixture.ReplaceOnce(t, issue72Fixture(t), "Case \"A\"", "Case \"😀AB\"")
	r := issue72Checked(t, checkRuntime, text)
	programs, entry, err := prepareCallableModule(r.ir, "Score")
	if err != nil {
		t.Fatal(err)
	}
	s := r.ir.source
	selector := issue72Span(t, s, "mark", strings.Index(text, "Select Case ")+len("Select Case "))
	literal := issue72Span(t, s, "\"😀AB\"", strings.Index(text, "\"😀AB\""))
	header := issue72Span(t, s, "Case \"😀AB\"", strings.Index(text, "Case \"😀AB\""))
	for _, tc := range []struct {
		row, stmt string
		want      int64
	}{{"😀AB", "Score = 3", 3}, {"😀AX", "Score = 7", 7}} {
		branch := issue72Span(t, s, tc.stmt, strings.Index(text, tc.stmt))
		arg := vm.Value{Kind: vm.ValueKindString, String: utf16.Encode([]rune(tc.row))}
		var sites []source.Span
		complete := false
		for budget := 1; budget <= 256; budget++ {
			result, err := vm.ExecuteFunctionValue(t.Context(), programs, entry, arg, uint64(budget), 128)
			if err == nil {
				if result.Value.Kind != vm.ValueKindLong || result.Value.Number != tc.want || result.Used != uint64(budget) {
					t.Fatalf("budget %d: %+v", budget, result)
				}
				complete = true
				break
			}
			limit, ok := errors.AsType[*vm.ExecutionError](err)
			if !ok || limit.Code != vm.ErrorBudget || limit.Class() != vm.ErrorClassResourceLimit || limit.Err == nil {
				t.Fatalf("budget %d: %v", budget, err)
			}
			if n, has := limit.Number(); n != 0 || has {
				t.Fatal("budget acquired guest error number")
			}
			site := limit.Span
			if site != selector && site != literal && site != header && site != branch {
				continue
			}
			sites = append(sites, site)
			for _, maxBudget := range []int{256, budget} {
				ctx, cancel := context.WithCancel(t.Context())
				trigger := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: budget + 1}
				_, err := vm.ExecuteFunctionValue(trigger, programs, entry, arg, uint64(maxBudget), 128)
				cancel()
				failure, ok := errors.AsType[*vm.ExecutionError](err)
				if !ok || failure.Class() != vm.ErrorClassCancellation || failure.Code != vm.ErrorCancelled ||
					!errors.Is(err, context.Canceled) || failure.Span != site {
					t.Fatalf("cancel tick %d, budget %d, want %v: %v", budget+1, maxBudget, site, err)
				}
				if n, has := failure.Number(); n != 0 || has {
					t.Fatal("cancellation acquired guest error number")
				}
			}
		}
		// Four UTF-16 units (including the surrogate pair) in both
		// pushes and comparisons. The miss differs at the last unit.
		want := []source.Span{selector, literal, literal, literal, literal, literal, header, header, header, header, header, branch}
		if !complete || !slices.Equal(sites, want) {
			t.Fatalf("%q: incomplete or wrong tick sites: %v", tc.row, sites)
		}
	}
}
