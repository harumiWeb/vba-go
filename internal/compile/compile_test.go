package compile

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

func input(text string) Input {
	return Input{ProjectName: "ExperimentProject", ModuleName: "SampleModule", Text: text, AttributesKnownEmpty: true}
}

func checked(t *testing.T, text string) Result {
	t.Helper()
	r, err := Check(input(text))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func body(statements string) string {
	return "Option Explicit\nPublic Sub Calculate()\n" + statements + "End Sub\n"
}

func codes(r Result) []diagnostic.Code {
	var out []diagnostic.Code
	for _, v := range r.Violations {
		out = append(out, v.Code)
	}
	return out
}

func gapCodes(r Result) []diagnostic.Code {
	var out []diagnostic.Code
	for _, v := range r.Gaps {
		out = append(out, v.Code)
	}
	return out
}

// Expectations are mapped from the existing pinned-spec cases, never generated
// from Check. Closed-world fixture condition N has no metadata realization in
// this experiment, so those cases must remain pending instead of being rejected.
func TestSpecificationFixtures(t *testing.T) {
	const dir = "../../conformance/fixtures/compile-single-module/"
	data, err := os.ReadFile(dir + "cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			ID          string  `json:"case_id"`
			Path        string  `json:"source_path"`
			Expectation *string `json:"specification_expectation"`
			Input       struct {
				Modules []struct {
					Name, Kind, Source string
					Attributes         map[string]string
				}
			}
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	// Assignments, violations, incomplete. Pending includes specification-accept
	// and specification-reject cases; incomplete is not a match or a failure.
	expected := map[string]struct {
		bindings, violations int
		incomplete           bool
	}{
		"long-one": {1, 0, false}, "literal-0": {1, 0, false}, "literal-32767": {1, 0, false},
		"literal-32768": {0, 0, false}, "latin-case": {1, 0, false},
		"duplicate-local": {0, 1, false}, "duplicate-explicit": {1, 1, false}, "duplicate-sub": {0, 1, false},
		"separate-procedures": {2, 0, false}, "undeclared-closed": {0, 0, true}, "undeclared-open": {0, 0, true},
		"implicit-mode": {0, 0, true}, "unsupported-const": {0, 0, true}, "recovery-rhs": {0, 1, true},
		"external-open": {0, 0, true}, "external-closed": {0, 0, true}, "duplicate-with-gap": {0, 1, true},
	}
	if len(fixture.Cases) != 17 || len(expected) != len(fixture.Cases) {
		t.Fatal("fixture denominator changed")
	}
	complete, violations, pending := 0, 0, 0
	for _, c := range fixture.Cases {
		t.Run(c.ID, func(t *testing.T) {
			want, ok := expected[strings.TrimPrefix(c.ID, "m1-single-")]
			if !ok {
				t.Fatal("case needs an independent expectation")
			}
			if len(c.Input.Modules) != 1 {
				t.Fatal("not single module")
			}
			m := c.Input.Modules[0]
			if m.Kind != "standard" || m.Attributes == nil || len(m.Attributes) != 0 {
				t.Fatal("input context changed")
			}
			disk, err := os.ReadFile(dir + c.Path)
			if err != nil || string(disk) != m.Source {
				t.Fatalf("source bytes differ: %v", err)
			}
			in := input(m.Source)
			in.ModuleName = m.Name
			r, err := Check(in)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Assignments) != want.bindings || len(r.Violations) != want.violations || (len(r.Gaps) > 0) != want.incomplete {
				t.Fatalf("bindings=%d violations=%v gaps=%v; want %+v", len(r.Assignments), codes(r), gapCodes(r), want)
			}
			if strings.HasSuffix(c.ID, "literal-32768") && (len(r.ValueAssignments) != 1 || r.ValueAssignments[0].longLiteral == nil || *r.ValueAssignments[0].longLiteral != 32768 || r.ValueAssignments[0].SourceType != "Long") {
				t.Fatal("DL02 fixture lost exact Long evidence")
			}
			project := projectChecked(t, ModuleInput{m.Name, m.Source, true})
			local := project.Modules[0].Result
			if len(local.Assignments) != want.bindings || len(local.Violations) != want.violations || (len(local.Gaps) > 0) != want.incomplete || !slices.Equal(codes(local), codes(r)) || !slices.Equal(gapCodes(local), gapCodes(r)) {
				t.Fatalf("project entry changed fixture behavior: %+v", local)
			}
			if len(r.Violations) > 0 {
				violations++
				if c.Expectation == nil || *c.Expectation != "reject" {
					t.Fatal("violation contradicts specification fixture")
				}
			} else if len(r.Gaps) > 0 {
				pending++
			} else {
				complete++
				if c.Expectation == nil || *c.Expectation != "accept" {
					t.Fatal("completion contradicts specification fixture")
				}
			}
			t.Logf("bindings=%d proven=%v pending=%v", len(r.Assignments), codes(r), gapCodes(r))
		})
	}
	t.Logf("17 cases: completed slice checks=%d, proven violations=%d (recovery-rhs and duplicate-with-gap also incomplete), pending without violation=%d; reference observations=0", complete, violations, pending)
}

// These extensions derive from MS-VBAL 3.3.5, 5.4.3.1, and 5.6.10. Later
// declarations cannot be used as preceding bindings; different procedures have
// different local namespaces. No external absence assertion is supplied.
func TestScopeAndPriorDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name, text           string
		bindings, violations int
		incomplete           bool
	}{
		{"renamed", body("Dim total_2 As Long\nToTaL_2 = 12\n"), 1, 0, false},
		{"forward", body("later = 1\nDim later As Long\nlater = 2\n"), 1, 0, true},
		{"other-procedure", body("Dim x As Long\nx = 1\n") + "Public Sub Second()\nx = 2\nEnd Sub\n", 1, 0, true},
		{"duplicate-after-use", body("Dim n As Long\nn = 1\nDim N As Long\n"), 1, 1, false},
		{"duplicate-before-use", body("Dim n As Long\nDim N As Long\nn = 1\n"), 0, 1, true},
		{"unknown-declaration", body("Const n As Long = 1\nn = 2\n"), 0, 0, true},
		{"unknown-before-known", body("Const c As Long = 1\nDim n As Long\nn = 2\n"), 0, 0, true},
		{"unknown-after-use", body("Dim n As Long\nn = 2\nConst c As Long = 1\n"), 0, 0, true},
		{"recovered-procedure", body("Dim n As Long\nn =\nDim N As Long\n"), 0, 1, true},
		{"separate-gap", body("Dim n As Long\nDim N As Long\n") + "Public Sub Second()\nDim x As MissingType\nEnd Sub\n", 0, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checked(t, tc.text)
			if len(r.Assignments) != tc.bindings || len(r.Violations) != tc.violations || (len(r.Gaps) > 0) != tc.incomplete {
				t.Fatalf("bindings=%d violations=%v gaps=%v", len(r.Assignments), codes(r), gapCodes(r))
			}
			if tc.name == "recovered-procedure" && !slices.Equal(codes(r), []diagnostic.Code{"compile.syntax.missing-let-expression"}) {
				t.Fatal("recovered Sub acquired semantic proof or lost its independent syntax fact")
			}
		})
	}
}

// Signed decimal literals are checked through unary-minus rules; focused
// Integer behavior is covered by unary_minus_test.go.
func TestUnsupportedIsNeverSuccessOrAbsence(t *testing.T) {
	for _, statement := range []string{
		"Dim x As Long\nx = 2147483647\n", "Dim x As Long\nx = 1&\n",
		"Dim x As Long\nx = &H1\n", "Dim x As Long\nx = 1 / 2\n", "Dim x(1) As Long\nx = 1\n",
		"Dim x As Long, y As Long\nx = 1\n", "Dim x As New ExternalType\nx = 1\n", "Static x As Long\nx = 1\n",
		"Dim x As Long\nSet x = 1\n", "Dim x As String\nx = 1\n", "Dim x As Long\nx =\n",
		"Dim x As Long()\nx = 1\n", "Dim x As Long\nx = 1.0\n",
	} {
		t.Run(statement, func(t *testing.T) {
			r := checked(t, body(statement))
			want := []diagnostic.Code(nil)
			if statement == "Dim x As Long\nx =\n" {
				// IL01 establishes a syntax fact independently of recovery;
				// the unsupported/recovery evidence and zero bindings remain.
				want = []diagnostic.Code{"compile.syntax.missing-let-expression"}
			}
			if len(r.Gaps) == 0 || !slices.Equal(codes(r), want) || len(r.Assignments) != 0 {
				t.Fatalf("unexpected result: %+v", r)
			}
		})
	}
}

func TestUnverifiedLayoutsAndSignatures(t *testing.T) {
	for _, text := range []string{
		body("Dim x As Long\nx = 1 x = 2\n"),
		body("Dim x As Long Dim X As Long\n"),
		body("Dim x As Long\nx = 1: x = 2\n"),
		"Option Explicit\nSub Calculate(): Dim x As Long\nx = 1\nEnd Sub\n",
		"Option Explicit\nSub Calculate()\nDim x As Long\nx = 1 End Sub\n",
		"Option Explicit: Option Explicit\nSub Calculate()\nEnd Sub\n",
		"Option Explicit\nSubCalculate()\nDim x As Long\nx = 1\nEnd Sub\n",
		"Option Explicit\nStatic Sub Calculate()\nEnd Sub\n",
		body("Dimx As Long\nx = 1\n"),
		body("Dim x AsLong\nx = 1\n"),
		body("Dim x As Long\nx _\n= 1\n"),
	} {
		t.Run(text, func(t *testing.T) {
			r := checked(t, text)
			if len(r.Gaps) == 0 || len(r.Violations) != 0 || len(r.Assignments) != 0 {
				t.Fatalf("unexpected result: %+v", r)
			}
		})
	}
}

func TestExternalTypeRetainsBothReasons(t *testing.T) {
	r := checked(t, body("Dim x As ExternalType\nDim X As Long\n"))
	if !slices.Contains(gapCodes(r), diagnostic.Code("compile.unsupported-type")) || !slices.Contains(gapCodes(r), diagnostic.Code("compile.type-lookup-unverified")) || !slices.Equal(codes(r), []diagnostic.Code{"compile.duplicate-local"}) {
		t.Fatalf("%+v", r)
	}
}

func TestSourceIdentityAndLocations(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		// A comment uses non-ASCII UTF-8 before the target. Byte positions must remain
		// exact; display/UTF-16 conversion is not part of this slice.
		text := strings.ReplaceAll(body("' 結果😀\nDim amount As Long\nAMOUNT = 32767\nDim Amount As Long\n"), "\n", nl)
		first := checked(t, text)
		second := checked(t, text)
		if len(first.Assignments) != 1 || len(first.Violations) != 1 || len(first.Gaps) != 0 {
			t.Fatalf("%+v", first)
		}
		a := first.Assignments[0]
		if a.Integer != 32767 || a.Declaration.Text != "amount" || a.Target.Text != "AMOUNT" {
			t.Fatalf("%+v", a)
		}
		for _, atom := range []struct {
			text       string
			start, end int
		}{
			{a.Target.Text, strings.Index(text, "AMOUNT ="), strings.Index(text, "AMOUNT =") + 6},
			{a.Declaration.Text, strings.Index(text, "amount As"), strings.Index(text, "amount As") + 6},
		} {
			span := a.Target.Span
			if atom.text == a.Declaration.Text {
				span = a.Declaration.Span
			}
			start, end := span.Bounds()
			if start != atom.start || end != atom.end || span.Source().Text()[start:end] != atom.text {
				t.Fatalf("span=[%d,%d) want %+v", start, end, atom)
			}
		}
		v := first.Violations[0]
		if v.Previous != a.Declaration.Span || v.Span.Source() != a.Span.Source() || v.Span.Source() == second.Violations[0].Span.Source() {
			t.Fatal("snapshot identity/related span lost")
		}
	}
}

func TestInputAndProcessingFailures(t *testing.T) {
	r, err := Check(Input{Text: body("Dim x As Long\nx = 1\n")})
	if err != nil || !slices.Contains(gapCodes(r), diagnostic.Code("compile.context")) {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := Check(input(string([]byte{0xff}))); err == nil {
		t.Fatal("invalid UTF-8 treated as a language result")
	}
}
