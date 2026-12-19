package compile

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

const exportBody = "Option Explicit\n'日本語😀\nSub Work()\nDim x As Long\nDim X As Long\nx = 1\nEnd Sub\n"

func hasExportGap(r Result, code diagnostic.Code) bool {
	for _, g := range r.Gaps {
		if g.Code == code {
			return true
		}
	}
	return false
}

func TestStandardExportNameEvidence(t *testing.T) {
	for _, tc := range []struct {
		id, text, name string
	}{
		{"EX01", "Attribute VB_Name = \"Actual\"\n" + exportBody, "Actual"},
		{"BM01", "\ufeffAttribute VB_Name = \"Actual\"\n" + exportBody, "Actual"},
		{"BM01-space", "\ufeff \tAttribute VB_Name = \"Actual\"\n" + exportBody, "Actual"},
		{"BM05-double", "\ufeff\ufeffAttribute VB_Name = \"Actual\"\n" + exportBody, ""},
		{"BM05-later", " \ufeffAttribute VB_Name = \"Actual\"\n" + exportBody, ""},
		{"BM05-blank", "\ufeff\nAttribute VB_Name = \"Actual\"\n" + exportBody, ""},
		{"EX01-case", "aTtRiBuTe vb_nAME = \"Actual\"\n" + exportBody, "Actual"},
		{"EX04-unknown", "Attribute VB_Name = \"Actual\"\nAttribute VendorFlag = True\n" + exportBody, "Actual"},
		{"EX04-repeated-other", "Attribute VB_Name = \"Actual\"\nAttribute VendorFlag = True\nAttribute VendorFlag = False\n" + exportBody, "Actual"},
		{"EX04-malformed", "Attribute VB_Name = \"Actual\"\nAttribute VendorFlag =\n" + exportBody, ""},
		{"EX05-same", "Attribute VB_Name = \"Actual\"\nAttribute VB_Name = \"Actual\"\n" + exportBody, ""},
		{"EX05-different", "Attribute VB_Name = \"Actual\"\nAttribute vb_name = \"Other\"\n" + exportBody, ""},
		{"EX06-missing", exportBody, ""},
		{"EX06-numeric", "Attribute VB_Name = 12\n" + exportBody, ""},
		{"EX06-empty", "Attribute VB_Name = \"\"\n" + exportBody, ""},
		{"EX06-long", "Attribute VB_Name = \"" + strings.Repeat("A", 32) + "\"\n" + exportBody, strings.Repeat("A", 32)},
		{"EX06-boundary", "Attribute VB_Name = \"" + strings.Repeat("A", 31) + "\"\n" + exportBody, strings.Repeat("A", 31)},
		{"EX06-space", "Attribute VB_Name = \"A B\"\n" + exportBody, ""},
		{"EX06-foreign", "Attribute VB_Name = \"日本語\"\n" + exportBody, ""},
		{"EX06-reserved", "Attribute VB_Name = \"Sub\"\n" + exportBody, ""},
		{"EX07-body-first", "Option Explicit\nAttribute VB_Name = \"Actual\"\n", ""},
		{"EX07-no-line-end", "Attribute VB_Name = \"Actual\"", ""},
		{"EX07-comment-first", "'comment\nAttribute VB_Name = \"Actual\"\n" + exportBody, ""},
		{"EX07-blank-first", "\nAttribute VB_Name = \"Actual\"\n" + exportBody, ""},
		{"EX07-procedure", "Sub Work()\nAttribute VB_Name = \"Actual\"\nEnd Sub\n", ""},
		{"EX07-conditional", "#If True Then\nAttribute VB_Name = \"Actual\"\n#End If\n" + exportBody, ""},
		{"EX07-colon", "Attribute VB_Name = \"Actual\": Option Explicit\n", ""},
		{"EX07-adjacent", "Attribute VB_Name = \"Actual\" Option Explicit\n", ""},
		{"EX07-keyword-adjacent", "AttributeVB_Name = \"Actual\"\n" + exportBody, ""},
		{"EX07-trailing-comment", "Attribute VB_Name = \"Actual\" 'comment\n" + exportBody, ""},
		{"EX08-recovery", "Attribute VB_Name = \"Actual\"\nSub (\n", ""},
		{"EX08-missing", "Attribute VB_Name = \"Actual\"\nSub Work()\n", ""},
		{"EX08-continuation", "Attribute VB_Name = \"Actual\"\n'continued _\nAttribute VB_Name = \"Other\"\n" + exportBody, ""},
		{"EX08-header-continuation", "Attribute VB_Name = _\n\"Actual\"\n" + exportBody, ""},
	} {
		t.Run(tc.id, func(t *testing.T) {
			p, err := NewProjectFromStandardExports("Experiment", []string{tc.text})
			if err != nil {
				t.Fatal(err)
			}
			r, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			m := r.Modules[0]
			if m.Name != tc.name || m.Source.Text() != tc.text || !hasExportGap(m.Result, "compile.context") || hasExportGap(m.Result, "compile.export-name-unverified") != (tc.name == "") || r.ir.complete() {
				t.Fatalf("name=%q expected=%q gaps=%+v", m.Name, tc.name, m.Result.Gaps)
			}
			if strings.Contains(tc.id, "EX04-") && !hasExportGap(m.Result, "compile.unsupported") {
				t.Fatal("additional attribute evidence discarded")
			}
		})
	}
}

func TestStandardExportProjectIdentityAndPositions(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		t.Run(newline, func(t *testing.T) {
			text := strings.ReplaceAll("Attribute VB_Name = \"Actual\"\n"+exportBody, "\n", newline)
			second := strings.Replace(text, "Actual", "aCTUAL", 1)
			p, err := NewProjectFromStandardExports("Experiment", []string{text, second, text})
			if err != nil {
				t.Fatal(err)
			}
			r, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Violations) != 2 || len(r.Gaps) != 2 {
				t.Fatalf("project evidence: %+v", r)
			}
			for i, v := range r.Violations {
				start, end := v.Span.Bounds()
				prior, priorEnd := v.Previous.Bounds()
				if v.Code != "compile.duplicate-module" || start != 21 || end != 27 || prior != 21 || priorEnd != 27 || v.Span.Source() != r.Modules[i+1].Source || v.Previous.Source() != r.Modules[0].Source {
					t.Fatalf("name positions: %+v", v)
				}
			}
			again, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			for i, m := range r.Modules {
				if m.Source != again.Modules[i].Source || i > 0 && m.Source == r.Modules[0].Source || len(m.Result.Assignments) != 0 || len(m.Result.Violations) != 1 {
					t.Fatalf("source identity/local duplicate evidence: %+v", m)
				}
				v := m.Result.Violations[0]
				start, end := v.Span.Bounds()
				prior, _ := v.Previous.Bounds()
				if v.Code != "compile.duplicate-local" || start != strings.Index(m.Source.Text(), "X As") || end != start+1 || prior != strings.Index(m.Source.Text(), "x As") || v.Span.Source() != m.Source || v.Previous.Source() != m.Source {
					t.Fatalf("local positions changed: %+v", v)
				}
			}
		})
	}
}

func TestStandardExportKeepsBodyContract(t *testing.T) {
	text := "Attribute VB_Name = \"Actual\"\n" + exportBody
	p, err := NewProject("Experiment", []ModuleInput{{Name: "ExplicitName", Text: text, AttributesKnownEmpty: true}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckProject(p)
	if err != nil || r.Modules[0].Name != "ExplicitName" || !hasExportGap(r.Modules[0].Result, "compile.unsupported") {
		t.Fatalf("body contract changed: %+v %v", r, err)
	}
	for _, texts := range [][]string{nil, {"\xff"}} {
		if _, err := NewProjectFromStandardExports("Experiment", texts); err == nil {
			t.Fatal("bad input accepted")
		}
	}
	p, err = NewProjectFromStandardExports("Experiment", []string{text, strings.Replace(text, "Actual", "Other", 1)})
	if err != nil {
		t.Fatal(err)
	}
	r, err = CheckProject(p)
	if err != nil || len(r.Violations) != 0 || r.Modules[1].Name != "Other" {
		t.Fatalf("distinct export names merged: %+v %v", r, err)
	}
}
