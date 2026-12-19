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

	"github.com/harumiWeb/vba-go/internal/testfixture"
)

const (
	issue72CLICase = "Select Case mark\nCase \"A\"\nScore = 3\nCase Else\nScore = 7\nEnd Select"
	issue72CLIIf   = "If mark = \"A\" Then\nScore = 3\nElse\nScore = 7\nEnd If"
)

func issue72CLIFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "SingleCase.bas")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func issue72CLIRun(t *testing.T, path, args string, status int, output, diagnostic string, start, end int) {
	t.Helper()
	var out, stderr bytes.Buffer
	if got := Run([]string{"run", path, "--entry", "Score", "--args", args}, &out, &stderr); got != status || out.String() != output {
		t.Fatalf("run %s: exit=%d stdout=%q stderr=%q; want exit=%d stdout=%q", args, got, out.String(), stderr.String(), status, output)
	}
	if diagnostic == "" {
		if stderr.Len() != 0 {
			t.Fatalf("run %s unexpectedly diagnosed %q", args, stderr.String())
		}
		return
	}
	suffix := fmt.Sprintf(" (%s bytes [%d,%d))\n", path, start, end)
	if !strings.HasPrefix(stderr.String(), diagnostic) || !strings.HasSuffix(stderr.String(), suffix) ||
		status == 3 && strings.Contains(stderr.String(), "VBA runtime error") {
		t.Fatalf("run %s: stderr=%q; want prefix %q and suffix %q", args, stderr.String(), diagnostic, suffix)
	}
}

func TestIssue72SingleStringCaseOrdinaryCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue72-single-string-case.bas")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	original := string(data)
	control := testfixture.ReplaceOnce(t, original, issue72CLICase, issue72CLIIf)
	for _, form := range []struct{ name, text, path string }{
		{"if", control, issue72CLIFile(t, control)},
		{"select", original, path},
	} {
		t.Run(form.name, func(t *testing.T) {
			for _, tc := range []struct{ args, out string }{
				{"[\"A\"]", "3\n"}, {"[\"L\"]", "7\n"}, {"[\"\"]", "7\n"}, {"[\"a\"]", "7\n"},
			} {
				issue72CLIRun(t, form.path, tc.args, 0, tc.out, "", 0, 0)
			}
			text := testfixture.ReplaceOnce(t, form.text, "ByVal row As String)", "ByVal row As String, ByVal n As Long)")
			for _, branch := range []struct{ old, hit, miss, out string }{
				{"Score = 7", "X", "A", "3\n"}, {"Score = 3", "A", "X", "7\n"},
			} {
				over := testfixture.ReplaceOnce(t, text, branch.old, "Score = n + 1")
				overPath := issue72CLIFile(t, over)
				plus := strings.Index(over, "Score = n + 1") + len("Score = n ")
				issue72CLIRun(t, overPath, fmt.Sprintf("[%q,2147483647]", branch.miss), 0, branch.out, "", 0, 0)
				issue72CLIRun(t, overPath, fmt.Sprintf("[%q,2147483647]", branch.hit), 4, "", "run.overflow: VBA runtime error 6:", plus, plus+1)
				issue72CLIRun(t, overPath, fmt.Sprintf("[%q,6]", branch.hit), 0, "7\n", "", 0, 0)
				if branch.hit == "A" {
					issue72CLIRun(t, overPath, fmt.Sprintf("[%q,5]", branch.hit), 0, "6\n", "", 0, 0)
				}
			}

			for _, directive := range []string{"Option Compare Binary", "Option Compare Text"} {
				withDirective := testfixture.ReplaceOnce(t, form.text, "Option Explicit\n", "Option Explicit\n"+directive+"\n")
				directivePath := issue72CLIFile(t, withDirective)
				for _, args := range []string{"[\"A\"]", "[\"a\"]"} {
					issue72CLIRun(t, directivePath, args, 3, "", "run.unsupported:", 16, 16+len(directive))
				}
			}
		})
	}
	for _, old := range []string{"Score = 3", "Score = 7"} {
		const bad = "Score = unknownValue"
		text := testfixture.ReplaceOnce(t, original, old, bad)
		start := strings.Index(text, bad)
		badPath := issue72CLIFile(t, text)
		for _, args := range []string{"[\"A\"]", "[\"X\"]"} {
			issue72CLIRun(t, badPath, args, 3, "", "run.unsupported:", start, start+len(bad))
		}
	}
}

func TestIssue72SingleStringCasePublicCompileIndeterminate(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue72-single-string-case.bas")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	control := testfixture.ReplaceOnce(t, string(data), issue72CLICase, issue72CLIIf)
	for _, form := range []struct{ name, path string }{{"if", issue72CLIFile(t, control)}, {"select", path}} {
		t.Run(form.name, func(t *testing.T) {
			result := issue72CLICompile(t, form.path)
			for _, want := range []struct{ code, kind string }{
				{"compile.project-checks-unverified", "unsupported"},
				{"compile.references-unverified", "unverified"},
			} {
				if !slices.ContainsFunc(result.Diagnostics, func(f finding) bool {
					return f.InternalCode == want.code && f.Kind == want.kind && f.Primary == nil &&
						f.Code == nil && len(f.Related) == 0
				}) {
					t.Fatalf("missing unlocated %s diagnostic: %+v", want.code, result.Diagnostics)
				}
			}
		})
	}
}

func issue72CLICompile(t *testing.T, path string) envelope {
	t.Helper()
	var out, stderr bytes.Buffer
	status := Run([]string{"compile", "--project", "Issue72", "--module", "SingleCase=" + path, "--attributes-known-empty", "--json"}, &out, &stderr)
	var result envelope
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("compile: exit=%d stdout=%q stderr=%q: %v", status, out.String(), stderr.String(), err)
	}
	if status != 3 || stderr.Len() != 0 || result.SchemaVersion != 1 || result.Processing != "completed" ||
		result.Verdict == nil || *result.Verdict != "indeterminate" {
		t.Fatalf("compile: exit=%d stdout=%q stderr=%q; want completed indeterminate", status, out.String(), stderr.String())
	}
	return result
}
