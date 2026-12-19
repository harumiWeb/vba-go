package compilecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/testfixture"
)

func TestIssue70PrivateMixedOrdinaryCLI(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue70-private-string-long.bas")
	for _, tc := range []struct{ name, args string }{
		{"ascii-middle", `["A,B",2]`},
		{"ascii-first", `["A",1]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := Run([]string{"run", path, "--entry", "CharacterCodeAt", "--args", tc.args}, &stdout, &stderr)
			if status != 0 || stdout.String() != "1\n" || stderr.Len() != 0 {
				t.Fatalf("run %s: exit=%d stdout=%q stderr=%q, want exit 0, LF-terminated 1 and empty stderr", tc.args, status, stdout.String(), stderr.String())
			}
		})
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, inline := range []bool{true, false} {
		text := string(data)
		rhs := "CharacterCode(s, n)"
		if inline {
			text, _, _ = strings.Cut(text, "Private Function ")
			rhs = "Len(Mid$(s, n, 1))"
		}
		text = testfixture.ReplaceOnce(t, text, "CharacterCodeAt = CharacterCode(row, position)",
			"Dim s As String\nDim n As Long\ns = row & \"\"\nn = position\nCharacterCodeAt = "+rhs)
		local := filepath.Join(t.TempDir(), "Locals.bas")
		if err := os.WriteFile(local, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		for _, args := range []string{`["A,B",2]`, `["A",1]`} {
			var stdout, stderr bytes.Buffer
			status := Run([]string{"run", local, "--entry", "CharacterCodeAt", "--args", args}, &stdout, &stderr)
			if status != 0 || stdout.String() != "1\n" || stderr.Len() != 0 {
				t.Fatalf("R2 inline=%t %s: exit=%d stdout=%q stderr=%q", inline, args, status, stdout.String(), stderr.String())
			}
		}
	}
	const mid = "Mid$(row, position, 1)"
	t.Run("engine-Mid-boundary", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		status := Run([]string{"run", path, "--entry", "CharacterCodeAt", "--args", `["A",0]`}, &stdout, &stderr)
		start := strings.Index(string(data), "CharacterCode = Len(") + len("CharacterCode = Len(")
		suffix := fmt.Sprintf(" (%s bytes [%d,%d))\n", path, start, start+len(mid))
		if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") ||
			!strings.HasSuffix(stderr.String(), suffix) || strings.Contains(stderr.String(), "VBA runtime error") {
			t.Fatalf("run: exit=%d stdout=%q stderr=%q, want unsupported at %s", status, stdout.String(), stderr.String(), suffix)
		}
	})

	t.Run("callee-overflow", func(t *testing.T) {
		const add = "position + 1"
		text := testfixture.ReplaceOnce(t, string(data), "Len("+mid+")", add)
		changed := filepath.Join(t.TempDir(), "Overflow.bas")
		if err := os.WriteFile(changed, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		status := Run([]string{"run", changed, "--entry", "CharacterCodeAt", "--args", `["A",2147483647]`}, &stdout, &stderr)
		start := strings.Index(text, add) + len("position ")
		suffix := fmt.Sprintf(" (%s bytes [%d,%d))\n", changed, start, start+1)
		if status != 4 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.overflow: VBA runtime error 6:") ||
			!strings.HasSuffix(stderr.String(), suffix) {
			t.Fatalf("run: exit=%d stdout=%q stderr=%q, want overflow 6 at %s", status, stdout.String(), stderr.String(), suffix)
		}
	})
}

func TestIssue70PublicMixedRunSites(t *testing.T) {
	const header = "Option Explicit\nPublic Function Main(ByVal s As String, ByVal n As Long) As Long\n"
	const self = "If n > 0 Then\nn = n - 1\nMain = Main(s, n)\nElse\nMain = 7\nEnd If\nEnd Function\n"
	const reverse = "If n > 0 Then\nMain = H(s, n)\nElse\nMain = 7\nEnd If\nEnd Function\n" +
		"Private Function H(ByVal t As String, ByVal k As Long) As Long\nk = k - 1\nH = Main(t, k)\nEnd Function\n"
	for _, tc := range []struct {
		name, text string
		start, end int
	}{
		{"public-self", header + self, 112, 122},
		{"reverse-to-public", header + reverse, 221, 231},
		{"earlier-hole", header + "Main = missing + 1\n" + self, 81, 99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "TextModule.bas")
			if err := os.WriteFile(path, []byte(tc.text), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			status := Run([]string{"run", path, "--entry", "Main", "--args", `["A",1]`}, &stdout, &stderr)
			suffix := fmt.Sprintf(" (%s bytes [%d,%d))\n", path, tc.start, tc.end)
			if status != 3 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "run.unsupported:") ||
				!strings.HasSuffix(stderr.String(), suffix) || strings.Contains(stderr.String(), "VBA runtime error") {
				t.Fatalf("run: exit=%d stdout=%q stderr=%q, want unsupported at %s", status, stdout.String(), stderr.String(), suffix)
			}
		})
	}
}

func TestIssue70PrivateMixedPublicCompileRemainsIndeterminate(t *testing.T) {
	path := filepath.Join("..", "compile", "testdata", "issue70-private-string-long.bas")
	var stdout, stderr bytes.Buffer
	status := Run([]string{"compile", "--project", "Issue70", "--module", "TextModule=" + path, "--attributes-known-empty", "--json"}, &stdout, &stderr)
	var result envelope
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("compile: exit=%d stdout=%q stderr=%q: %v", status, stdout.String(), stderr.String(), err)
	}
	if status != 3 || stderr.Len() != 0 || result.SchemaVersion != 1 || result.Processing != "completed" ||
		result.Verdict == nil || *result.Verdict != "indeterminate" {
		t.Fatalf("compile: exit=%d stdout=%q stderr=%q, want completed indeterminate", status, stdout.String(), stderr.String())
	}
}
