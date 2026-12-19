package compilecli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func binaryExit(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	if e, ok := errors.AsType[*exec.ExitError](err); ok {
		return e.ExitCode()
	}
	t.Fatal(err)
	return -1
}

// Run is the production entry called by main. Keep the full input and
// projection matrix here without repeating the OS process boundary per case.
func TestRunContract(t *testing.T) {
	calls := 0
	var elapsed time.Duration
	runEntry := func(args []string) (int, []byte, string) {
		var out, errOut bytes.Buffer
		started := time.Now()
		status := Run(args, &out, &errOut)
		elapsed += time.Since(started)
		calls++
		return status, out.Bytes(), errOut.String()
	}
	t.Cleanup(func() { t.Logf("run calls: count=%d elapsed=%s", calls, elapsed) })
	checkCLIContract(t, runEntry)
}

// The process contract still builds and directly executes the production binary:
// os.Exit, argument forwarding, stdout/stderr and closed pipes need this boundary.
func TestRealBinaryContract(t *testing.T) {
	name := "vba"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build", "-o", path, "../../cmd/vba")
	started := time.Now()
	if data, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, data)
	}
	t.Logf("binary build: count=1 elapsed=%s", time.Since(started))
	launches := 0
	var launchTime time.Duration
	t.Cleanup(func() { t.Logf("binary launches: count=%d elapsed=%s", launches, launchTime) })
	runBinary := func(args []string) (int, []byte, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		cmd := exec.Command(path, args...)
		cmd.Stdout = &out
		cmd.Stderr = &errOut
		started := time.Now()
		status := binaryExit(t, cmd.Run())
		launches++
		launchTime += time.Since(started)
		return status, out.Bytes(), errOut.String()
	}
	checkProcessContract(t, runBinary)
	t.Run("closed-stdout", func(t *testing.T) {
		ordinary := inputFile(t, "Option Explicit\nSub Work()\nDim x As Long\nx = 1\nEnd Sub\n")
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := reader.Close(); err != nil {
			t.Fatal(err)
		}
		defer writer.Close()
		cmd := exec.Command(path, arguments(ordinary)...)
		var errOut bytes.Buffer
		cmd.Stdout = writer
		cmd.Stderr = &errOut
		started := time.Now()
		status := binaryExit(t, cmd.Run())
		launches++
		launchTime += time.Since(started)
		if status != 4 || !strings.Contains(errOut.String(), "output-error:") {
			t.Fatalf("closed stdout: %d %s", status, errOut.String())
		}
		t.Logf("entry contract closed stdout: exit=%d", status)
	})
}

func checkCLIContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	t.Run("initial-static-profile", func(t *testing.T) { checkStaticProfileContract(t, runBinary) })
	t.Run("long-function-features-profile", func(t *testing.T) { checkLongFunctionFeaturesProfileContract(t, runBinary) })
	t.Run("body-scope", func(t *testing.T) { checkBodyContract(t, runBinary) })
	t.Run("decimal-long-local", func(t *testing.T) { checkDecimalLongContract(t, runBinary) })
	t.Run("byref-grouped-conflict", func(t *testing.T) { checkByRefGroupedContract(t, runBinary) })
	t.Run("exit-procedure", func(t *testing.T) { checkExitContract(t, runBinary) })
	t.Run("string-line-end", func(t *testing.T) { checkStringLineEndContract(t, runBinary) })
	t.Run("missing-let-expression", func(t *testing.T) { checkMissingLetContract(t, runBinary) })
	t.Run("overlong-name", func(t *testing.T) { checkOverlongNameContract(t, runBinary) })
	t.Run("byref-body-keeps-scope-contract", func(t *testing.T) {
		path := inputFile(t, "Option Explicit\nFunction Calculate(a As Long) As Long\na = 1\nCalculate = a * 10\nEnd Function\n")
		status, data, stderr := runBinary(arguments(path))
		ordinary := decode(t, data)
		if status != 3 || stderr != "" || ordinary.SchemaVersion != 1 || *ordinary.Verdict != "indeterminate" || ordinary.Coverage.Complete {
			t.Fatalf("BRB06 ordinary scope: %d %s %s", status, data, stderr)
		}
		status, data, stderr = runBinary(bodyArguments(path))
		body := decodeBody(t, data)
		if status != 3 || stderr != "" || body.SchemaVersion != 2 || *body.BodyResult.Verdict != "indeterminate" || body.BodyResult.Coverage.Complete || !reflect.DeepEqual(body.ProjectResult.Diagnostics, ordinary.Diagnostics) || !reflect.DeepEqual(body.ProjectResult.Coverage, ordinary.Coverage) {
			t.Fatalf("BRB06 initial body language widened: %d %s %s", status, data, stderr)
		}
	})
	ordinary := inputFile(t, "Option Explicit\nSub Work()\nDim x As Long\nx = 1\nEnd Sub\n")
	concept := filepath.FromSlash("../cmd/compilecheck/testdata/byref-concept.bas")
	export := filepath.FromSlash("../cmd/compilecheck/testdata/export-different-filename.bas")
	t.Run("positional-json-mode", func(t *testing.T) {
		// ADR-0003 sections 4/5: recognized output mode survives rejected
		// input. Flags after a positional argument still cannot supply input.
		var before []byte
		for _, tc := range []struct {
			name string
			args []string
			json bool
		}{
			{"json-before", []string{"compile", "--json", "./src"}, true},
			{"json-after", []string{"compile", "./src", "--json"}, true},
			{"extra-after-input", []string{"compile", "--project", "P", "--module", "M=" + ordinary, "extra", "--json"}, true},
			{"late-input-still-rejected", []string{"compile", "./src", "--json", "--project", "P", "--module", "M=" + ordinary}, true},
			{"separator", []string{"compile", "./src", "--", "--json"}, false},
			{"parsed-separator", []string{"compile", "--", "--json"}, false},
			{"json-before-separator", []string{"compile", "--json", "./src", "--", "--json=false"}, true},
			{"project-value", []string{"compile", "./src", "--project", "--json"}, false},
			{"module-value", []string{"compile", "./src", "--module", "--json"}, false},
			{"export-value", []string{"compile", "./src", "--standard-export", "--json"}, false},
			{"project-value-equals", []string{"compile", "./src", "--project=--json"}, false},
			{"module-value-equals", []string{"compile", "./src", "--module=--json"}, false},
			{"parsed-project-value", []string{"compile", "--project", "--json", "./src"}, false},
			{"parsed-module-value", []string{"compile", "--module", "--json", "./src"}, false},
			{"false-after", []string{"compile", "./src", "--json=false"}, false},
			{"true-then-false", []string{"compile", "--json", "./src", "--json=false"}, false},
			{"false-then-true", []string{"compile", "--json=false", "./src", "--json"}, true},
			{"late-true-then-false", []string{"compile", "./src", "--json", "--json=false"}, false},
			{"late-false-then-true", []string{"compile", "./src", "--json=false", "--json"}, true},
			{"parsed-true-then-false", []string{"compile", "--json", "--json=false", "./src"}, false},
			{"parsed-false-then-true", []string{"compile", "--json=false", "--json", "./src"}, true},
			{"unknown-flag", []string{"compile", "--unknown", "--json"}, true},
			{"unknown-flag-false", []string{"compile", "--unknown", "--json", "--json=false"}, false},
			{"late-help-still-rejected", []string{"compile", "./src", "--help", "--json"}, true},
			{"late-version-still-rejected", []string{"compile", "./src", "--version", "--json"}, true},
			{"version-with-input-rejected", []string{"compile", "--version", "./src", "--json"}, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				status, data, errOut := runBinary(tc.args)
				if status != 2 {
					t.Fatalf("%q: exit=%d stdout=%s stderr=%s", tc.args, status, data, errOut)
				}
				if !tc.json {
					if len(data) != 0 || !strings.HasPrefix(errOut, "input_error:") {
						t.Fatalf("mode incorrectly enabled: stdout=%s stderr=%s", data, errOut)
					}
					return
				}
				e := decode(t, data)
				if errOut != "" || bytes.Count(data, []byte("\n")) != 1 || e.Processing != "input_error" || e.Verdict != nil || e.Failure == nil || e.Failure.Kind != "argument_error" || e.DiagnosticsComplete || e.Coverage != nil || e.Input != nil || len(e.Sources) != 0 || len(e.Diagnostics) != 0 {
					t.Fatalf("bad rejected-input envelope: %s stderr=%s", data, errOut)
				}
				if tc.name == "json-before" {
					before = data
				}
				if tc.name == "json-after" && !bytes.Equal(before, data) {
					t.Fatalf("argument order changed failure envelope: before=%s after=%s", before, data)
				}
			})
		}
	})
	t.Run("concept-original", func(t *testing.T) {
		status, data, errOut := runBinary(arguments(concept))
		e := decode(t, data)
		if status != 1 || errOut != "" || e.Processing != "completed" || *e.Verdict != "invalid" || e.Coverage.Complete || !e.DiagnosticsComplete || len(e.Diagnostics) != 4 || !reflect.DeepEqual(e.Coverage.Reasons, []string{"unsupported", "unverified"}) {
			t.Fatalf("%d %s %s", status, data, errOut)
		}
		text, err := os.ReadFile(concept)
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(text)
		if e.Sources[0].ByteLength != len(text) || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) {
			t.Fatal("original snapshot hash lost")
		}
		byref, y, arity := false, false, false
		for _, f := range e.Diagnostics {
			if f.Code != nil || f.Microsoft != nil || f.Related == nil {
				t.Fatal("invented public/Microsoft evidence or null array")
			}
			switch f.InternalCode {
			case "compile.argument-count":
				arity = true
				start := strings.Index(string(text), "Calculate(10, 20)")
				if f.Kind != "violation" || f.Primary.Start != start || f.Primary.End != start+17 || f.Primary.Display.Start != (point{5, 9}) || len(f.Related) != 1 || f.Related[0].Location.Start != strings.Index(string(text), "Calculate(a") {
					t.Fatalf("arity: %+v", f)
				}
			case "compile.byref-parameter-unverified":
				byref = f.Kind == "unsupported" && f.Primary != nil
			case "compile.value-assignment-unverified":
				y = f.Kind == "unverified" && f.Primary.Start == strings.Index(string(text), "y =") && f.Primary.Display.Start == (point{6, 5})
			}
		}
		if byref || !y || !arity {
			t.Fatal("runtime ByRef storage limitation leaked into static diagnostics, or independent y/arity evidence was lost")
		}
		t.Logf("entry contract concept: exit=%d, diagnostics=%d, bytes=%d, sha256=%s", status, len(e.Diagnostics), len(text), e.Sources[0].SHA256)
	})
	t.Run("ordinary-unknowns", func(t *testing.T) {
		status, data, errOut := runBinary([]string{"compile", "--project", "Experiment", "--module", "Logical=" + ordinary, "--json"})
		e := decode(t, data)
		if status != 3 || errOut != "" || *e.Verdict != "indeterminate" || e.Coverage.Complete || !e.DiagnosticsComplete || e.Failure != nil || e.Input.TargetProfile != nil || e.Input.References != nil || e.Input.Constants != nil || e.Input.Modules[0].AttributesKnownEmpty || e.Input.Modules[0].AttributesOrigin != "unknown" {
			t.Fatalf("%d %s %s", status, data, errOut)
		}
		t.Logf("entry contract ordinary: exit=%d, coverage=%+v", status, e.Coverage)
	})
	t.Run("same-path-distinct-source-metadata", func(t *testing.T) {
		args := arguments(ordinary)
		args = append(args, "--module", "sample="+ordinary)
		status, data, errOut := runBinary(args)
		e := decode(t, data)
		if status != 1 || errOut != "" || len(e.Sources) != 2 || e.Sources[0].ID == e.Sources[1].ID || e.Sources[0].Path != e.Sources[1].Path || e.Sources[0].SHA256 != e.Sources[1].SHA256 {
			t.Fatalf("%d %s %s", status, data, errOut)
		}
		found := false
		for _, f := range e.Diagnostics {
			if f.InternalCode == "compile.duplicate-module" {
				found = true
				if f.Primary != nil || len(f.Related) != 0 {
					t.Fatal("logical metadata names were given invented source positions")
				}
			}
		}
		if !found {
			t.Fatal("duplicate module not reported")
		}
	})
	t.Run("project-structure", func(t *testing.T) {
		for _, tc := range []struct {
			id, name, project, code string
			exit                    int
		}{
			{"C01", "Main", "Demo", "", 3},
			{"PS02-31", strings.Repeat("A", 31), "Demo", "", 3},
			{"PS02-32", strings.Repeat("A", 32), "Demo", "compile.module-name-length", 1},
			{"OL01-255", strings.Repeat("A", 255), "Demo", "compile.module-name-length", 1},
			{"OL01-256", strings.Repeat("A", 256), "Demo", "compile.module-name-length", 1},
			{"OL01-1024", "A" + strings.Repeat("b9_", 341), "Demo", "compile.module-name-length", 1},
			{"OL03-mixed", strings.Repeat("A", 256) + "日", "Demo", "", 3},
			{"OL05-project-only", "Main", strings.Repeat("A", 256), "", 3},
			{"PS03", "dEMO", "Demo", "compile.module-project-name-conflict", 1},
			{"C08", "VBA", "Demo", "", 3},
			{"PS08-project-identity-unknown", "Main", "VBA", "", 3},
		} {
			t.Run(tc.id, func(t *testing.T) {
				status, data, errOut := runBinary([]string{"compile", "--json", "--project", tc.project, "--module", tc.name + "=" + ordinary, "--attributes-known-empty"})
				e := decode(t, data)
				wantVerdict := "indeterminate"
				if tc.exit == 1 {
					wantVerdict = "invalid"
				}
				if status != tc.exit || errOut != "" || e.Processing != "completed" || e.Verdict == nil || *e.Verdict != wantVerdict || e.Coverage.Complete || !e.DiagnosticsComplete || e.Input.References != nil || e.Input.TargetProfile != nil || e.Input.Constants != nil {
					t.Fatalf("exit=%d stdout=%s stderr=%s", status, data, errOut)
				}
				violations, projectGap, referenceGap := 0, false, false
				for _, f := range e.Diagnostics {
					projectGap = projectGap || f.InternalCode == "compile.project-checks-unverified" && f.Kind == "unsupported"
					referenceGap = referenceGap || f.InternalCode == "compile.references-unverified" && f.Kind == "unverified"
					if f.Kind == "violation" {
						violations++
						if f.InternalCode != tc.code || f.Primary != nil || len(f.Related) != 0 || f.Code != nil || f.Microsoft != nil {
							t.Fatalf("unexpected structure evidence: %+v", f)
						}
					}
				}
				if !projectGap || !referenceGap || (tc.code != "" && violations != 1) || (tc.code == "" && violations != 0) {
					t.Fatalf("violations=%d projectGap=%t referenceGap=%t", violations, projectGap, referenceGap)
				}
			})
		}
	})
	t.Run("export-structure-original-name-positions", func(t *testing.T) {
		for _, name := range []string{strings.Repeat("A", 32), strings.Repeat("A", 256), "A" + strings.Repeat("b9_", 341), "dEMO", "Actual"} {
			text := "\ufeffAttribute VB_Name = \"" + name + "\"\r\nOption Explicit\r\nSub Work()\r\nEnd Sub\r\n"
			file := inputFile(t, text)
			args := []string{"compile", "--json", "--project", "Demo", "--standard-export", file}
			code := "compile.module-name-length"
			switch name {
			case "dEMO":
				code = "compile.module-project-name-conflict"
			case "Actual":
				args = append(args, "--standard-export", file)
				code = "compile.duplicate-module"
			}
			status, data, errOut := runBinary(args)
			e := decode(t, data)
			if status != 1 || errOut != "" || e.Verdict == nil || *e.Verdict != "invalid" || e.Coverage.Complete || *e.Input.Modules[0].Name != name || e.Input.Modules[0].AttributesKnownEmpty || e.Input.References != nil {
				t.Fatalf("exit=%d stdout=%s stderr=%s", status, data, errOut)
			}
			found := false
			for _, f := range e.Diagnostics {
				if f.InternalCode != code {
					continue
				}
				found = true
				if f.Kind != "violation" || f.Primary == nil || f.Primary.Start != 24 || f.Primary.End != 24+len(name) || f.Primary.Display.Start != (point{1, 25}) {
					t.Fatalf("export token lost: %+v", f)
				}
				if name == "Actual" {
					if len(e.Sources) != 2 || f.Primary.SourceID != e.Sources[1].ID || len(f.Related) != 1 || f.Related[0].Location.SourceID != e.Sources[0].ID || f.Related[0].Location.Start != 24 || f.Related[0].Location.End != 30 || e.Sources[0].ID == e.Sources[1].ID {
						t.Fatalf("cross-source duplicate evidence lost: %+v", f)
					}
				} else if len(f.Related) != 0 {
					t.Fatalf("metadata related location invented: %+v", f)
				}
			}
			if !found {
				t.Fatalf("missing %s: %s", code, data)
			}
		}
	})
	t.Run("unicode-bom-crlf-and-stable-order", func(t *testing.T) {
		for _, eol := range []string{"\n", "\r\n"} {
			text := strings.ReplaceAll("\ufeff' 日本語😀\nOption Explicit\nSub Work()\nDim x As ExternalType\n\tDim X As Long\nEnd Sub\n", "\n", eol)
			file := inputFile(t, text)
			status, data, errOut := runBinary(arguments(file))
			e := decode(t, data)
			if status != 1 || errOut != "" || e.Sources[0].ByteLength != len(text) || !reflect.DeepEqual(e.Coverage.Reasons, []string{"unsupported", "unverified"}) {
				t.Fatalf("%d %s %s", status, data, errOut)
			}
			var kinds []string
			for _, f := range e.Diagnostics {
				if f.Primary == nil {
					continue
				}
				if f.Primary.SourceID != e.Sources[0].ID || f.Primary.End > len(text) {
					t.Fatal("bad location bounds")
				}
				if f.Primary.Start == strings.Index(text, "ExternalType") {
					kinds = append(kinds, f.Kind)
				}
				if f.InternalCode == "compile.duplicate-local" {
					if f.Primary.Start != strings.Index(text, "X As Long") || f.Primary.Display.Start != (point{5, 6}) || len(f.Related) != 1 || f.Related[0].Location.Start != strings.Index(text, "x As ExternalType") {
						t.Fatalf("bad duplicate locations: %+v", f)
					}
				}
			}
			if !reflect.DeepEqual(kinds, []string{"unsupported", "unverified"}) {
				t.Fatalf("same-site reasons lost: %v", kinds)
			}
			_, again, _ := runBinary(arguments(file))
			if !bytes.Equal(data, again) {
				t.Fatal("non-deterministic JSON")
			}
		}
	})
	t.Run("export-evidence", func(t *testing.T) {
		for _, tc := range []struct{ path, name string }{
			{export, "Actual"},
			{inputFile(t, "Option Explicit\nSub Work()\nEnd Sub\n"), ""},
			{inputFile(t, "Attribute VB_Name = \"Actual\"\nAttribute VendorFlag = True\nOption Explicit\n"), "Actual"},
			{inputFile(t, "Attribute VB_Name = \"One\"\nAttribute VB_Name = \"Two\"\nOption Explicit\n"), ""},
		} {
			status, data, errOut := runBinary([]string{"compile", "--json", "--project", "Experiment", "--standard-export", tc.path})
			e := decode(t, data)
			m := e.Input.Modules[0]
			if status != 3 || errOut != "" || m.AttributesKnownEmpty || m.AttributesOrigin != "unknown" || m.Format != "standard_export" {
				t.Fatalf("%d %s %s", status, data, errOut)
			}
			if tc.name == "" {
				if m.Name != nil || m.NameOrigin != "unknown" {
					t.Fatal("filename invented identity")
				}
			} else if m.Name == nil || *m.Name != tc.name || m.NameOrigin != "limited export read" {
				t.Fatalf("name: %+v", m)
			}
		}
	})
	t.Run("export-bom-crlf-original-positions", func(t *testing.T) {
		text := "\ufeffAttribute VB_Name = \"Actual\"\r\nOption Explicit\r\n' 日本語😀\r\nSub Work()\r\nDim x As Long\r\n\tDim X As Long\r\nEnd Sub\r\n"
		file := inputFile(t, text)
		status, data, errOut := runBinary([]string{"compile", "--json", "--project", "Experiment", "--standard-export", file})
		e := decode(t, data)
		hash := sha256.Sum256([]byte(text))
		if status != 1 || errOut != "" || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) || *e.Input.Modules[0].Name != "Actual" {
			t.Fatalf("%d %s %s", status, data, errOut)
		}
		found := false
		for _, f := range e.Diagnostics {
			if f.InternalCode == "compile.duplicate-local" {
				found = true
				if f.Primary.Start != strings.Index(text, "X As Long") || f.Primary.Display.Start != (point{6, 6}) || len(f.Related) != 1 || f.Related[0].Location.Start != strings.Index(text, "x As Long") {
					t.Fatalf("bad export location: %+v", f)
				}
			}
		}
		if !found {
			t.Fatal("export duplicate lost")
		}
	})
	t.Run("recovery-and-uncertain-logical-identity", func(t *testing.T) {
		file := inputFile(t, "Option Explicit\nSub Work()\n    value =\nEnd Sub\n")
		status, data, errOut := runBinary(arguments(file))
		e := decode(t, data)
		if status != 1 || errOut != "" || *e.Verdict != "invalid" || !slices.ContainsFunc(e.Diagnostics, func(f finding) bool {
			return f.InternalCode == "compile.syntax.missing-let-expression" && f.Kind == "violation"
		}) {
			t.Fatalf("%d %s %s", status, data, errOut)
		}
		missing := false
		for _, f := range e.Diagnostics {
			if f.InternalCode == "parser.recovery.missing" {
				missing = true
				if f.Kind != "unverified" || f.Primary == nil || f.Primary.Start != f.Primary.End {
					t.Fatalf("missing location: %+v", f)
				}
			}
		}
		if !missing {
			t.Fatal("missing-node evidence lost")
		}
		status, data, errOut = runBinary([]string{"compile", "--json", "--project", "Experiment", "--module", "日本語=" + ordinary, "--attributes-known-empty"})
		e = decode(t, data)
		if status != 3 || errOut != "" || e.Processing != "completed" || *e.Input.Modules[0].Name != "日本語" {
			t.Fatalf("uncertain name became entry rejection: %d %s %s", status, data, errOut)
		}
	})
	t.Run("input-errors", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.bas")
		cases := [][]string{
			{"compile", "--json"},
			{"compile", "--bad", "--json"},
			{"compile", "--json", "--project", "P", "--module", "missing-equals"},
			{"compile", "--json", "--project", "P", "--standard-export", export, "--attributes-known-empty"},
			{"compile", "--json", "--project", "P", "--standard-export", export, "--attributes-known-empty=false"},
			{"compile", "--json", "--project", "P", "--standard-export", export, "--module", "M=" + ordinary},
			{"compile", "--json", "--project", "P", "./directory"},
			arguments(missing), arguments(t.TempDir()), arguments(inputFile(t, "\xff")),
			append(arguments(ordinary), "--module", "Other="+missing),
		}
		for _, args := range cases {
			status, data, errOut := runBinary(args)
			e := decode(t, data)
			if status != 2 || errOut != "" || e.Processing != "input_error" || e.Verdict != nil || e.Failure == nil || e.Failure.Position != nil || e.DiagnosticsComplete || e.Coverage != nil || len(e.Diagnostics) != 0 {
				t.Fatalf("%q: %d %s %s", args, status, data, errOut)
			}
			if strings.Contains(args[len(args)-1], "Other=") && (len(e.Sources) != 1 || len(e.Input.Modules) != 2 || e.Input.Modules[1].SourceID != nil) {
				t.Fatal("partial read promoted or snapshots lost")
			}
		}
		status, data, _ := runBinary(arguments(inputFile(t, "\xff")))
		e := decode(t, data)
		if e.Failure.Kind != "encoding_error" || e.Failure.Stage != "read_input" {
			t.Fatalf("encoding: %s", data)
		}
		t.Logf("entry contract input failure: exit=%d, kind=%s", status, e.Failure.Kind)
	})
	t.Run("help-version-and-text", func(t *testing.T) {
		for _, args := range [][]string{{"--help"}, {"--version"}, {"compile", "--help"}, {"compile", "--version"}, {"compile", "--json", "--help"}} {
			status, data, errOut := runBinary(args)
			if status != 0 || errOut != "" || len(data) == 0 || bytes.HasPrefix(data, []byte("{")) {
				t.Fatalf("%q: %d %s %s", args, status, data, errOut)
			}
			t.Logf("entry contract help/version: exit=%d", status)
		}
		status, data, errOut := runBinary([]string{"compile", "--project", "P", "--module", "M=" + ordinary})
		if status != 3 || errOut != "" || !bytes.Contains(data, []byte("indeterminate")) {
			t.Fatalf("text: %d %s %s", status, data, errOut)
		}
		for _, suffix := range [][]string{{"--json=false"}, {"--json=false", "--json"}} {
			status, data, errOut := runBinary(append(arguments(ordinary), suffix...))
			if status != 3 || errOut != "" {
				t.Fatalf("normal input changed: %d %s %s", status, data, errOut)
			}
			if len(suffix) == 1 {
				if bytes.HasPrefix(data, []byte("{")) || !bytes.Contains(data, []byte("indeterminate")) {
					t.Fatalf("explicit false lost: %s", data)
				}
			} else if e := decode(t, data); e.Processing != "completed" || *e.Verdict != "indeterminate" {
				t.Fatalf("final true lost: %s", data)
			}
		}
	})
}
