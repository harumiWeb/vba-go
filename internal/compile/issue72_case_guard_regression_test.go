package compile

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/testfixture"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func issue72GuardBranch(t *testing.T, m *boundModule) *boundIf {
	t.Helper()
	i := slices.IndexFunc(m.procedures[0].operations, func(op boundOperation) bool { return op.branch != nil })
	if i < 0 {
		t.Fatal("missing Select branch")
	}
	return m.procedures[0].operations[i].branch
}

func issue72GuardRejectAt(t *testing.T, m *boundModule, site source.Span) {
	t.Helper()
	_, _, err := prepareCallableModule(m, "Score")
	failure, ok := errors.AsType[*ExecutionError](err)
	if !ok || failure.Code != ExecutionUnsupported || failure.Span != site {
		t.Fatalf("prepare = %v, want unsupported at %v", err, site)
	}
}

func TestIssue72CaseGuardRegressionModuleLongEvidence(t *testing.T) {
	const name = "sharedValue"
	const moduleDecl = "Private " + name + " As Long"
	const localDecl = "Dim " + name + " As Long"
	fixture := testfixture.ReplaceOnce(t, issue72Fixture(t), "Public Function", moduleDecl+"\nPublic Function")
	for _, shape := range []struct {
		rhs  string
		want int32
	}{{name, 5}, {name + " + 1", 6}} {
		stmt := "Score = " + shape.rhs
		module := testfixture.ReplaceOnce(t, fixture, "Score = 7", stmt)
		local := testfixture.ReplaceOnce(t, module, issue72Init, localDecl+"\n"+name+" = 5\n"+issue72Init)
		for _, tc := range []struct {
			text, decl string
			role       boundRole
		}{{module, "Private ", boundModuleVariableRole}, {local, "Dim ", boundLocalRole}} {
			for _, mode := range issue72Modes {
				t.Run(tc.decl+shape.rhs+"/"+mode.name, func(t *testing.T) {
					r := issue72Checked(t, mode.check, tc.text)
					m := r.ir
					if !m.coverage.complete() {
						t.Fatalf("static coverage changed: %+v", m.coverage)
					}
					site := issue72Span(t, m.source, stmt, strings.Index(tc.text, stmt))
					start := strings.Index(tc.text, tc.decl+name) + len(tc.decl)
					decl := syntax.Atom{Text: name, Span: issue72Span(t, m.source, name, start)}
					typ := syntax.Atom{Text: "Long", Span: issue72Span(t, m.source, "Long", start+len(name+" As "))}
					id := boundID{decl.Span, tc.role}
					symbol := m.symbols[id]
					owner := boundID{}
					kind := syntax.ModuleVariable
					if tc.role == boundLocalRole {
						owner, kind = m.procedures[0].id, syntax.Local
					}
					if symbol.id != id || symbol.owner != owner || symbol.kind != kind || symbol.name != decl || symbol.typ != typ {
						t.Fatalf("wrong scalar declaration evidence: %+v", symbol)
					}
					i := slices.IndexFunc(r.ValueAssignments, func(f ValueAssignment) bool { return f.Span == site })
					if i < 0 {
						t.Fatalf("missing checked fact for %q", stmt)
					}
					f := &r.ValueAssignments[i]
					if !f.FunctionResult || f.SourceType != "Long" {
						t.Fatalf("wrong checked fact for %q: %+v", stmt, f)
					}
					b := issue72GuardBranch(t, m)
					if len(b.then) != 1 || b.then[0].assignment == nil || len(b.otherwise) != 1 ||
						b.otherwise[0].span != site || b.otherwise[0].assignment == nil {
						t.Fatal("checked branch lost its Bound operation")
					}
					a := b.otherwise[0].assignment
					if a.association != f || a.target.id != m.procedures[0].result {
						t.Fatal("Bound assignment lost its original fact or result slot")
					}
					read := a.value
					if shape.rhs == name {
						if f.SourceDeclaration != decl || f.expression != nil {
							t.Fatal("direct read lost its declaration")
						}
					} else {
						if f.expression == nil || f.expression.left == nil || f.expression.left.declaration != decl ||
							f.expression.left.typ != "Long" || read.binary == nil || read.binary.operator.Text != "+" {
							t.Fatal("arithmetic read lost its typed operand")
						}
						read = read.binary.left
					}
					if read.declaration != id || read.typ != "Long" || read.site.Text != name {
						t.Fatalf("wrong Bound read: %+v", read)
					}
					if tc.role == boundLocalRole {
						got, err := ExecuteFunction(t.Context(), issue72Input(tc.text), "Score", issue72Args("X"), issue72Budget, mode.mode)
						if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: shape.want}) {
							t.Fatalf("local shadow control = %+v, %v", got, err)
						}
						return
					}
					selectSite := issue72SelectSpan(t, m.source)
					issue72GuardRejectAt(t, m, selectSite)
					start, end := selectSite.Bounds()
					for _, row := range []string{"A", "X"} {
						got, err := ExecuteFunction(t.Context(), issue72Input(tc.text), "Score", issue72Args(row), issue72Budget, mode.mode)
						failure := issue70Failure(t, got, err, vm.ErrorClassUnsupported, ExecutionUnsupported, 0)
						issue70Site(t, failure.Span, tc.text, tc.text[start:end], start)
					}
				})
			}
		}
	}
}

func TestIssue72CaseGuardRegressionBranchSpanIsolation(t *testing.T) {
	const before = "BeforePeer = n + 1"
	const after = "AfterPeer = n + 1"
	const outer = "Score = 11"
	const otherCase = "Score = 13"
	const ordinaryIf = "Score = 23"
	const damaged = "Score = 3 + 1"
	fixture := testfixture.ReplaceOnce(t, issue72Fixture(t), "Public Function",
		"Private Function BeforePeer(ByVal n As Long) As Long\n"+before+"\nEnd Function\nPublic Function")
	second := strings.NewReplacer("Case \"A\"", "Case \"B\"", "Score = 3", otherCase, "Score = 7", "Score = 17").Replace(issue72Select)
	block := strings.NewReplacer("Score = 3", ordinaryIf, "Score = 7", "Score = 27").Replace(issue72If)
	fixture = testfixture.ReplaceOnce(t, fixture, "End Select", "End Select\n"+outer+"\n"+second+"\n"+block)
	text := testfixture.ReplaceOnce(t, fixture, "Score = 3", damaged) +
		"Private Function AfterPeer(ByVal n As Long) As Long\n" + after + "\nEnd Function\n"

	for _, mode := range issue72Modes {
		for _, tc := range []struct{ name, borrowed string }{
			{"control", ""}, {"foreign-peer-before", before}, {"foreign-peer-after", after},
			{"same-procedure", outer}, {"other-case", otherCase}, {"ordinary-if", ordinaryIf},
			{"checked-cycle", ""},
		} {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				s, err := source.NewSnapshot(text)
				if err != nil {
					t.Fatal(err)
				}
				span := func(stmt string) source.Span {
					return issue72Span(t, s, stmt, strings.Index(text, stmt))
				}
				module, err := parseSource(s)
				if err != nil || len(module.Recovery) != 0 || len(module.Items) != 4 {
					t.Fatalf("invalid normalized control: %v, %v", module.Recovery, err)
				}
				r := checkWithRuntime(issue72Input(text), module, mode.mode == ExecutionCheckRuntime)
				facts := slices.Clone(r.ValueAssignments)
				proc := &module.Items[2]
				i := slices.IndexFunc(proc.Body, func(item syntax.Item) bool { return item.Kind == syntax.SingleCase })
				if len(r.Gaps) != 0 || len(r.Violations) != 0 || i < 0 || len(proc.Body[i].Body) != 1 {
					t.Fatalf("invalid checked control: %+v", r)
				}
				item := &proc.Body[i]
				original := item.Body[0].Span
				switch {
				case tc.borrowed != "":
					item.Body[0].Span = span(tc.borrowed)
				case tc.name == "checked-cycle":
					j := slices.IndexFunc(facts, func(f ValueAssignment) bool { return f.Span == original })
					if j < 0 || facts[j].expression == nil {
						t.Fatal("missing checked cycle control")
					}
					facts[j].expression.right = facts[j].expression
				}
				m := buildBoundModule(module, &r, boundSymbols(module))
				if len(m.procedures) != 3 || !slices.Equal(r.ValueAssignments, facts) {
					t.Fatal("Case assembly changed the procedure inventory or checked facts")
				}
				for _, peer := range []struct {
					proc int
					stmt string
				}{{0, before}, {1, outer}, {1, otherCase}, {1, ordinaryIf}, {1, "Score = 7"}, {2, after}} {
					site := span(peer.stmt)
					j := slices.IndexFunc(r.ValueAssignments, func(f ValueAssignment) bool { return f.Span == site })
					ops := m.procedures[peer.proc].operations
					all := slices.Clone(ops)
					for _, op := range ops {
						if op.branch != nil {
							all = append(all, op.branch.then...)
							all = append(all, op.branch.otherwise...)
						}
					}
					if j < 0 || !slices.ContainsFunc(all, func(op boundOperation) bool {
						return op.span == site && op.assignment != nil && op.assignment.association == &r.ValueAssignments[j]
					}) {
						t.Errorf("lost checked or Bound assignment for %q", peer.stmt)
					}
				}
				if tc.name == "control" {
					if !m.coverage.complete() {
						t.Fatalf("incomplete control: %+v", m.coverage)
					}
					if _, _, err := prepareCallableModule(m, "Score"); err != nil {
						t.Fatal(err)
					}
					return
				}
				want := item.Span
				if tc.name == "checked-cycle" {
					want = original
				}
				if !slices.Equal(m.coverage.holes, []source.Span{want}) {
					t.Fatalf("invalid Case added holes outside its original site: %+v", m.coverage.holes)
				}
				ops := m.procedures[1].operations
				j := slices.IndexFunc(ops, func(op boundOperation) bool { return op.span == item.Span })
				if j < 0 || ops[j].branch == nil || len(ops[j].branch.then) != 0 {
					t.Fatal("corrupt branch acquired a Bound operation")
				}
				issue72GuardRejectAt(t, m, want)
			})
		}
	}
}
