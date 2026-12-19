package compile

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// UT01..13 expectations precede implementation in the design note. These facts
// are synthetic name-specific exclusions, never Microsoft VBA observations.
func targetEvidence(p *Project, caller int, name string) targetNameEvidence {
	absent := func(id string) nameSearchFact {
		return nameSearchFact{nameAbsent, id, "synthetic UT fixture, excludes only the requested name"}
	}
	e := targetNameEvidence{
		project: p.identity, caller: p.modules[caller].source, name: name,
		origin: syntheticNameEvidence, provenance: "synthetic UT assumption, not an acquired environment",
		standardLibrary: absent("stdlib-search-v1"), directHost: absent("direct-host-search-v1"),
	}
	for i, name := range p.referenceNames {
		e.references = append(e.references, referenceNameEvidence{
			name: name, identity: "synthetic-ref-v1:" + name, priority: i + 1,
			modules: absent("modules:" + name), members: absent("members-and-global-instance:" + name),
		})
	}
	return e
}

func targetProject(t *testing.T, text string, others ...ModuleInput) *Project {
	t.Helper()
	modules := append([]ModuleInput{{"ModuleOne", text, true}}, others...)
	p, err := NewProjectWithReferenceNames("ExperimentProject", modules, []string{"VBA", "HostLib"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func targetChecked(t *testing.T, p *Project) ProjectResult {
	t.Helper()
	r, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func assertUndeclared(t *testing.T, p *Project, count int) ProjectResult {
	t.Helper()
	r := targetChecked(t, p)
	got := 0
	for _, v := range r.Modules[0].Result.Violations {
		if v.Code == "compile.undeclared-name" {
			got++
			if v.Previous.HasLocation() || v.Span.Source() != r.Modules[0].Source {
				t.Fatal("fabricated declaration or lost snapshot", v)
			}
			for _, proc := range r.ir.modules[0].procedures {
				for _, op := range proc.operations {
					if op.assignment != nil && op.assignment.target.site.Span == v.Span {
						t.Fatal("unbound target entered IR", v)
					}
				}
			}
		}
	}
	if got != count {
		t.Fatalf("undeclared=%d want=%d codes=%v gaps=%v", got, count, codes(r.Modules[0].Result), gapCodes(r.Modules[0].Result))
	}
	if len(r.Gaps) < 2 || r.ir.complete() {
		t.Fatal("synthetic name fact erased project incompleteness")
	}
	return r
}

func TestUndeclaredConceptAndPositions(t *testing.T) {
	data, err := os.ReadFile("../cmd/compilecheck/testdata/byref-concept.bas")
	if err != nil {
		t.Fatal(err)
	}
	// Build both newline variants independently of the fixture's checkout format.
	lf := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, nl := range []string{"\n", "\r\n"} {
		for _, prefix := range []string{"", "' 結果😀\n"} {
			text := strings.ReplaceAll(prefix+lf, "\n", nl)
			p := targetProject(t, text)
			open := assertUndeclared(t, p, 0).Modules[0].Result
			if !slices.Equal(codes(open), []diagnostic.Code{"compile.argument-count"}) || !slices.Contains(gapCodes(open), "compile.value-assignment-unverified") {
				t.Fatalf("UT01 changed concept: %+v", open)
			}
			p = p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "Y")})
			for range 2 {
				r := assertUndeclared(t, p, 1)
				c := r.Modules[0].Result
				if !slices.Equal(codes(c), []diagnostic.Code{"compile.argument-count", "compile.undeclared-name"}) || len(c.Gaps) != len(open.Gaps)-1 || slices.Contains(gapCodes(c), "compile.value-assignment-unverified") {
					t.Fatalf("UT02 erased independent evidence/gaps: %+v", c)
				}
				for _, g := range open.Gaps {
					if g.Code != "compile.value-assignment-unverified" && !slices.Contains(c.Gaps, g) {
						t.Fatal("UT02 lost an independent gap", g)
					}
				}
				v := c.Violations[1]
				start, end := v.Span.Bounds()
				if start != strings.Index(text, "y = x * 2") || end != start+1 || text[start:end] != "y" {
					t.Fatalf("UT12 incorrect original target position: %d %d", start, end)
				}
				assertNoTargetOperation(t, r, "y")
			}
		}
	}
	// The development command and ordinary constructor have no evidence input.
	p, err := NewProject("ExperimentProject", []ModuleInput{{"ModuleOne", string(data), true}})
	if err != nil {
		t.Fatal(err)
	}
	assertUndeclared(t, p, 0)
}

func assertNoTargetOperation(t *testing.T, r ProjectResult, name string) {
	t.Helper()
	for _, proc := range r.ir.modules[0].procedures {
		for _, op := range proc.operations {
			if op.assignment != nil && strings.EqualFold(op.assignment.target.site.Text, name) {
				t.Fatal("UT02/03 unbound assignment entered IR")
			}
		}
	}
	if len(r.ir.modules[0].coverage.holes) == 0 {
		t.Fatal("unbound assignment missing coverage hole")
	}
}

func TestUndeclaredSourceTiers(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		others     []ModuleInput
		want       int
	}{
		{"UT03-literal", body("y = 1\n"), nil, 1},
		{"UT03-arithmetic", body("Dim x As Long\ny = x * 2\n"), nil, 1},
		{"UT03-call", body("y = F(1)\n") + "Function F(ByVal a As Long) As Long\nF = a\nEnd Function\n", nil, 1},
		{"UT03-bad-rhs-call", body("y = F(1, 2)\n") + "Function F(ByVal a As Long) As Long\nF = a\nEnd Function\n", nil, 1},
		{"UT04-local", body("Dim Y As Long\ny = 1\n"), nil, 0},
		{"UT04-known-name-unknown-type", body("Dim Y As MissingType\ny = 1\n"), nil, 0},
		{"UT04-byval", "Option Explicit\nSub Main(ByVal Y As Long)\ny = 1\nEnd Sub\n", nil, 0},
		{"UT04-byref", "Option Explicit\nSub Main(Y As Long)\ny = 1\nEnd Sub\n", nil, 0},
		{"UT04-result", "Option Explicit\nFunction Y() As Long\ny = 1\nEnd Function\n", nil, 0},
		{"UT04-duplicate", body("Dim y As Long\nDim Y As Long\ny = 1\n"), nil, 0},
		{"UT05-forward", body("y = 1\nDim Y As Long\ny = 2\n"), nil, 1},
		{"UT05-other-procedure", body("y = 1\n") + "Sub Other()\nDim y As Long\nEnd Sub\n", nil, 1},
		{"UT06-module-function", body("y = 1\n") + "Function Y() As Long\nY = 1\nEnd Function\n", nil, 0},
		{"UT06-module-sub", body("y = 1\n") + "Private Sub Y()\nEnd Sub\n", nil, 0},
		{"UT06-public", body("y = 1\n"), []ModuleInput{{"Other", "Option Explicit\nSub Y()\nEnd Sub\n", true}}, 0},
		{"UT06-ambiguous", body("y = 1\n"), []ModuleInput{{"Other", "Option Explicit\nSub Y()\nEnd Sub\n", true}, {"Third", "Option Explicit\nSub y()\nEnd Sub\n", true}}, 0},
		{"UT07-private", body("y = 1\n"), []ModuleInput{{"Other", "Option Explicit\nPrivate Sub Y()\nEnd Sub\n", true}}, 1},
		{"UT08-module-variable", "Option Explicit\nDim y As Long\nSub Main()\ny = 1\nEnd Sub\n", nil, 0},
		{"UT08-module-const", "Option Explicit\nConst y As Long = 1\nSub Main()\ny = 1\nEnd Sub\n", nil, 0},
		{"UT08-local-const", body("y = 1\nConst other As Long = 1\n"), nil, 0},
		{"UT08-independent-type-gap", body("Dim x As MissingType\ny = 1\n"), nil, 1},
		{"UT08-unknown-other-module", body("y = 1\n"), []ModuleInput{{"Other", "Public y As Long\n", true}}, 0},
		{"QV08-public-other-module", body("y = 1\n"), []ModuleInput{{"Other", "Option Explicit\nPublic y As Long\n", true}}, 0},
		{"QV08-private-other-module", body("y = 1\n"), []ModuleInput{{"Other", "Option Explicit\nPrivate y As Long\n", true}}, 1},
		{"UT08-recovery", body("y = 1\nx =\n"), nil, 0},
		{"UT08-unknown-condition", body("#If FLAG Then\nDim y As Long\n#End If\ny = 1\n"), nil, 0},
		{"UT08-implicit", "Sub Main()\ny = 1\nEnd Sub\n", nil, 0},
		{"UT09-selected-present", body("#If True Then\nDim y As Long\n#Else\nDim z As Long\n#End If\ny = 1\n"), nil, 0},
		{"UT09-selected-absent", body("#If False Then\nDim y As Long\n#Else\nDim z As Long\n#End If\ny = 1\n"), nil, 1},
		{"UT09-excluded-use", body("#If False Then\ny = 1\n#Else\nDim x As Long\n#End If\n"), nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := targetProject(t, tc.text, tc.others...)
			p = p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "y")})
			r := assertUndeclared(t, p, tc.want)
			if tc.want > 0 && tc.name != "UT05-forward" {
				assertNoTargetOperation(t, r, "y")
			}
			if tc.name == "UT08-independent-type-gap" && (!slices.Contains(gapCodes(r.Modules[0].Result), "compile.unsupported-type") || !slices.Contains(gapCodes(r.Modules[0].Result), "compile.type-lookup-unverified")) {
				t.Fatal("unrelated type evidence erased")
			}
		})
	}
}

func TestUndeclaredIncompleteOrConflictingEvidence(t *testing.T) {
	mutations := map[string]func(*Project, *targetNameEvidence){
		"origin":                       func(_ *Project, e *targetNameEvidence) { e.origin = 0 },
		"provenance":                   func(_ *Project, e *targetNameEvidence) { e.provenance = " " },
		"project-identity":             func(_ *Project, e *targetNameEvidence) { e.project = new(byte) },
		"caller-snapshot":              func(p *Project, e *targetNameEvidence) { e.caller = p.modules[1].source },
		"wrong-name":                   func(_ *Project, e *targetNameEvidence) { e.name = "x" },
		"reference-missing":            func(_ *Project, e *targetNameEvidence) { e.references = e.references[:1] },
		"reference-name":               func(_ *Project, e *targetNameEvidence) { e.references[0].name = "Other" },
		"reference-identity":           func(_ *Project, e *targetNameEvidence) { e.references[0].identity = "" },
		"reference-duplicate-name":     func(_ *Project, e *targetNameEvidence) { e.references[1].name = e.references[0].name },
		"reference-duplicate-id":       func(_ *Project, e *targetNameEvidence) { e.references[1].identity = e.references[0].identity },
		"reference-duplicate-priority": func(_ *Project, e *targetNameEvidence) { e.references[1].priority = e.references[0].priority },
		"reference-priority-zero":      func(_ *Project, e *targetNameEvidence) { e.references[0].priority = 0 },
		"reference-names-unknown":      func(p *Project, _ *targetNameEvidence) { p.referenceNamesKnown = false },
		"attributes-unknown":           func(p *Project, _ *targetNameEvidence) { p.modules[0].attributesKnownEmpty = false },
		"other-attributes-unknown":     func(p *Project, _ *targetNameEvidence) { p.modules[1].attributesKnownEmpty = false },
		"module-identity-collision":    func(p *Project, _ *targetNameEvidence) { p.modules[1].name = p.modules[0].name },
		"reference-name-collision":     func(p *Project, _ *targetNameEvidence) { p.referenceNames[0] = p.modules[0].name },
	}
	for name, mutate := range mutations {
		t.Run("UT11-"+name, func(t *testing.T) {
			text := body("y = 1\n")
			p := targetProject(t, text, ModuleInput{"Other", text, true})
			e := targetEvidence(p, 0, "y")
			mutate(p, &e)
			assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{e}), 0)
		})
	}
	for tier := range 6 { // stdlib, direct host, and both tiers of each reference.
		for _, state := range []nameSearchState{nameUnknown, namePresent, nameAmbiguous, 99} {
			p := targetProject(t, body("y = 1\n"))
			e := targetEvidence(p, 0, "y")
			facts := []*nameSearchFact{&e.standardLibrary, &e.directHost, &e.references[0].modules, &e.references[0].members, &e.references[1].modules, &e.references[1].members}
			facts[tier].state = state
			assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{e}), 0)
		}
		for _, missing := range []string{"identity", "provenance"} {
			p := targetProject(t, body("y = 1\n"))
			e := targetEvidence(p, 0, "y")
			facts := []*nameSearchFact{&e.standardLibrary, &e.directHost, &e.references[0].modules, &e.references[0].members, &e.references[1].modules, &e.references[1].members}
			if missing == "identity" {
				facts[tier].identity = ""
			} else {
				facts[tier].provenance = ""
			}
			assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{e}), 0)
		}
	}
	p := targetProject(t, body("y = 1\n"))
	e := targetEvidence(p, 0, "y")
	assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{e, e}), 0)
	other := targetProject(t, body("y = 1\n"))
	assertUndeclared(t, other.withTargetNameEvidence([]targetNameEvidence{e}), 0)
	// Ownership: later mutation of the supplier's slices cannot change the input.
	input := []targetNameEvidence{e}
	owned := p.withTargetNameEvidence(input)
	input[0].name = "x"
	e.references[0].members.state = namePresent
	assertUndeclared(t, owned, 1)
}

func TestUndeclaredProjectTierAndTypeMetadata(t *testing.T) {
	for _, name := range []string{"ExperimentProject", "ModuleOne", "VBA", "HostLib"} {
		p := targetProject(t, body(name+" = 1\n"))
		assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, name)}), 0)
	}
	p := targetProject(t, body("y = 1\n"))
	// Even complete accessible type modules and empty UDT/Enum type members
	// cannot close the value namespace or the directly published environment.
	p = p.withTypeMetadata(externalTypeMetadata{references: []externalTypeReference{
		{name: "VBA", identity: "types:vba", priority: 1, modulesComplete: true, typeMembersKnownEmpty: true},
		{name: "HostLib", identity: "types:host", priority: 2, modulesComplete: true, typeMembersKnownEmpty: true},
	}})
	assertUndeclared(t, p, 0)
}

func TestUndeclaredKnownEmptyReferencesStillNeedEnvironment(t *testing.T) {
	modules := []ModuleInput{{"ModuleOne", body("y = 1\n"), true}}
	p, err := NewProjectWithReferenceNames("ExperimentProject", modules, nil)
	if err != nil {
		t.Fatal(err)
	}
	// An explicitly empty project-reference set does not eliminate directly
	// available mandatory standard-library entities or implementation host names.
	assertUndeclared(t, p, 0)
	e := targetEvidence(p, 0, "y")
	e.standardLibrary = nameSearchFact{}
	assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{e}), 0)
	e = targetEvidence(p, 0, "y")
	assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{e}), 1)
	unknown, err := NewProject("ExperimentProject", modules)
	if err != nil {
		t.Fatal(err)
	}
	// A nil reference slice in this constructor is UNKNOWN, not known empty.
	assertUndeclared(t, unknown.withTargetNameEvidence([]targetNameEvidence{targetEvidence(unknown, 0, "y")}), 0)
}
