package compile

import (
	"slices"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

func projectChecked(t *testing.T, modules ...ModuleInput) ProjectResult {
	t.Helper()
	p, err := NewProject("ExperimentProject", modules)
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	// No all-module acceptance shortcut: 4.1 references and the lower tiers in
	// 5.6.10 have not been checked, even with no local gaps or violations.
	var gaps []diagnostic.Code
	for _, g := range r.Gaps {
		gaps = append(gaps, g.Code)
		if g.Kind != diagnostic.Incomplete || g.Span.HasLocation() {
			t.Fatalf("unlocated project gap expected: %+v", g)
		}
	}
	if !slices.Contains(gaps, "compile.project-checks-unverified") || !slices.Contains(gaps, "compile.references-unverified") {
		t.Fatalf("project checks must remain incomplete: %v", gaps)
	}
	return r
}

// MS-VBAL 4.1/4.2 define separate named modules, 5.6.10 gives each
// procedure its own namespace. Identical text is not source identity.
func TestProjectModuleOwnershipAndLocalScopes(t *testing.T) {
	text := body("Dim total As Long\nToTaL = 1\n")
	modules := []ModuleInput{{"First", text, true}, {"Second", text, true}}
	p, err := NewProject("ExperimentProject", modules)
	if err != nil {
		t.Fatal(err)
	}
	modules[0] = ModuleInput{"Replaced", "invalid", false}
	for attempt := range 2 {
		r, err := CheckProject(p)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Modules) != 2 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("attempt %d: %+v", attempt, r)
		}
		if r.Modules[0].Name != "First" || r.Modules[1].Name != "Second" || r.Modules[0].Source == r.Modules[1].Source {
			t.Fatal("input mutation or text equality merged module identity")
		}
		for i, m := range r.Modules {
			if len(m.Result.Assignments) != 1 || len(m.Result.Violations) != 0 || len(m.Result.Gaps) != 0 {
				t.Fatalf("module %d: %+v", i, m.Result)
			}
			a := m.Result.Assignments[0]
			if m.Source.Text() != text {
				t.Fatal("project does not own original source bytes")
			}
			if a.Span.Source() != m.Source || a.Target.Span.Source() != m.Source || a.Declaration.Span.Source() != m.Source || a.Literal.Span.Source() != m.Source {
				t.Fatal("binding spans are detached from owning module")
			}
			if m.Source != p.modules[i].source {
				t.Fatal("checking changed project source identity")
			}
		}
		left, right := r.Modules[0].Result.Assignments[0], r.Modules[1].Result.Assignments[0]
		ls, le := left.Declaration.Span.Bounds()
		rs, re := right.Declaration.Span.Bounds()
		if ls != rs || le != re || left.Declaration.Span == right.Declaration.Span {
			t.Fatal("equal byte offsets must still identify distinct local declarations")
		}
		// Results can be changed by the consumer without mutating the project.
		r.Modules[0].Name = "ChangedResult"
	}
}

// A positive same-scope duplicate (5.4.3.1) remains a fact even if other
// modules are locally clean, unsupported, or have missing attribute knowledge.
func TestProjectLocalViolationIsolation(t *testing.T) {
	r := projectChecked(t,
		ModuleInput{"Good", body("Dim n As Long\nn = 1\n"), true},
		ModuleInput{"Bad", body("Dim n As Long\nDim N As Long\n"), true},
		ModuleInput{"Unknown", "Option Explicit\nPublic value As Long\n", false},
	)
	if len(r.Violations) != 0 || len(r.Modules[0].Result.Assignments) != 1 || len(r.Modules[0].Result.Violations) != 0 || len(r.Modules[0].Result.Gaps) != 0 {
		t.Fatalf("module-local evidence leaked: %+v", r)
	}
	bad := r.Modules[1]
	if !slices.Equal(codes(bad.Result), []diagnostic.Code{"compile.duplicate-local"}) {
		t.Fatalf("missing local violation: %+v", bad.Result)
	}
	v := bad.Result.Violations[0]
	if v.Span.Source() != bad.Source || v.Previous.Source() != bad.Source {
		t.Fatal("duplicate sites do not belong to offending module")
	}
	if !slices.Contains(gapCodes(r.Modules[2].Result), "compile.context") {
		t.Fatal("unknown attributes were treated as empty")
	}
}

// 4.2 requires distinct module names, with 3.3.5.1 case-insensitive name
// values. A repeated procedure spelling in different modules is not that rule.
func TestProjectNameIdentity(t *testing.T) {
	for _, names := range [][2]string{{"Data", "data"}, {"Data", "Data"}, {"Data", "Other"}} {
		t.Run(names[0]+"-"+names[1], func(t *testing.T) {
			r := projectChecked(t, ModuleInput{names[0], body(""), true}, ModuleInput{names[1], body(""), true})
			want := 1
			if names[1] == "Other" {
				want = 0
			}
			if len(r.Violations) != want {
				t.Fatalf("module identity violations: %+v", r.Violations)
			}
			if want == 1 {
				v := r.Violations[0]
				if v.Code != "compile.duplicate-module" || v.Span.HasLocation() || v.Previous.HasLocation() {
					t.Fatalf("duplicate origins: %+v", v)
				}
			}
			for _, m := range r.Modules {
				if len(m.Result.Violations) != 0 {
					t.Fatal("same Sub in another module is not a module-local duplicate")
				}
			}
		})
	}
	// Foreign names need a separate comparison policy; never use an assumed
	// Unicode fold to manufacture a VBA-invalid verdict.
	r := projectChecked(t, ModuleInput{"日本語", body(""), true}, ModuleInput{"日本語", body(""), true})
	if len(r.Violations) != 0 || len(r.Modules[0].Result.Gaps) == 0 {
		t.Fatal("unsupported name identity must remain unverified")
	}
}

// Under 5.6.10 an assignment name may resolve in another procedural module.
// Module-level Public declarations are outside the current local-only slice;
// their presence, absence, or ambiguity cannot prove binding or nonexistence.
func TestProjectUnboundNamesStayPending(t *testing.T) {
	for _, provider := range []string{
		"Option Explicit\nPublic sharedValue As Long\n",
		body("Dim sharedValue As Long\nsharedValue = 1\n"),
		"Option Explicit\nPublic Sub sharedValue()\nEnd Sub\n",
	} {
		r := projectChecked(t,
			ModuleInput{"Consumer", body("sharedValue = 1\n"), true},
			ModuleInput{"Provider", provider, true},
			ModuleInput{"Another", provider, true},
		)
		consumer := r.Modules[0].Result
		if len(r.Violations) != 0 || len(consumer.Assignments) != 0 || len(consumer.Violations) != 0 || !slices.Contains(gapCodes(consumer), "compile.name-lookup-unverified") {
			t.Fatalf("unresolved lower tier became a conclusion: %+v", r)
		}
	}
}

func TestProjectInputFailures(t *testing.T) {
	if _, err := NewProject("P", nil); err == nil {
		t.Fatal("empty project accepted")
	}
	if _, err := NewProject("P", []ModuleInput{{"M", "\xff", true}}); err == nil {
		t.Fatal("invalid UTF-8 accepted")
	}
	for _, p := range []*Project{nil, {}} {
		if _, err := CheckProject(p); err == nil {
			t.Fatal("missing project accepted")
		}
	}
}
