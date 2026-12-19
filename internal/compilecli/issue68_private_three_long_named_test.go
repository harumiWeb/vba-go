package compilecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/testfixture"
)

const issue68Reverse = "Encode3(third:=z, second:=y, first:=x)"

func issue68Fixture(t *testing.T) (string, string) {
	t.Helper()
	path := filepath.Join("..", "compile", "testdata", "issue68-private-three-long-named.bas")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) || bytes.ContainsRune(data, '\r') || !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatal("expected the original LF-terminated source without BOM")
	}
	return path, string(data)
}

func issue68WriteSource(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "module.bas")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func issue68RequireRun(t *testing.T, path, args string, wantStatus int, wantStdout, wantStderr string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	status := Run([]string{"run", path, "--entry", "Main", "--args", args}, &stdout, &stderr)
	if status != wantStatus || stdout.String() != wantStdout || stderr.String() != wantStderr {
		t.Fatalf("run %s %s: exit=%d stdout=%q stderr=%q; want %d/%q/%q", path, args, status, stdout.String(), stderr.String(), wantStatus, wantStdout, wantStderr)
	}
}

func TestIssue68PrivateThreeLongCLIResultsAndOverflow(t *testing.T) {
	originalPath, original := issue68Fixture(t)
	for _, tc := range []struct {
		name, call string
		product    int
	}{
		{"positional", "Encode3(x, y, z)", 269},
		{"reverse", issue68Reverse, 291},
		{"mixed", "Encode3(x, third:=z, second:=y)", 284},
		{"case", "Encode3(ThIrD:=z, SECOND:=y, FiRsT:=x)", 291},
		{"cycle", "Encode3(second:=y, third:=z, first:=x)", 291},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := originalPath
			if tc.name != "reverse" {
				path = issue68WriteSource(t, testfixture.ReplaceOnce(t, original, issue68Reverse, tc.call))
			}
			for _, row := range []struct{ args, stdout string }{{"[1,2]", "123\n"}, {"[2,1]", "213\n"}, {"[3,-2]", "281\n"}} {
				issue68RequireRun(t, path, row.args, 0, row.stdout, "")
			}
			for _, args := range []string{"[21474837,0]", "[-21474837,1]"} {
				stderr := fmt.Sprintf("run.overflow: VBA runtime error 6: Long overflow (%s bytes [%d,%d))\n", path, tc.product, tc.product+1)
				issue68RequireRun(t, path, args, 4, "", stderr)
			}
		})
	}
	t.Run("byval", func(t *testing.T) {
		text := testfixture.ReplaceOnce(t, original, "    Dim z As Long\n", "    Dim z As Long\n    Dim answer As Long\n")
		text = testfixture.ReplaceOnce(t, text, "    Main = "+issue68Reverse, "    answer = "+issue68Reverse+"\n    Main = answer + x * 100 + y * 10 + z")
		text = testfixture.ReplaceOnce(t, text, "    Encode3 = ", "    first = 7\n    second = 8\n    third = 9\n    Encode3 = ")
		path := issue68WriteSource(t, text)
		issue68RequireRun(t, path, "[1,2]", 0, "912\n", "")
		issue68RequireRun(t, path, "[3,-2]", 0, "1070\n", "")
	})
}

func TestIssue68PrivateThreeLongCLIRejections(t *testing.T) {
	_, original := issue68Fixture(t)
	for _, tc := range []struct{ name, actuals string }{
		{"unknown", "first:=x, second:=y, other:=z"},
		{"duplicate", "first:=x, second:=y, FIRST:=z"},
		{"collision", "x, first:=y, third:=z"},
		{"missing", "first:=x, second:=y"},
		{"order", "first:=x, y, third:=z"},
		{"integer", "third:=y, first:=x, second:=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := testfixture.ReplaceOnce(t, original, issue68Reverse, "Encode3("+tc.actuals+")")
			path := issue68WriteSource(t, text)
			wantStatus, wantDiagnostic := 1, "run.invalid:"
			if tc.name == "integer" {
				wantStatus, wantDiagnostic = 3, "run.unsupported:"
			}
			if tc.name == "order" {
				in := compile.Input{ProjectName: "Issue68", ModuleName: "NamedCalls", Text: text, AttributesKnownEmpty: true}
				r, err := compile.Check(in)
				if err != nil {
					t.Fatal(err)
				}
				if slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
					return strings.HasPrefix(string(g.Code), "parser.recovery.")
				}) {
					t.Logf("argument order is unverified after parser recovery: %+v", r.Gaps)
					if len(r.Violations) != 0 {
						t.Fatalf("recovered input gave a violation: %+v", r.Violations)
					}
					wantStatus, wantDiagnostic = 3, "run.unsupported:"
				}
			}
			var stdout, stderr bytes.Buffer
			status := Run([]string{"run", path, "--entry", "Main", "--args", "[1,2]"}, &stdout, &stderr)
			if status != wantStatus || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), wantDiagnostic) {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want exit %d, empty stdout and %s", status, stdout.String(), stderr.String(), wantStatus, wantDiagnostic)
			}
		})
	}
}

func TestIssue68PrivateThreeLongCompileRemainsIndeterminate(t *testing.T) {
	path, _ := issue68Fixture(t)
	var stdout, stderr bytes.Buffer
	status := Run([]string{"compile", "--project", "Issue68", "--module", "NamedCalls=" + path, "--attributes-known-empty", "--json"}, &stdout, &stderr)
	var result envelope
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("compile: exit=%d stdout=%q stderr=%q: %v", status, stdout.String(), stderr.String(), err)
	}
	if status != 3 || stderr.Len() != 0 || result.SchemaVersion != 1 || result.Processing != "completed" ||
		result.Verdict == nil || *result.Verdict != "indeterminate" {
		t.Fatalf("compile: exit=%d stdout=%q stderr=%q; want completed indeterminate", status, stdout.String(), stderr.String())
	}
}
