package compile

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

const closedBody = "Option Explicit\nPublic Sub Probe()\n    Dim x As Long\n    x = 1\nEnd Sub\n"

func TestBodyExistingSeventeenFixtures(t *testing.T) {
	// Closed-world fixture labels encode independent hypothetical assumptions,
	// not acquired metadata. This internal entry receives unknown references.
	cases := []struct{ name, verdict string }{
		{"long-one", "valid"}, {"literal-0", "valid"}, {"literal-32767", "valid"}, {"literal-32768", "indeterminate"},
		{"latin-case", "valid"}, {"duplicate-local", "invalid"}, {"duplicate-explicit", "invalid"}, {"duplicate-sub", "invalid"},
		{"separate-procedures", "indeterminate"}, {"undeclared-closed", "indeterminate"}, {"undeclared-open", "indeterminate"},
		{"implicit-mode", "indeterminate"}, {"unsupported-const", "indeterminate"}, {"recovery-rhs", "invalid"},
		{"external-open", "indeterminate"}, {"external-closed", "indeterminate"}, {"duplicate-with-gap", "invalid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, p := inspectBody(t, "Demo", ModuleInput{"Main", bodyFixture(t, c.name), true})
			if r.Body.Verdict() != c.verdict || r.Verdict() != c.verdict || p.referenceNamesKnown || len(r.Project.Gaps) != 2 {
				t.Fatalf("fixture expectation %s, got %+v", c.verdict, r.Body)
			}
			if c.verdict != "valid" && len(r.Body.Gaps) == 0 {
				t.Fatal("pending/invalid fixture lost incomplete checks")
			}
		})
	}
}

func inspectBody(t *testing.T, name string, modules ...ModuleInput) (BodyInspection, *Project) {
	t.Helper()
	p, err := NewProject(name, modules)
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckStandardModuleBody(p)
	if err != nil {
		t.Fatal(err)
	}
	return r, p
}

func bodyFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../conformance/fixtures/compile-single-module/sources/" + name + ".bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// C01..C11 expectations precede implementation in the design note; no result
// here is an observed Microsoft result or a saved comparison acceptance.
func TestBodyContractCases(t *testing.T) {
	unknownCondition := "Option Explicit\n#If Flag Then\nPublic Sub Probe()\nDim x As Long\nx = 1\nEnd Sub\n#Else\nPublic Sub Probe()\nDim x As Long\nDim X As Long\nEnd Sub\n#End If\n"
	outsideDuplicate := "Option Explicit\nPublic Sub Probe()\nDim x As Long\nDim X As Long\nEnd Sub\n#If Flag Then\nSub Other()\nEnd Sub\n#End If\n"
	tests := []struct {
		id              string
		modules         []ModuleInput
		body, aggregate string
		violation       diagnostic.Code
	}{
		{"C01", []ModuleInput{{"Main", bodyFixture(t, "long-one"), true}}, "valid", "valid", ""},
		{"C02", []ModuleInput{{"Main", closedBody, false}}, "indeterminate", "indeterminate", ""},
		{"C03", []ModuleInput{{"First", closedBody, true}, {"Second", closedBody, true}}, "indeterminate", "indeterminate", ""},
		{"C04", []ModuleInput{{"First", closedBody, true}, {"FIRST", closedBody, true}}, "indeterminate", "invalid", "compile.duplicate-module"},
		{"C05", []ModuleInput{{"Main", bodyFixture(t, "undeclared-open"), true}}, "indeterminate", "indeterminate", ""},
		{"C06", []ModuleInput{{"Main", bodyFixture(t, "duplicate-with-gap"), true}}, "invalid", "invalid", "compile.duplicate-local"},
		{"C07", []ModuleInput{{"Caller", "Option Explicit\nSub Probe()\nCall Provider.Work(1)\nEnd Sub\n", true}, {"Provider", "Option Explicit\nPublic Sub Work(ByVal amount As Long)\nEnd Sub\n", true}}, "indeterminate", "indeterminate", ""},
		{"C08", []ModuleInput{{"VBA", closedBody, true}}, "valid", "valid", ""},
		{"C09", []ModuleInput{{"Main", unknownCondition, true}}, "indeterminate", "indeterminate", ""},
		{"C10", []ModuleInput{{"Main", outsideDuplicate, true}}, "invalid", "invalid", "compile.duplicate-local"},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			r, p := inspectBody(t, "Demo", tt.modules...)
			if r.Body.Verdict() != tt.body || r.Verdict() != tt.aggregate {
				t.Fatalf("body=%s aggregate=%s checks=%+v gaps=%+v", r.Body.Verdict(), r.Verdict(), r.Body.Checks, r.Body.Gaps)
			}
			if len(r.Project.Gaps) != 2 || r.Project.ir.complete() || p.referenceNamesKnown || p.referenceNames != nil {
				t.Fatal("project gaps/reference knowledge changed")
			}
			if tt.violation != "" {
				vs := append(slices.Clone(r.Project.Violations), r.Body.Violations...)
				i := slices.IndexFunc(vs, func(v Violation) bool { return v.Code == tt.violation })
				if i < 0 {
					t.Fatalf("independent violation/sites lost: %+v", vs)
				}
				if tt.id == "C04" {
					// ADR-0003: explicit logical names are metadata, not source
					// tokens. The integrated project checker must not invent sites.
					if vs[i].Span.HasLocation() || vs[i].Previous.HasLocation() {
						t.Fatalf("invented logical-name positions: %+v", vs[i])
					}
				} else if !vs[i].Span.HasLocation() || !vs[i].Previous.HasLocation() {
					t.Fatalf("independent source violation/sites lost: %+v", vs[i])
				}
			}
			if tt.id == "C04" && r.Project.Modules[0].Source == r.Project.Modules[1].Source {
				t.Fatal("separate sources merged")
			}
			if tt.id == "C05" && len(r.Body.Violations) != 0 {
				t.Fatal("unknown y became invalid")
			}
			if tt.id == "C06" || tt.id == "C10" {
				if len(r.Body.Gaps) == 0 {
					t.Fatal("violation erased gaps")
				}
			}
			// Compare all existing project facts and their related positions against
			// the ordinary path on the same immutable source identities.
			ordinary, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(ordinary.Gaps, r.Project.Gaps) || !reflect.DeepEqual(ordinary.Violations, r.Project.Violations) {
				t.Fatal("ordinary project evidence changed")
			}
			for i, m := range ordinary.Modules {
				got := r.Project.Modules[i]
				if m.Source != got.Source || !reflect.DeepEqual(m.Result.Gaps, got.Result.Gaps) || !reflect.DeepEqual(m.Result.Violations, got.Result.Violations) || !reflect.DeepEqual(m.Result.Assignments, got.Result.Assignments) || !reflect.DeepEqual(m.Result.Calls, got.Result.Calls) {
					t.Fatal("ordinary module facts changed")
				}
			}
		})
	}
	t.Run("C11", func(t *testing.T) {
		text, err := os.ReadFile("../cmd/compilecheck/testdata/export-different-filename.bas")
		if err != nil {
			t.Fatal(err)
		}
		p, err := NewProjectFromStandardExports("Demo", []string{string(text)})
		if err != nil {
			t.Fatal(err)
		}
		r, err := CheckStandardModuleBody(p)
		if err != nil {
			t.Fatal(err)
		}
		if r.Verdict() != "indeterminate" || r.Body.Complete() || len(r.Body.Gaps) == 0 {
			t.Fatal("export became complete body")
		}
	})
}

func TestBodyCompletionBoundariesAndPositions(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, bom := range []string{"", "\ufeff"} {
			for _, literal := range []string{"0", "32767"} {
				for _, eof := range []bool{false, true} {
					text := strings.ReplaceAll(closedBody, "x = 1", "X = "+literal)
					text = strings.ReplaceAll(text, "\nPublic", " ' 日本語\nPublic")
					if eof {
						text = strings.TrimSuffix(text, "\n")
					}
					text = bom + strings.ReplaceAll(text, "\n", nl)
					r, p := inspectBody(t, "Demo", ModuleInput{"Main", text, true})
					if !r.Body.Complete() || r.Body.Verdict() != "valid" || r.Body.Scope != StandardModuleBodyScope || r.Body.Specification != BodySpecification {
						t.Fatalf("positive %q: %+v", text, r.Body)
					}
					wantIDs := []string{"input-context", "source-shape", "declarations", "binding-types", "assignment", "unused-dependencies"}
					for i, c := range r.Body.Checks {
						if !c.Complete || c.ID != wantIDs[i] || len(c.Locations) == 0 || len(c.Gaps) != 0 {
							t.Fatalf("incomplete obligation %+v", c)
						}
						for _, s := range c.Locations {
							if !s.HasLocation() || s.Source() != p.modules[0].source {
								t.Fatal("evidence source identity lost")
							}
						}
					}
					shape := r.Body.Shapes[0]
					cursor := 0
					for _, part := range shape.Parts {
						start, end := part.Span.Bounds()
						if start != cursor || end <= start || part.Span.Source() != p.modules[0].source {
							t.Fatalf("not a complete byte partition: %+v cursor=%d", part, cursor)
						}
						cursor = end
					}
					if cursor != len(text) || r.Project.Modules[0].Source.Text() != text {
						t.Fatal("source/layout bytes dropped")
					}
					a := r.Project.Modules[0].Result.Assignments[0]
					e := r.Body.Assignment
					wantInteger := int16(0)
					if literal == "32767" {
						wantInteger = 32767
					}
					if e == nil || e.Fact != a || e.Fact.Integer != wantInteger || e.SourceType != "Integer" || e.TargetType != "Long" || mustSpanText(t, e.BuiltinType.Span) != "Long" {
						t.Fatalf("checked Let evidence not reused: %+v", e)
					}
					start, end := a.Target.Span.Bounds()
					if start != strings.Index(text, "X =") || end != start+1 {
						t.Fatal("target offsets normalized")
					}
					if a.Declaration.Span == a.Target.Span || mustSpanText(t, a.Declaration.Span) != "x" || mustSpanText(t, a.Literal.Span) != literal {
						t.Fatal("binding relationship lost")
					}
				}
			}
		}
	}
}

func TestBodyClosedShapeContrasts(t *testing.T) {
	changes := []struct{ name, from, to string }{
		{"long-literal", "x = 1", "x = 32768"}, {"suffix", "x = 1", "x = 1&"}, {"negative", "x = 1", "x = -1"},
		{"expression", "x = 1", "x = 1 + 2"}, {"let", "x = 1", "Let x = 1"}, {"unknown-target", "x = 1", "y = 1"},
		{"unknown-type", "As Long", "As ExternalType"}, {"boolean", "As Long", "As Boolean"},
		{"colon", "Dim x As Long\n", "Dim x As Long: "}, {"adjacent", "Dim x As Long\n", "Dim x As Long "},
		{"continuation", "As Long", "As _\nLong"}, {"continued-comment", "Option Explicit", "Option Explicit ' _"},
		{"recovery", "x = 1", "x ="}, {"missing-end", "End Sub", ""}, {"extra-statement", "x = 1", "x = 1\nx = 2"},
		{"extra-decl", "Dim x As Long", "Dim x As Long\nDim other As Long"}, {"multiple-declarator", "Dim x As Long", "Dim x As Long, y As Long"},
		{"late-declaration", "Dim x As Long\n    x = 1", "x = 1\n    Dim x As Long"},
		{"no-explicit", "Option Explicit\n", ""},
		{"constant", "Dim x As Long", "Const x As Long = 1"},
		{"function", "Sub", "Function"},
		{"extra-directive", "Option Explicit", "Option Explicit\nOption Base 0"},
		{"extra-procedure", "End Sub", "End Sub\nPublic Sub Other()\nEnd Sub"},
		{"known-conditional", "Option Explicit", "Option Explicit\n#If True Then\n#End If"},
		{"argument", "Probe()", "Probe(ByVal amount As Long)"}, {"private", "Public Sub", "Private Sub"}, {"implicit-public", "Public Sub", "Sub"},
		{"unicode-space", "x = 1", "x\u00a0= 1"}, {"unicode-name", "Probe", "日本語"},
		{"late-bom", "x = 1", "\ufeffx = 1"}, {"lone-cr", "\n", "\r"},
		{"reserved", "Probe", "Call"}, {"role-collision", "Probe", "x"}, {"identity-collision", "Probe", "Main"},
		{"typed-name", "Dim x As Long", "Dim x&"}, {"array", "Dim x As Long", "Dim x(1) As Long"},
		{"header", "Option Explicit", "Attribute VB_Name = \"Main\"\nOption Explicit"},
		{"layout-control", "x = 1", "x\v= 1"},
	}
	for _, tt := range changes {
		t.Run(tt.name, func(t *testing.T) {
			text := strings.ReplaceAll(closedBody, tt.from, tt.to)
			r, _ := inspectBody(t, "Demo", ModuleInput{"Main", text, true})
			if r.Body.Complete() || r.Verdict() == "valid" || len(r.Body.Gaps) == 0 {
				t.Fatalf("outside L became complete: %q %+v", text, r.Body)
			}
			want := []diagnostic.Code(nil)
			if tt.name == "recovery" {
				want = []diagnostic.Code{"compile.syntax.missing-let-expression"}
			}
			if !slices.Equal(codes(Result{Violations: r.Body.Violations}), want) {
				t.Fatalf("unexpected violations: %+v", r.Body.Violations)
			}
		})
	}
	for _, text := range []string{"\ufeff\ufeff" + closedBody, closedBody + "!", closedBody + "#Const Flag = True\n", closedBody + "\x00", closedBody + "' trailing\r"} {
		r, _ := inspectBody(t, "Demo", ModuleInput{"Main", text, true})
		if r.Body.Complete() || r.Verdict() == "valid" {
			t.Fatalf("unconsumed suffix/prefix accepted: %q", text)
		}
	}
}

func TestBodyCompleteIRDoesNotProveSourceCoverage(t *testing.T) {
	for _, text := range []string{
		strings.Replace(closedBody, "Public Sub", "#If True Then\nPublic Sub", 1) + "#End If\n",
		closedBody + "Public Sub Other()\nEnd Sub\n",
		strings.Replace(closedBody, "Public Sub", "Private other As Long\nPublic Sub", 1),
	} {
		r, _ := inspectBody(t, "Demo", ModuleInput{"Main", text, true})
		m := r.Project.Modules[0].Result
		if !m.ir.coverage.complete() || len(m.Assignments) != 1 || len(m.Gaps) != 0 || len(m.Violations) != 0 {
			t.Fatalf("contrast requires complete old IR and one assignment: %+v", m)
		}
		if r.Body.Complete() || r.Body.Verdict() != "indeterminate" || r.Body.Checks[1].Complete || r.Body.Checks[5].Complete {
			t.Fatal("clean IR/diagnostics/operation count substituted for closed source evidence")
		}
	}
}

func TestBodyNamesAndInputEvidence(t *testing.T) {
	for _, names := range [][4]string{{"ProjectA", "ModuleA", "Work", "amount"}, {"Project_B", "Module_B", "DoWork2", "Value_2"}} {
		text := "Option Explicit\nPublic Sub " + names[2] + "()\nDim " + names[3] + " As Long\n" + strings.ToUpper(names[3]) + " = 1\nEnd Sub\n"
		r, _ := inspectBody(t, names[0], ModuleInput{names[1], text, true})
		if r.Verdict() != "valid" {
			t.Fatalf("names fixed to example: %+v", r.Body)
		}
	}
	for _, names := range [][2]string{{"", "Main"}, {"Demo", ""}, {"Main", "main"}, {"Demo", "日本語"}, {"Demo", "Sub"}} {
		r, _ := inspectBody(t, names[0], ModuleInput{names[1], closedBody, true})
		if r.Body.Complete() {
			t.Fatal("missing/unsupported identity accepted")
		}
	}
	for _, p := range []*Project{nil, {}} {
		if _, err := CheckStandardModuleBody(p); err == nil {
			t.Fatal("processing failure became a result")
		}
	}
	// A known independent project violation cannot be overwritten by body valid.
	r, _ := inspectBody(t, "Demo", ModuleInput{"Main", closedBody, true})
	r.Project.Violations = append(r.Project.Violations, Violation{Code: "test.project-independent"})
	if r.Body.Verdict() != "valid" || r.Verdict() != "invalid" {
		t.Fatal("body/project propositions overwrite each other")
	}
}

func TestBodyRetainsIntegratedProjectStructure(t *testing.T) {
	// Independent positive reference-name evidence is private input, never an
	// assumption about the actual machine or an implicit CLI reference set.
	p, err := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Provider", closedBody, true}}, []string{"pROVIDER"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckStandardModuleBody(p)
	if err != nil {
		t.Fatal(err)
	}
	if r.Body.Verdict() != "valid" || r.Verdict() != "invalid" || len(r.Project.Violations) != 1 || r.Project.Violations[0].Code != "compile.module-reference-name-conflict" || r.Project.Violations[0].Span.HasLocation() || len(r.Project.Gaps) != 2 {
		t.Fatalf("project checker bypassed or body proposition overwritten: %+v", r)
	}
}
