package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

const fixtureRoot = "../../../conformance/fixtures/compile-single-module/sources/"

func TestByRefFilesThroughCommand(t *testing.T) {
	for _, tc := range []struct {
		file   string
		status int
	}{
		{"byref-concept.bas", 1}, {"byref-matching.bas", 3},
	} {
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/"+tc.file)
		if status != tc.status || errOut != "" || !strings.Contains(out, "value-assignments=1 calls=1") || strings.Contains(out, "compile.byref-parameter-unverified") || !strings.Contains(out, "compile.references-unverified") {
			t.Fatalf("BR07/08 file: %d %s %s", status, out, errOut)
		}
		if tc.status == 1 {
			for _, want := range []string{":5:9 bytes[", ":9:10 bytes[", "violation compile.argument-count", ":6:5 bytes[", "incomplete compile.value-assignment-unverified"} {
				if !strings.Contains(out, want) {
					t.Fatalf("BR07 concept lost arity or unresolved y: %s", out)
				}
			}
		} else if strings.Contains(out, ": violation ") || !strings.Contains(out, "compile.call-arguments-unverified") {
			t.Fatalf("BR03 matching ByRef became complete/invalid: %s", out)
		}
	}
}

func TestSimpleFunctionFilesThroughCommand(t *testing.T) {
	for _, tc := range []struct {
		file, associations string
		status             int
	}{
		{"simple-function.bas", "value-assignments=2 calls=1", 3},
		{"simple-function-arity.bas", "value-assignments=1 calls=1", 1},
	} {
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/"+tc.file)
		if status != tc.status || errOut != "" || !strings.Contains(out, tc.associations) || !strings.Contains(out, "compile.references-unverified") || !strings.Contains(out, "whole-project validity not established") {
			t.Fatalf("SF10 command: %d %s %s", status, out, errOut)
		}
		if tc.status == 1 && (!strings.Contains(out, ":5:9 bytes[") || !strings.Contains(out, ":8:10 bytes[") || !strings.Contains(out, "violation compile.argument-count")) {
			t.Fatalf("SF02 call/declaration file positions: %s", out)
		}
		if tc.status == 3 && !strings.Contains(out, "violations=0 gaps=0") {
			t.Fatalf("SF01 module evidence incomplete: %s", out)
		}
	}
}

func invoke(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	status := run(args, &out, &errOut)
	return status, out.String(), errOut.String()
}

func writeSource(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "unrelated filename.bas")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFixturesThroughCommand(t *testing.T) {
	for _, tc := range []struct {
		file, want string
		status     int
	}{
		{"long-one.bas", "literal-assignments=1", 3},
		{"duplicate-local.bas", "violation compile.duplicate-local", 1},
		{"duplicate-with-gap.bas", "incomplete compile.unsupported-type", 1},
		{"unsupported-const.bas", "incomplete compile.unsupported", 3},
		{"recovery-rhs.bas", "violation compile.syntax.missing-let-expression", 1},
	} {
		t.Run(tc.file, func(t *testing.T) {
			status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Logical="+fixtureRoot+tc.file)
			if status != tc.status || errOut != "" || !strings.Contains(out, tc.want) || !strings.Contains(out, "whole-project validity not established") || !strings.Contains(out, "compile.references-unverified") {
				t.Fatalf("status=%d\nstdout=%s\nstderr=%s", status, out, errOut)
			}
			if tc.file == "recovery-rhs.bas" && !strings.Contains(out, "incomplete parser.recovery.missing") {
				t.Fatal("independent syntax fact erased recovery evidence")
			}
		})
	}
}

func TestUnknownMetadataAndNoFilenameInference(t *testing.T) {
	path := writeSource(t, "Option Explicit\nPublic Sub Work()\nDim n As Long\nn = 1\nEnd Sub\n")
	status, out, errOut := invoke("-project", "Experiment", "-module", "Logical="+path)
	if status != 3 || errOut != "" || !strings.Contains(out, "incomplete compile.context") || !strings.Contains(out, `module "Logical"`) || !strings.Contains(out, "reference names/metadata unknown") {
		t.Fatalf("%d\n%s\n%s", status, out, errOut)
	}
	// Source-side export attributes must reach the existing parser unchanged;
	// neither VB_Name nor an asserted empty attribute set is an import feature.
	path = writeSource(t, "Attribute VB_Name = \"ExportName\"\nOption Explicit\nPublic Sub Work()\nEnd Sub\n")
	status, out, errOut = invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Logical="+path)
	if status != 3 || errOut != "" || !strings.Contains(out, "incomplete compile.unsupported") || !strings.Contains(out, `module "Logical"`) {
		t.Fatalf("export metadata was silently imported: %d\n%s\n%s", status, out, errOut)
	}
}

func TestMultipleModulesAndRelatedLocations(t *testing.T) {
	path := fixtureRoot + "long-one.bas"
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "One="+path, "-module", "one="+path)
	if status != 1 || errOut != "" || strings.Count(out, "literal-assignments=1") != 2 || !strings.Contains(out, "project (no source location): violation compile.duplicate-module\n  related: project (no source location)") || strings.Contains(out, "bytes[") {
		t.Fatalf("%d\n%s\n%s", status, out, errOut)
	}
}

func TestOriginalBytePositions(t *testing.T) {
	// Expected duplicate declaration positions come from the input bytes, not
	// engine-generated expectations. A non-ASCII comment precedes declarations;
	// tab indentation counts as one byte. CRLF adds one byte per EOL.
	for _, eol := range []string{"\n", "\r\n"} {
		t.Run(fmt.Sprintf("eol-%d", len(eol)), func(t *testing.T) {
			prefix := "' 日本語😀" + eol + "Option Explicit" + eol + "Sub Work()" + eol + "Dim n As Long" + eol
			text := prefix + "\tDim N As Long" + eol + "End Sub" + eol
			path := writeSource(t, text)
			status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Logical="+path)
			start := len(prefix) + len("\tDim ")
			prior := strings.Index(text, "n As Long")
			for _, want := range []string{
				fmt.Sprintf(":5:6 bytes[%d,%d): violation compile.duplicate-local", start, start+1),
				fmt.Sprintf(":4:5 bytes[%d,%d)", prior, prior+1),
			} {
				if status != 1 || errOut != "" || !strings.Contains(out, want) {
					t.Fatalf("want %q; status=%d\n%s\n%s", want, status, out, errOut)
				}
			}
		})
	}
}

func TestDisplayByteColumnsAndEOF(t *testing.T) {
	snapshot, err := source.NewSnapshot("'日本語😀\r\n")
	if err != nil {
		t.Fatal(err)
	}
	locations := map[source.Snapshot]string{snapshot: "body"}
	for _, tc := range []struct {
		start, end int
		want       string
	}{
		{10, 14, "body:1:11 bytes[10,14)"}, // emoji starts at byte 10, not column 5
		{16, 16, "body:2:1 bytes[16,16)"},  // EOF, after unchanged CRLF
	} {
		span, err := snapshot.Span(tc.start, tc.end)
		if err != nil {
			t.Fatal(err)
		}
		if got := formatPosition(span, locations); got != tc.want {
			t.Fatalf("got %q; want %q", got, tc.want)
		}
	}
}

func TestDistinctModulesKeepReferenceNamespaceUnknown(t *testing.T) {
	caller := writeSource(t, "Option Explicit\nSub Work()\nCall Provider.Target()\nEnd Sub\n")
	provider := writeSource(t, "Option Explicit\nSub Target()\nEnd Sub\n")
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Caller="+caller, "-module", "Provider="+provider)
	if status != 3 || errOut != "" || !strings.Contains(out, "compile.call-lookup-unverified") || !strings.Contains(out, `module "Caller"`) || !strings.Contains(out, `module "Provider"`) {
		t.Fatalf("%d\n%s\n%s", status, out, errOut)
	}
}

func TestInputErrorsNeverCompile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.bas")
	good := writeSource(t, "Option Explicit\nSub Work()\nEnd Sub\n")
	for _, args := range [][]string{
		nil,
		{"-project", "P"},
		{"-module", "M=" + good},
		{"-project", "P", "-module", "bad"},
		{"-project", "P", "-module", "=x"},
		{"-project", "P", "-module", "M="},
		{"-project", "P", "-unknown"},
		{"-project", "P", "-module", "M=" + good, "extra.bas"},
		{"-project", "P", "-module", "M=" + missing},
		{"-project", "P", "-module", "M=" + good, "-module", "N=" + missing},
		{"-project", "P", "-module", "M=" + t.TempDir()},
		{"-project", "P", "-module", "M=" + writeSource(t, "\xff")},
	} {
		status, out, errOut := invoke(args...)
		if status != 2 || out != "" || !strings.Contains(errOut, "input-error:") {
			t.Fatalf("args=%q status=%d\n%s\n%s", args, status, out, errOut)
		}
	}
	if status, out, errOut := invoke("-help"); status != 0 || out != "" || !strings.Contains(errOut, "logical-name=path") {
		t.Fatalf("help: %d %s %s", status, out, errOut)
	}
}

func TestArithmeticThroughCommand(t *testing.T) {
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample=testdata/arithmetic.bas")
	if status != 3 || errOut != "" || !strings.Contains(out, "value-assignments=1") || !strings.Contains(out, "violations=0 gaps=0") {
		t.Fatalf("AR08 sample: %d %s %s", status, out, errOut)
	}
	for _, tc := range []struct{ expression, associations, gap string }{
		{"a * 10", "value-assignments=1", ""},
		{"32767 + 1", "value-assignments=1", ""},
		{"a * absent", "value-assignments=0", "compile.name-lookup-unverified"},
		{"a / 10", "value-assignments=0", "compile.unsupported"},
	} {
		path := writeSource(t, "Option Explicit\nFunction Calculate(ByVal a As Long) As Long\nCalculate = "+tc.expression+"\nEnd Function\n")
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Sample="+path)
		if status != 3 || errOut != "" || !strings.Contains(out, tc.associations) || !strings.Contains(out, "compile.references-unverified") || strings.Contains(out, ": violation ") || tc.gap != "" && !strings.Contains(out, tc.gap) {
			t.Fatalf("AR08 %s: %d %s %s", tc.expression, status, out, errOut)
		}
		if tc.gap == "" && !strings.Contains(out, "violations=0 gaps=0") {
			t.Fatalf("arithmetic module remained incomplete: %s", out)
		}
	}
}
