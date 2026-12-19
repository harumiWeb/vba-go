package compile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/testfixture"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const (
	issue72Budget = 100000
	issue72Init   = "mark = Trim$(row)"
	issue72Select = "Select Case mark\nCase \"A\"\nScore = 3\nCase Else\nScore = 7\nEnd Select"
	issue72If     = "If mark = \"A\" Then\nScore = 3\nElse\nScore = 7\nEnd If"
)

var issue72Modes = []struct {
	name  string
	mode  ExecutionCheckMode
	check func(Input) (Result, error)
}{
	{"basic", ExecutionCheckBasic, Check},
	{"runtime", ExecutionCheckRuntime, checkRuntime},
}

func issue72Fixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/issue72-single-string-case.bas")
	if err != nil {
		t.Fatal(err)
	}
	const want = "324722ed6ea6663639f4686291a65e964bcc798c3f071ffe52af6eac3c3da78b"
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); len(data) != 184 || got != want {
		t.Fatalf("fixture has %d bytes, SHA-256 %s; want 184 bytes and %s", len(data), got, want)
	}
	return string(data)
}

func issue72Input(text string) Input {
	return Input{ProjectName: "Issue72", ModuleName: "SingleCase", Text: text, AttributesKnownEmpty: true}
}

func issue72Args(row string, numbers ...int32) []ExecutionArgument {
	args := []ExecutionArgument{{Kind: ExecutionArgumentString, String: row}}
	for _, n := range numbers {
		args = append(args, ExecutionArgument{Kind: ExecutionArgumentLong, Long: n})
	}
	return args
}

func issue72Long(t *testing.T, text, row string, want int32, numbers ...int32) {
	t.Helper()
	for _, mode := range issue72Modes {
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Score", issue72Args(row, numbers...), issue72Budget, mode.mode)
		if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: want}) || got.Instructions == 0 || got.Instructions > issue72Budget {
			t.Errorf("%s Score(%q, %v) = %+v, %v; want Long %d", mode.name, row, numbers, got, err, want)
		}
	}
}

func issue72Span(t *testing.T, snapshot source.Snapshot, spelling string, start int) source.Span {
	t.Helper()
	text := snapshot.Text()
	end := start + len(spelling)
	if start < 0 || end > len(text) || text[start:end] != spelling {
		t.Fatalf("expected original %q at [%d,%d)", spelling, start, end)
	}
	span, err := snapshot.Span(start, end)
	if err != nil {
		t.Fatal(err)
	}
	return span
}

func issue72Checked(t *testing.T, check func(Input) (Result, error), text string) Result {
	t.Helper()
	r, err := check(issue72Input(text))
	if err != nil || r.ir == nil || r.ir.source.Text() != text {
		t.Fatalf("source check = %+v, %v", r, err)
	}
	return r
}

func TestIssue72SingleStringCaseExecution(t *testing.T) {
	fixture := issue72Fixture(t)
	control := testfixture.ReplaceOnce(t, fixture, issue72Select, issue72If)
	for _, form := range []struct{ name, text string }{{"if", control}, {"select", fixture}} {
		t.Run(form.name, func(t *testing.T) {
			for _, tc := range []struct {
				row  string
				want int32
			}{{"A", 3}, {"L", 7}, {"", 7}, {"a", 7}, {" A ", 3}} {
				issue72Long(t, form.text, tc.row, tc.want)
			}
		})
	}
}

func TestIssue72CasePreservesStringResultPreparation(t *testing.T) {
	text := testfixture.ReplaceOnce(t, issue72Fixture(t), ") As Long", ") As String")
	text = testfixture.ReplaceOnce(t, text, "Score = 3", "Score = Score & \"A\"")
	text = testfixture.ReplaceOnce(t, text, "Score = 7", "Score = \"B\" & Score")
	for _, mode := range issue72Modes {
		m := issue72Checked(t, mode.check, text).ir
		if _, _, err := prepareCallableModule(m, "Score"); err != nil {
			t.Fatalf("%s: %v", mode.name, err)
		}
		branch := m.procedures[0].operations[1].branch
		result := m.procedures[0].result
		if branch == nil || branch.then[0].assignment.value.binary.left.declaration != result ||
			branch.otherwise[0].assignment.value.binary.right.declaration != result {
			t.Fatal("Case branch lost the existing String result binding")
		}
	}
}

func TestIssue72SingleStringCasePrepared(t *testing.T) {
	fixture := issue72Fixture(t)
	const quoted = "\"日本😀\"\"A\""
	utf := testfixture.ReplaceOnce(t, fixture, "Case \"A\"", "Case "+quoted)
	utf = testfixture.ReplaceOnce(t, utf, issue72Init, "' 日本語😀\n"+issue72Init)
	utf = strings.ReplaceAll(utf, "\n", "\r\n")
	empty := testfixture.ReplaceOnce(t, fixture, "Case \"A\"", "Case \"\"")
	for _, tc := range []struct{ name, text, token, value, miss string }{
		{"original", fixture, "\"A\"", "A", "a"},
		{"utf8-crlf", utf, quoted, "日本😀\"A", "日本😀\"a"},
		{"empty", empty, "\"\"", "", "A"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range issue72Modes {
				t.Run(mode.name, func(t *testing.T) {
					r := issue72Checked(t, mode.check, tc.text)
					if !r.ir.coverage.complete() || len(r.ir.procedures) != 1 {
						t.Fatalf("incomplete checked Select: gaps=%+v holes=%+v violations=%+v", r.Gaps, r.ir.coverage.holes, r.Violations)
					}
					s := r.ir.source // The parser has closed before Check returns.
					start := strings.Index(tc.text, "Select Case mark")
					end := strings.Index(tc.text, "End Select")
					header := strings.Index(tc.text, "Case "+tc.token)
					selector := issue72Span(t, s, "mark", start+len("Select Case "))
					literal := issue72Span(t, s, tc.token, header+len("Case "))
					comparison := issue72Span(t, s, "Case "+tc.token, header)
					otherwise := issue72Span(t, s, "Case Else", strings.Index(tc.text, "Case Else"))
					endSite := issue72Span(t, s, "End Select", end)
					whole := issue72Span(t, s, tc.text[start:end+len("End Select")], start)
					init := issue72Span(t, s, issue72Init, strings.Index(tc.text, issue72Init))
					yes := issue72Span(t, s, "Score = 3", strings.Index(tc.text, "Score = 3"))
					no := issue72Span(t, s, "Score = 7", strings.Index(tc.text, "Score = 7"))
					decl := issue72Span(t, s, "mark", strings.Index(tc.text, "Dim mark")+len("Dim "))
					local := boundID{decl, boundLocalRole}
					p := r.ir.procedures[0]
					symbol, exists := r.ir.symbols[local]
					if !exists || symbol.id != local || symbol.owner != p.id || symbol.name.Span != decl ||
						symbol.typ.Text != "String" || symbol.dynamicArray || len(symbol.arrayDimensions) != 0 {
						t.Fatalf("wrong selector declaration: %+v", symbol)
					}
					issue72RequireInit(t, r, init, local)
					if len(p.operations) != 2 || p.operations[0].span != init || p.operations[1].span != whole {
						t.Fatalf("parent must contain initialization then Select: %+v", p.operations)
					}
					branch := p.operations[1].branch
					if branch == nil || branch.elseSite != (syntax.Atom{Text: "Case Else", Span: otherwise}) ||
						branch.endSite != (syntax.Atom{Text: "End Select", Span: endSite}) ||
						branch.contextType != "Boolean" || branch.conversion == nil ||
						*branch.conversion != (letConversion{"Boolean", "Boolean"}) || branch.condition.typ != "Boolean" {
						t.Fatalf("wrong Bound If: %+v", branch)
					}
					binary := branch.condition.binary
					if binary == nil || binary.left.declaration != local || binary.left.site != (syntax.Atom{Text: "mark", Span: selector}) ||
						binary.right.declaration != (boundID{}) || binary.right.site != (syntax.Atom{Text: tc.token, Span: literal}) ||
						binary.left.typ != "String" || binary.right.typ != "String" ||
						binary.leftConversion != (letConversion{"String", "String"}) || binary.rightConversion != (letConversion{"String", "String"}) {
						t.Fatalf("wrong typed operands in source order: %+v", binary)
					}
					for i, ops := range [][]boundOperation{branch.then, branch.otherwise} {
						site := [2]source.Span{yes, no}[i]
						if len(ops) != 1 || ops[0].span != site || ops[0].assignment == nil {
							t.Fatalf("missing branch %d assignment: %+v", i, ops)
						}
						a := ops[0].assignment
						if a.target.id != p.result || a.conversion != (letConversion{"Integer", "Long"}) ||
							a.value.site.Text != [2]string{"3", "7"}[i] ||
							!slices.ContainsFunc(r.ValueAssignments, func(f ValueAssignment) bool {
								return f.Span == site && f.FunctionResult && f.Declaration.Span == p.result.declaration &&
									f.SourceType == "Integer" && f.TargetType.Text == "Long"
							}) {
							t.Fatalf("wrong branch %d binding: %+v", i, a)
						}
					}

					programs, entry, err := prepareCallableModule(r.ir, "Score")
					if err != nil {
						t.Fatal(err)
					}
					locations, err := procedureLocations(r.ir, &p)
					if err != nil {
						t.Fatal(err)
					}
					program := programs[entry]
					location, found := locations[local]
					if !found || len(program.Slots) != 3 || len(program.Parameters) != 1 ||
						location == program.Parameters[0] || location == program.Result ||
						program.Slots[location].Kind != vm.ValueKindString || len(program.Code) != 2 ||
						program.Code[0].Op != vm.AssignString || program.Code[0].Location != location || program.Code[0].Span != init {
						t.Fatalf("wrong initialization or selector slot: %+v", program)
					}
					calls := 0
					for _, instruction := range program.Code[0].Value {
						if instruction.Op == vm.CallIntrinsic {
							calls++
							if instruction.Span != issue72Span(t, s, "Trim$(row)", strings.Index(tc.text, "Trim$(row)")) {
								t.Fatalf("wrong initializer call: %+v", instruction)
							}
						}
					}
					if calls != 1 {
						t.Fatalf("expected one initializer call, got %d", calls)
					}
					op := program.Code[1]
					if op.Op != vm.If || op.Span != whole || len(op.Condition) != 3 ||
						len(op.Then) != 1 || len(op.Else) != 1 ||
						op.Then[0].Op != vm.AssignLong || op.Then[0].Span != yes || op.Then[0].Location != program.Result ||
						op.Else[0].Op != vm.AssignLong || op.Else[0].Span != no || op.Else[0].Location != program.Result {
						t.Fatalf("wrong If bytecode or branch boundaries: %+v", op)
					}
					load, push, compare := op.Condition[0], op.Condition[1], op.Condition[2]
					if load.Op != vm.LoadString || load.Type != "String" || load.Location != location || load.Span != selector ||
						push.Op != vm.PushString || push.Type != "String" || push.Span != literal ||
						!slices.Equal(push.String, utf16.Encode([]rune(tc.value))) ||
						compare.Op != vm.CompareString || compare.Operator != "=" || compare.Span != comparison {
						t.Fatalf("want exactly load, literal push, equality at original sites: %+v", op.Condition)
					}
				})
			}
			issue72Long(t, tc.text, tc.value, 3)
			issue72Long(t, tc.text, tc.miss, 7)
		})
	}
}

func issue72RequireInit(t *testing.T, r Result, init source.Span, local boundID) {
	t.Helper()
	if !slices.ContainsFunc(r.ValueAssignments, func(a ValueAssignment) bool {
		return a.Span == init && a.Declaration.Span == local.declaration && a.Target.Text == "mark" &&
			a.SourceType == "String" && a.TargetType.Text == "String" && !a.FunctionResult
	}) {
		t.Fatalf("missing checked Trim$ assignment at %v: %+v", init, r.ValueAssignments)
	}
}

func TestIssue72ExplicitIfComparisonOrigin(t *testing.T) {
	text := testfixture.ReplaceOnce(t, issue72Fixture(t), issue72Select, issue72If)
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		programs, entry, err := prepareCallableModule(r.ir, "Score")
		if err != nil {
			t.Fatal(err)
		}
		code := programs[entry].Code
		if len(code) != 2 || code[1].Op != vm.If || len(code[1].Condition) != 3 {
			t.Fatalf("unexpected explicit If program: %+v", code)
		}
		compare := code[1].Condition[2]
		start := strings.Index(text, "If mark =") + len("If mark ")
		equal := issue72Span(t, r.ir.source, "=", start)
		if compare.Op != vm.CompareString || compare.Operator != "=" || compare.Span != equal {
			t.Fatalf("explicit equality lost its original token: %+v", compare)
		}
	}
}

func TestIssue72SingleStringCaseOverflow(t *testing.T) {
	fixture := issue72Fixture(t)
	fixture = testfixture.ReplaceOnce(t, fixture, "ByVal row As String)", "ByVal row As String, ByVal n As Long)")
	for _, form := range []struct {
		name, text string
		plus       int
	}{
		{"if", testfixture.ReplaceOnce(t, fixture, issue72Select, issue72If), 165},
		{"select", fixture, 177},
	} {
		t.Run(form.name, func(t *testing.T) {
			for _, tc := range []struct {
				match, miss, old string
				want             int32
			}{
				{"X", "A", "Score = 7", 3},
				{"A", "X", "Score = 3", 7},
			} {
				text := testfixture.ReplaceOnce(t, form.text, tc.old, "Score = n + 1")
				start := strings.Index(text, "Score = n + 1") + len("Score = n ")
				if tc.match == "X" && start != form.plus {
					t.Fatalf("fixed overflow origin is %d; want %d", start, form.plus)
				}
				issue72Long(t, text, tc.miss, tc.want, 2147483647)
				issue72Long(t, text, tc.match, 7, 6)
				if tc.match == "A" {
					issue72Long(t, text, tc.match, 6, 5)
				}
				for _, mode := range issue72Modes {
					got, err := ExecuteFunction(t.Context(), issue72Input(text), "Score", issue72Args(tc.match, 2147483647), issue72Budget, mode.mode)
					failure := issue70Failure(t, got, err, vm.ErrorClassGuestRuntime, ExecutionOverflow, 6)
					issue70Site(t, failure.Span, text, "+", start)
				}
			}
		})
	}
}

func TestIssue72SingleStringCaseUnboundBranch(t *testing.T) {
	fixture := issue72Fixture(t)
	for _, branch := range []string{"Score = 3", "Score = 7"} {
		t.Run(branch, func(t *testing.T) {
			const bad = "Score = unknownValue"
			text := testfixture.ReplaceOnce(t, fixture, branch, bad)
			for _, mode := range issue72Modes {
				r := issue72Checked(t, mode.check, text)
				s := r.ir.source
				init := issue72Span(t, s, issue72Init, 86)
				decl := issue72Span(t, s, "mark", strings.Index(text, "Dim mark")+len("Dim "))
				issue72RequireInit(t, r, init, boundID{decl, boundLocalRole})
				start := strings.Index(text, bad)
				badSite := issue72Span(t, s, bad, start)
				good := "Score = 3"
				if branch == good {
					good = "Score = 7"
				}
				goodSite := issue72Span(t, s, good, strings.Index(text, good))
				if slices.ContainsFunc(r.ValueAssignments, func(a ValueAssignment) bool { return a.Span == badSite }) ||
					!slices.ContainsFunc(r.ValueAssignments, func(a ValueAssignment) bool {
						return a.Span == goodSite && a.FunctionResult && a.SourceType == "Integer" && a.TargetType.Text == "Long"
					}) {
					t.Fatalf("wrong static facts for %q: %+v", branch, r.ValueAssignments)
				}
				if !slices.Contains(r.ir.coverage.holes, badSite) || len(r.Violations) != 0 ||
					!slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
						from, to := g.Span.Bounds()
						return g.Span.Source() == s && from >= start && to <= start+len(bad)
					}) {
					t.Fatalf("unchecked branch lost its gap or hole: gaps=%+v holes=%+v violations=%+v", r.Gaps, r.ir.coverage.holes, r.Violations)
				}
				for _, row := range []string{"A", "X"} {
					got, err := ExecuteFunction(t.Context(), issue72Input(text), "Score", issue72Args(row), issue72Budget, mode.mode)
					failure := issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
					issue70Site(t, failure.Span, text, bad, start)
				}
			}
		})
	}
}

func TestIssue72SingleStringCaseBoundaries(t *testing.T) {
	fixture := issue72Fixture(t)
	control := testfixture.ReplaceOnce(t, fixture, issue72Select, issue72If)
	for _, form := range []struct{ name, text string }{{"if", control}, {"select", fixture}} {
		for _, directive := range []string{"Option Compare Binary", "Option Compare Text"} {
			t.Run(form.name+"/"+directive, func(t *testing.T) {
				text := testfixture.ReplaceOnce(t, form.text, "Option Explicit\n", "Option Explicit\n"+directive+"\n")
				for _, mode := range issue72Modes {
					r := issue72Checked(t, mode.check, text)
					site := issue72Span(t, r.ir.source, directive, 16)
					if !slices.Contains(r.ir.coverage.holes, site) || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
						return g.Code == "compile.unsupported" && g.Span == site && g.Kind == diagnostic.Incomplete && g.Reason == diagnostic.Unsupported
					}) {
						t.Fatalf("%s lost directive gap or hole: gaps=%+v holes=%+v", mode.name, r.Gaps, r.ir.coverage.holes)
					}
					if form.name == "if" {
						issue72RequireDirectiveIfFacts(t, r, site)
					}
				}
				for _, row := range []string{"A", "a"} {
					for _, mode := range issue72Modes {
						got, err := ExecuteFunction(t.Context(), issue72Input(text), "Score", issue72Args(row), issue72Budget, mode.mode)
						failure := issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
						issue70Site(t, failure.Span, text, directive, 16)
					}
				}
			})
		}
	}

	const call = "Call Touch(k)"
	byRef := testfixture.ReplaceOnce(t, fixture, "Dim mark As String", "Dim k As Long\nDim mark As String") +
		"Private Sub Touch(ByRef v As Long)\nv = 8\nEnd Sub\n"
	t.Run("parent-byref-call", func(t *testing.T) {
		text := testfixture.ReplaceOnce(t, byRef, issue72Select, call+"\nScore = k")
		issue72Long(t, text, "A", 8)
	})

	numericSelect := testfixture.ReplaceOnce(t, issue72Select, "Case \"A\"", "Case 1")
	numeric := testfixture.ReplaceOnce(t, fixture, "Dim mark As String\n"+issue72Init, "Dim mark As Long\nmark = 1")
	numeric = testfixture.ReplaceOnce(t, numeric, issue72Select, numericSelect)
	t.Run("numeric-if", func(t *testing.T) {
		numericIf := testfixture.ReplaceOnce(t, issue72If, "mark = \"A\"", "mark = 1")
		text := testfixture.ReplaceOnce(t, numeric, numericSelect, numericIf)
		issue72Long(t, text, "A", 3)
	})
	t.Run("string-operand-if", func(t *testing.T) {
		text := testfixture.ReplaceOnce(t, control, "If mark = \"A\" Then", "If mark = mark Then")
		issue72Long(t, text, "X", 3)
	})

	for _, tc := range []struct{ name, old, replacement string }{
		{"case-list", "Case \"A\"", "Case \"A\", \"L\""},
		{"multiple-case", "Case Else", "Case \"L\"\nScore = 5\nCase Else"},
		{"nonliteral-case", "Case \"A\"", "Case mark"},
		{"range", "Case \"A\"", "Case \"A\" To \"Z\""},
		{"relational", "Case \"A\"", "Case Is = \"A\""},
		{"explicit-equality", "Case \"A\"", "Case = \"A\""},
		{"missing-else", "Case Else\nScore = 7\n", ""},
		{"duplicate-else", "Case Else", "Case Else\nScore = 5\nCase Else"},
		{"else-first", "Case \"A\"\nScore = 3\nCase Else\nScore = 7", "Case Else\nScore = 7\nCase \"A\"\nScore = 3"},
		{"empty-case-body", "Score = 3\n", ""},
		{"empty-else-body", "Score = 7\n", ""},
		{"nested-select", issue72Select, "If mark = \"A\" Then\n" + issue72Select + "\nEnd If"},
		{"nested-if", "Score = 3", "If mark = \"A\" Then\nScore = 3\nEnd If"},
		{"label-and-goto", "End Select", "End Select\nGoTo Tail\nTail:"},
		{"branch-exit", "Score = 3", "Score = 3\nExit Function"},
		{"branch-call", "Score = 3", "Call Touch()\nScore = 3"},
		{"byref-call-case", "Score = 3", call + "\nScore = 3"},
		{"byref-call-else", "Score = 7", call + "\nScore = 7"},
		{"direct-value-call", "Score = 3", "Score = Len(row)"},
		{"qualified-selector", "Select Case mark", "Select Case SingleCase.mark"},
		{"parenthesized-selector", "Select Case mark", "Select Case (mark)"},
		{"call-selector", "Select Case mark", "Select Case Trim$(row)"},
		{"parameter-selector", "Select Case mark", "Select Case row"},
		{"undeclared-selector", "Select Case mark", "Select Case missingMark"},
		{"dynamic-array-selector", "Dim mark As String\n" + issue72Init, "Dim mark() As String"},
		{"fixed-length-selector", "Dim mark As String\n" + issue72Init, "Dim mark As String * 1"},
		{"non-string-selector", "", ""},
		{"late-selector", "Dim mark As String\n" + issue72Init + "\n" + issue72Select, issue72Select + "\nDim mark As String\n" + issue72Init},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := fixture
			switch tc.name {
			case "byref-call-case", "byref-call-else":
				text = byRef
			case "non-string-selector":
				text = numeric
			}
			if tc.old != "" {
				text = testfixture.ReplaceOnce(t, text, tc.old, tc.replacement)
			}
			if tc.name == "branch-call" {
				text += "Private Sub Touch()\nEnd Sub\n"
			}
			for _, mode := range issue72Modes {
				switch tc.name {
				case "case-list", "multiple-case", "nonliteral-case", "empty-else-body", "branch-exit",
					"branch-call", "byref-call-case", "byref-call-else", "direct-value-call", "non-string-selector":
					r := issue72Checked(t, mode.check, text)
					issue72RequireRejectedSelect(t, r, issue72SelectSpan(t, r.ir.source))
				case "parameter-selector", "undeclared-selector", "dynamic-array-selector", "late-selector":
					r := issue72Checked(t, mode.check, text)
					site := issue72SelectSpan(t, r.ir.source)
					issue72RequireSelectReachesBinding(t, r.ir.source, site)
					issue72RequireRejectedSelect(t, r, site)
				}
			}
			for _, row := range []string{"A", "X"} {
				for _, mode := range issue72Modes {
					got, err := ExecuteFunction(t.Context(), issue72Input(text), "Score", issue72Args(row), issue72Budget, mode.mode)
					issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
				}
			}
		})
	}

	t.Run("later-duplicate-is-invalid", func(t *testing.T) {
		text := testfixture.ReplaceOnce(t, fixture, "End Select", "End Select\nDim MARK As String")
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, text)
			if len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-local" {
				t.Fatalf("lost duplicate-local proof: %+v", r.Violations)
			}
			issue70Site(t, r.Violations[0].Span, text, "MARK", strings.Index(text, "Dim MARK")+len("Dim "))
			issue70Site(t, r.Violations[0].Previous, text, "mark", strings.Index(text, "Dim mark")+len("Dim "))
			issue72RequireNoSelectorFact(t, r, issue72SelectSpan(t, r.ir.source))
			got, err := ExecuteFunction(t.Context(), issue72Input(text), "Score", issue72Args("A"), issue72Budget, mode.mode)
			issue70Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput, 0)
		}
	})
}

func issue72RequireDirectiveIfFacts(t *testing.T, r Result, directive source.Span) {
	t.Helper()
	s := r.ir.source
	text := s.Text()
	if len(r.Gaps) != 1 || !slices.Equal(r.ir.coverage.holes, []source.Span{directive}) || len(r.Violations) != 0 {
		t.Fatalf("If has gaps or holes beyond the directive: gaps=%+v holes=%+v violations=%+v", r.Gaps, r.ir.coverage.holes, r.Violations)
	}
	init := issue72Span(t, s, issue72Init, strings.Index(text, issue72Init))
	decl := issue72Span(t, s, "mark", strings.Index(text, "Dim mark")+len("Dim "))
	issue72RequireInit(t, r, init, boundID{decl, boundLocalRole})
	whole := issue72Span(t, s, issue72If, strings.Index(text, issue72If))
	if !slices.ContainsFunc(r.conditions, func(c checkedCondition) bool {
		return c.span == whole && c.value.typ == "Boolean" && c.conversion != nil &&
			*c.conversion == (letConversion{"Boolean", "Boolean"})
	}) {
		t.Fatalf("directive erased checked If condition: %+v", r.conditions)
	}
	for _, assignment := range []string{"Score = 3", "Score = 7"} {
		site := issue72Span(t, s, assignment, strings.Index(text, assignment))
		if !slices.ContainsFunc(r.ValueAssignments, func(a ValueAssignment) bool {
			return a.Span == site && a.FunctionResult && a.SourceType == "Integer" && a.TargetType.Text == "Long"
		}) {
			t.Fatalf("directive erased checked If assignment %q: %+v", assignment, r.ValueAssignments)
		}
	}
}

func issue72SelectSpan(t *testing.T, s source.Snapshot) source.Span {
	t.Helper()
	text := s.Text()
	start, end := strings.Index(text, "Select Case "), strings.Index(text, "End Select")
	if start < 0 || end < start {
		t.Fatal("fixture lacks a complete Select region")
	}
	return issue72Span(t, s, text[start:end+len("End Select")], start)
}

func issue72Within(outer, inner source.Span) bool {
	start, end := outer.Bounds()
	from, to := inner.Bounds()
	return inner.HasLocation() && inner.Source() == outer.Source() && start <= from && to <= end
}

func issue72RequireSelectReachesBinding(t *testing.T, s source.Snapshot, site source.Span) {
	t.Helper()
	module, err := parseSource(s)
	if err != nil || len(module.Recovery) != 0 || !module.TokenInventoryComplete ||
		len(module.Items) != 2 || module.Items[1].Kind != syntax.Function {
		t.Fatalf("selector must reach binding after closed parsing: %+v, %v", module, err)
	}
	regions := 0
	for _, item := range module.Items[1].Body {
		if item.Span == site && !syntax.UnverifiedScope(item) {
			regions++
		} else if issue72Within(site, item.Span) {
			t.Fatalf("Select was rejected during normalization or leaked a child: %+v", item)
		}
	}
	if regions != 1 {
		t.Fatalf("missing closed Select region in parent: %+v", module.Items[1].Body)
	}
}

func issue72RequireNoSelectorFact(t *testing.T, r Result, site source.Span) {
	t.Helper()
	if slices.ContainsFunc(r.conditions, func(c checkedCondition) bool {
		return issue72Within(site, c.span) && (c.value.typ == "Boolean" || c.conversion != nil)
	}) {
		t.Fatalf("rejected selector acquired a checked condition: %+v", r.conditions)
	}
	if len(r.ir.procedures) == 0 {
		t.Fatal("missing bound parent procedure")
	}
	for _, op := range r.ir.procedures[0].operations {
		if issue72Within(site, op.span) && (op.span != site || op.assignment != nil || op.call != nil ||
			op.branch != nil && (op.branch.conversion != nil || op.branch.condition.typ == "Boolean" || op.branch.condition.binary != nil)) {
			t.Fatalf("rejected selector acquired a bound condition or leaked a child: %+v", op)
		}
	}
}

func issue72RequireRejectedSelect(t *testing.T, r Result, site source.Span) {
	t.Helper()
	if len(r.Violations) != 0 || !slices.ContainsFunc(r.ir.coverage.holes, func(hole source.Span) bool {
		return issue72Within(site, hole)
	}) || !slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
		return g.Kind == diagnostic.Incomplete && issue72Within(site, g.Span)
	}) {
		t.Fatalf("Select region lacks its own gap or hole: gaps=%+v holes=%+v violations=%+v", r.Gaps, r.ir.coverage.holes, r.Violations)
	}
	issue72RequireNoSelectorFact(t, r, site)
}

func TestIssue72SingleStringCaseBranchOrderAndOuterExit(t *testing.T) {
	text := issue72Fixture(t)
	text = testfixture.ReplaceOnce(t, text, "ByVal row As String)", "ByVal row As String, ByVal n As Long)")
	text = testfixture.ReplaceOnce(t, text, "Score = 3", "n = n + 1\nScore = n + 2")
	text = testfixture.ReplaceOnce(t, text, "Score = 7", "n = n * 3\nScore = n - 2")
	text = testfixture.ReplaceOnce(t, text, "End Select", "End Select\nExit Function\nScore = 99")
	issue72Long(t, text, "A", 7, 4)
	issue72Long(t, text, "X", 10, 4)
	fallthroughBody := testfixture.ReplaceOnce(t, text, "Exit Function\n", "")
	issue72Long(t, fallthroughBody, "A", 99, 4)
	issue72Long(t, fallthroughBody, "X", 99, 4)
}

func TestIssue72SingleStringCaseProfilesAndPreCancel(t *testing.T) {
	text := issue72Fixture(t)
	project := profileProject(t, text, true)
	control := testfixture.ReplaceOnce(t, text, issue72Select, issue72If)
	for _, p := range []*Project{profileProject(t, control, true), project} {
		result, err := CheckProject(p)
		if err != nil || len(result.Gaps) == 0 || len(result.Violations) != 0 || len(result.Modules) != 1 ||
			result.Modules[0].Result.ir == nil || !result.Modules[0].Result.ir.coverage.complete() {
			t.Fatalf("expected module-local coverage and independent project gaps: %+v, %v", result, err)
		}
		for _, want := range []struct {
			code   diagnostic.Code
			reason diagnostic.Reason
		}{
			{"compile.project-checks-unverified", diagnostic.Unsupported},
			{"compile.references-unverified", diagnostic.Unverified},
		} {
			if !slices.ContainsFunc(result.Gaps, func(g diagnostic.Diagnostic) bool {
				return g.Code == want.code && g.Kind == diagnostic.Incomplete && g.Reason == want.reason && !g.Span.HasLocation()
			}) {
				t.Fatalf("missing unlocated project gap %s: %+v", want.code, result.Gaps)
			}
		}
	}
	for _, inspect := range []func(*Project) (StaticProfileInspection, error){CheckStaticProfile, CheckLongFunctionFeaturesProfile} {
		control, err := inspect(profileProject(t, profileSumTo, true))
		if err != nil || control.Verdict() != "valid" {
			t.Fatalf("Long profile control: %+v, %v", control, err)
		}
		profile, err := inspect(project)
		if err != nil || profile.Verdict() != "indeterminate" || profile.Result.ir == nil ||
			!profile.Result.ir.coverage.complete() ||
			!slices.ContainsFunc(profile.Gaps, func(g diagnostic.Diagnostic) bool { return g.Code == "compile.profile.long-function-shape" }) {
			t.Fatalf("expected independent Long profile shape gate: %+v, %v", profile, err)
		}
		site := issue72SelectSpan(t, profile.Result.ir.source)
		if !slices.ContainsFunc(profile.Gaps, func(g diagnostic.Diagnostic) bool {
			return g.Code == "compile.profile.long-function-shape" && g.Span == site
		}) || !slices.ContainsFunc(profile.Checks, func(c ProfileCheck) bool {
			return c.ID == "closed-name-resolution" && !c.Complete
		}) {
			t.Fatalf("profile lost the Select shape site or pending name resolution: %+v", profile)
		}
		if lowering, runtime := LongFunctionExecutionSupport(profile); lowering != "not_assessed" || runtime != "not_assessed" {
			t.Fatalf("profile execution support = %s, %s", lowering, runtime)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, mode := range issue72Modes {
		got, err := ExecuteFunction(ctx, issue72Input(text), "Score", issue72Args("A"), issue72Budget, mode.mode)
		failure := issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
		if failure.Span.HasLocation() || !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-cancellation acquired a site or lost its cause: %v", err)
		}
	}
}
