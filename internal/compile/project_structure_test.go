package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// PS01..13 are derived before implementation in
// docs/design/m1-project-structure-expectations.md, not from engine acceptance.
func TestProjectStructureKnownFacts(t *testing.T) {
	for _, tc := range []struct {
		id, project, module string
		known               bool
		references          []string
		want                []diagnostic.Code
	}{
		{"PS01-C01", "Demo", "Main", false, nil, nil},
		{"PS02-31", "Demo", strings.Repeat("A", 31), false, nil, nil},
		{"PS02-32", "Demo", strings.Repeat("A", 32), false, nil, []diagnostic.Code{"compile.module-name-length"}},
		{"PS02-255", "Demo", strings.Repeat("A", 255), false, nil, []diagnostic.Code{"compile.module-name-length"}},
		{"PS03", "Demo", "dEMO", false, nil, []diagnostic.Code{"compile.module-project-name-conflict"}},
		{"PS04", "Demo", "Provider", true, []string{"pROVIDER"}, []diagnostic.Code{"compile.module-reference-name-conflict"}},
		{"PS04-unknown-other-name", "Demo", "Provider", true, []string{"日本語", "pROVIDER"}, []diagnostic.Code{"compile.module-reference-name-conflict"}},
		{"PS05-unknown", "Demo", "Provider", false, nil, nil},
		{"PS05-empty", "Demo", "Provider", true, nil, nil},
		{"PS05-other", "Demo", "Provider", true, []string{"Other"}, nil},
		{"PS07", "Demo", "Main", true, []string{"Lib", "日本語", "lIB"}, []diagnostic.Code{"compile.duplicate-reference-name"}},
		{"PS07-implementation-dependent", "Demo", "Main", true, []string{"dEMO"}, nil},
		{"PS08-C08", "Demo", "VBA", false, nil, nil},
		{"PS08-library-identity-unknown", "VBA", "Main", false, nil, nil},
		{"PS08-own-project", "VBA", "vBa", false, nil, []diagnostic.Code{"compile.module-project-name-conflict"}},
		{"PS08-known-reference", "Demo", "vBa", true, []string{"VBA"}, []diagnostic.Code{"compile.module-reference-name-conflict"}},
		{"PS13-empty", "Demo", "", false, nil, nil},
		{"PS13-foreign", "日本語", "日本語", true, []string{"日本語", "日本語"}, nil},
		{"OL01-256", "Demo", strings.Repeat("A", 256), false, nil, []diagnostic.Code{"compile.module-name-length"}},
		{"OL01-1024", "Demo", "A" + strings.Repeat("b9_", 341), false, nil, []diagnostic.Code{"compile.module-name-length"}},
		{"OL03-foreign", "Demo", strings.Repeat("日", 256), false, nil, nil},
		{"OL03-mixed", "Demo", strings.Repeat("A", 256) + "日", false, nil, nil},
		{"OL03-leading-digit", "Demo", "1" + strings.Repeat("A", 256), false, nil, nil},
		{"OL03-punctuation", "Demo", strings.Repeat("A", 256) + "-", false, nil, nil},
		{"OL05-project-only", strings.Repeat("A", 256), "Main", false, nil, nil},
		{"OL05-no-comparison", strings.Repeat("A", 256), strings.Repeat("A", 256), true, []string{strings.Repeat("A", 256), strings.Repeat("A", 256)}, []diagnostic.Code{"compile.module-name-length"}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			modules := []ModuleInput{{tc.module, body("Dim x As Long\nx = 1\n"), true}}
			var p *Project
			var err error
			if tc.known {
				p, err = NewProjectWithReferenceNames(tc.project, modules, tc.references)
			} else {
				p, err = NewProject(tc.project, modules)
			}
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				r, err := CheckProject(p)
				if err != nil {
					t.Fatal(err)
				}
				var got []diagnostic.Code
				for _, v := range r.Violations {
					got = append(got, v.Code)
					if v.Span.HasLocation() || v.Previous.HasLocation() {
						t.Fatalf("metadata is not source evidence: %+v", v)
					}
				}
				if !slices.Equal(got, tc.want) || len(r.Gaps) != 2 || r.ir.complete() || !slices.Equal(r.ir.coverage.violations, r.Violations) || !slices.Equal(r.ir.coverage.gaps, r.Gaps) {
					t.Fatalf("codes=%v want=%v project gaps=%v IR complete=%t", got, tc.want, r.Gaps, r.ir.complete())
				}
			}
		})
	}
}

func TestProjectStructureExportOrigins(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		for _, bom := range []string{"", "\ufeff"} {
			for _, tc := range []struct {
				name, project string
				want          diagnostic.Code
			}{
				{strings.Repeat("A", 32), "Demo", "compile.module-name-length"},
				{strings.Repeat("A", 256), "Demo", "compile.module-name-length"},
				{"A" + strings.Repeat("b9_", 341), "Demo", "compile.module-name-length"},
				{"dEMO", "Demo", "compile.module-project-name-conflict"},
			} {
				text := bom + "Attribute VB_Name = \"" + tc.name + "\"" + newline + strings.ReplaceAll(body(""), "\n", newline)
				p, err := NewProjectFromStandardExports(tc.project, []string{text})
				if err != nil {
					t.Fatal(err)
				}
				r, err := CheckProject(p)
				if err != nil {
					t.Fatal(err)
				}
				if len(r.Violations) != 1 || r.Violations[0].Code != tc.want || r.Modules[0].Name != tc.name || !hasExportGap(r.Modules[0].Result, "compile.context") || hasExportGap(r.Modules[0].Result, "compile.export-name-unverified") || len(r.Gaps) != 2 || r.ir.complete() {
					t.Fatalf("PS09/10: %+v", r)
				}
				v := r.Violations[0]
				start, end := v.Span.Bounds()
				if start != len(bom)+21 || end != start+len(tc.name) || v.Span.Source() != r.Modules[0].Source || v.Previous.HasLocation() {
					t.Fatalf("fabricated export origin: %+v", v)
				}
			}
		}
	}
}

func TestProjectStructurePreservesIndependentEvidence(t *testing.T) {
	p, err := NewProject("Demo", []ModuleInput{{"dEMO", body("Dim x As Long\nDim X As Long\nDim other As ExternalType\n"), false}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Violations) != 1 || r.Violations[0].Code != "compile.module-project-name-conflict" || !slices.Contains(codes(r.Modules[0].Result), "compile.duplicate-local") || !slices.Contains(gapCodes(r.Modules[0].Result), "compile.type-lookup-unverified") || !hasExportGap(r.Modules[0].Result, "compile.context") || len(r.Gaps) != 2 || r.ir.complete() {
		t.Fatalf("PS12: independent evidence lost: %+v", r)
	}
}

func TestProjectStructureUncertainExportNames(t *testing.T) {
	for _, length := range []int{32, 256, 1024} {
		long := strings.Repeat("A", length)
		for _, text := range []string{
			"Attribute VB_Name = \"" + long + "\"\nAttribute VB_Name = \"" + long + "\"\n" + body(""),
			"Attribute VB_Name = \"" + long + "\"\nAttribute VB_Name = \"Other\"\n" + body(""),
			"Attribute VB_Name = \"" + long + "\"\nSub (\n",
			"Attribute VB_Name = \"日本語\"\n" + body(""),
			"Attribute VB_Name = \"Sub\"\n" + body(""),
			"Attribute VB_Name = \"" + long + "日\"\n" + body(""),
			"Attribute VB_Name = \"1" + long + "\"\n" + body(""),
			"Attribute VB_Name = \"" + long + "-\"\n" + body(""),
			"' continued _\nAttribute VB_Name = \"" + long + "\"\n" + body(""),
		} {
			p, err := NewProjectFromStandardExports(long, []string{text})
			if err != nil {
				t.Fatal(err)
			}
			r, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			if r.Modules[0].Name != "" || len(r.Violations) != 0 || !hasExportGap(r.Modules[0].Result, "compile.export-name-unverified") || len(r.Gaps) != 2 || r.ir.complete() {
				t.Fatalf("PS11 guessed identity: name=%q violations=%v", r.Modules[0].Name, r.Violations)
			}
		}
	}
}

func TestProjectStructureOverlongSourceIdentity(t *testing.T) {
	// OL05/06: identical positive length facts do not authorize comparison.
	name := strings.Repeat("A", 256)
	for _, export := range []bool{false, true} {
		text := body("Dim x As Long\nDim X As Long\nDim other As ExternalType\n")
		var p *Project
		var err error
		if export {
			text = "\ufeffAttribute VB_Name = \"" + name + "\"\r\n" + strings.ReplaceAll(text, "\n", "\r\n")
			p, err = NewProjectFromStandardExports(name, []string{text, text})
		} else {
			p, err = NewProject(name, []ModuleInput{{name, text, false}, {name, text, false}})
		}
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			r, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Violations) != 2 || len(r.Gaps) != 2 || r.ir.complete() || !slices.Equal(r.ir.coverage.violations, r.Violations) || !slices.Equal(r.ir.coverage.gaps, r.Gaps) || r.Modules[0].Source == r.Modules[1].Source {
				t.Fatalf("OL06 identity/coverage lost: %+v", r)
			}
			for i, m := range r.Modules {
				v := r.Violations[i]
				if m.Name != name || m.Source.Text() != text || v.Code != "compile.module-name-length" || v.Previous.HasLocation() || v.Span.HasLocation() != export || !hasExportGap(m.Result, "compile.context") || !slices.Contains(codes(m.Result), "compile.duplicate-local") || !slices.Contains(gapCodes(m.Result), "compile.type-lookup-unverified") {
					t.Fatalf("OL06 independent evidence lost: %+v", r)
				}
				if export {
					start, end := v.Span.Bounds()
					if v.Span.Source() != m.Source || start != 24 || end != 24+len(name) || hasExportGap(m.Result, "compile.export-name-unverified") {
						t.Fatalf("OL06 original name token lost: %+v", v)
					}
				}
			}
		}
	}
}

func TestProjectStructureExportReferenceOrigin(t *testing.T) {
	text := "Attribute VB_Name = \"Provider\"\n" + body("")
	p, err := NewProjectFromStandardExports("Demo", []string{text})
	if err != nil {
		t.Fatal(err)
	}
	// Explicit synthetic name evidence, not a machine collector or CLI input.
	p.referenceNames, p.referenceNamesKnown = []string{"pROVIDER"}, true
	r, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Violations) != 1 || r.Violations[0].Code != "compile.module-reference-name-conflict" {
		t.Fatalf("PS10 reference collision: %v", r.Violations)
	}
	v := r.Violations[0]
	start, end := v.Span.Bounds()
	if start != 21 || end != 29 || v.Span.Source() != r.Modules[0].Source || v.Previous.HasLocation() || !hasExportGap(r.Modules[0].Result, "compile.context") || r.ir.complete() {
		t.Fatalf("PS10 reference origin: %+v", v)
	}
}
