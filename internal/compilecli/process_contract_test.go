package compilecli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
)

// The full matrix lives in checkCLIContract. These representatives independently
// check the executable's exit codes, argument forwarding and output streams.
func checkProcessContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	t.Run("decimal-long-local", func(t *testing.T) { checkDecimalLongContract(t, runBinary) })
	text := "\ufeff" + strings.ReplaceAll(strings.Replace(bodyExample, "Option Explicit", "Option Explicit ' 日本語😀", 1), "\n", "\r\n")
	file := inputFile(t, text)
	concept := filepath.FromSlash("../cmd/compilecheck/testdata/byref-concept.bas")
	missing := filepath.Join(t.TempDir(), "missing.bas")
	for _, tc := range []struct {
		name, verdict, failure string
		args                   []string
		status, schema         int
	}{
		{"ordinary", "indeterminate", "", arguments(file), 3, 1},
		{"body", "valid", "", bodyArguments(file), 0, 2},
		{"invalid", "invalid", "", arguments(concept), 1, 1},
		{"body-invalid", "invalid", "", bodyArguments(concept), 1, 2},
		{"body-outside-scope", "indeterminate", "", bodyArguments(inputFile(t, "Option Explicit\nSub Work()\nConst x As Long = 1\nEnd Sub\n")), 3, 2},
		{"multiple", "indeterminate", "", append(bodyArguments(file), "--module", "Other="+file), 3, 2},
		{"unicode-logical-name", "indeterminate", "", []string{"compile", "--json", "--project", "P", "--module", "日本語=" + file, "--attributes-known-empty"}, 3, 1},
		{"json-before-positional", "", "argument_error", []string{"compile", "--json", "./src"}, 2, 1},
		{"json-after-positional", "", "argument_error", []string{"compile", "./src", "--json"}, 2, 1},
		{"body-input-error", "", "argument_error", []string{"compile", "--scope", "standard-module-body-v1", "--json"}, 2, 2},
		{"encoding-error", "", "encoding_error", arguments(inputFile(t, "\xff")), 2, 1},
		{"partial-read", "", "io_error", append(arguments(file), "--module", "Other="+missing), 2, 1},
		{"final-json-true", "indeterminate", "", append(arguments(file), "--json=false", "--json"), 3, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, data, stderr := runBinary(tc.args)
			var e envelope
			if tc.schema == 2 {
				e = decodeBody(t, data)
			} else {
				e = decode(t, data)
			}
			if status != tc.status || stderr != "" || bytes.Count(data, []byte("\n")) != 1 {
				t.Fatalf("exit=%d stdout=%s stderr=%s", status, data, stderr)
			}
			if tc.failure != "" {
				if e.Processing != "input_error" || e.Verdict != nil || e.Failure == nil || e.Failure.Kind != tc.failure || e.DiagnosticsComplete || e.Coverage != nil {
					t.Fatalf("input failure: %s", data)
				}
			} else if e.Processing != "completed" || e.Verdict == nil || *e.Verdict != tc.verdict || e.Failure != nil || !e.DiagnosticsComplete || e.Input.References != nil || e.Input.TargetProfile != nil || e.Input.Constants != nil {
				t.Fatalf("completed result: %s", data)
			}
			if tc.name == "ordinary" || tc.name == "body" || tc.name == "multiple" || tc.name == "partial-read" {
				hash := sha256.Sum256([]byte(text))
				if len(e.Sources) == 0 || e.Sources[0].Path != file || e.Sources[0].ByteLength != len(text) || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) {
					t.Fatalf("original bytes/path lost: %s", data)
				}
			}
			if tc.name == "body" && (*e.BodyResult.Verdict != "valid" || !e.BodyResult.Coverage.Complete || len(e.BodyResult.Coverage.Checks) != 6 || *e.ProjectResult.Verdict != "indeterminate" || e.ProjectResult.Coverage.Complete) {
				t.Fatalf("body/project propositions changed: %s", data)
			}
			if tc.name == "multiple" && (len(e.Sources) != 2 || e.Sources[0].ID == e.Sources[1].ID || e.Sources[0].SHA256 != e.Sources[1].SHA256) {
				t.Fatalf("source identities lost: %s", data)
			}
			if tc.name == "unicode-logical-name" && (e.Input.Modules[0].Name == nil || *e.Input.Modules[0].Name != "日本語") {
				t.Fatalf("Unicode argument lost: %s", data)
			}
			if tc.name == "partial-read" && (len(e.Sources) != 1 || len(e.Input.Modules) != 2 || e.Input.Modules[1].SourceID != nil) {
				t.Fatalf("partial read lost: %s", data)
			}
		})
	}
	t.Run("export-original-positions", func(t *testing.T) {
		text := "\ufeffAttribute VB_Name = \"Actual\"\r\n" + strings.ReplaceAll(bodyExample, "\n", "\r\n")
		file := inputFile(t, text)
		status, data, stderr := runBinary([]string{"compile", "--json", "--project", "P", "--standard-export", file, "--standard-export", file})
		e := decode(t, data)
		if status != 1 || stderr != "" || *e.Verdict != "invalid" || len(e.Sources) != 2 || e.Sources[0].ID == e.Sources[1].ID || e.Input.Modules[0].Name == nil || *e.Input.Modules[0].Name != "Actual" {
			t.Fatalf("export identities: %d %s %s", status, data, stderr)
		}
		found := false
		for _, f := range e.Diagnostics {
			if f.InternalCode == "compile.duplicate-module" {
				found = true
				if f.Primary == nil || f.Primary.Start != 24 || f.Primary.End != 30 || f.Primary.SourceID != e.Sources[1].ID || len(f.Related) != 1 || f.Related[0].Location.SourceID != e.Sources[0].ID || f.Related[0].Location.Start != 24 {
					t.Fatalf("original primary/related: %+v", f)
				}
			}
		}
		if !found {
			t.Fatal("export duplicate lost")
		}
	})
	t.Run("help-version-text", func(t *testing.T) {
		for _, args := range [][]string{{"--help"}, {"--version"}, {"compile", "--help"}, {"compile", "--version"}, {"compile", "--json", "--help"}} {
			status, data, stderr := runBinary(args)
			if status != 0 || stderr != "" || len(data) == 0 || bytes.HasPrefix(data, []byte("{")) {
				t.Fatalf("%q: %d %s %s", args, status, data, stderr)
			}
		}
		status, data, stderr := runBinary(append(arguments(file), "--json=false"))
		if status != 3 || stderr != "" || bytes.HasPrefix(data, []byte("{")) || !bytes.Contains(data, []byte("indeterminate")) {
			t.Fatalf("text: %d %s %s", status, data, stderr)
		}
	})
}
