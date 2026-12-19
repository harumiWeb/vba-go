package compilecli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/compile"
)

// These assertions use the production Run entry and ADR-0003/0004 truth tables.
// Representative direct-binary exit checks remain in TestRealBinaryContract.
func checkBodyContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	t.Run("positions-and-ordinary-proposition", func(t *testing.T) {
		for _, nl := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\ufeff"} {
				for _, literal := range []string{"0", "32767"} {
					text := bom + strings.ReplaceAll(strings.ReplaceAll(strings.TrimSuffix(bodyExample, "\n"), "x = 1", "X = "+literal), "\n", nl)
					text = strings.Replace(text, "Option Explicit", "Option Explicit ' 日本語😀", 1)
					path := inputFile(t, text)
					status, data, stderr := runBinary(bodyArguments(path))
					e := decodeBody(t, data)
					hash := sha256.Sum256([]byte(text))
					if status != 0 || stderr != "" || *e.Verdict != "valid" || *e.BodyResult.Verdict != "valid" || *e.ProjectResult.Verdict != "indeterminate" || !e.Coverage.Complete || !e.BodyResult.Coverage.Complete || e.ProjectResult.Coverage.Complete || !e.DiagnosticsComplete || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) || e.Sources[0].ByteLength != len(text) || e.Input.References != nil || e.Input.TargetProfile != nil || e.Input.Constants != nil {
						t.Fatalf("exit=%d stdout=%s stderr=%s", status, data, stderr)
					}
					ids := []string{"input-context", "source-shape", "declarations", "binding-types", "assignment", "unused-dependencies"}
					if len(e.BodyResult.Coverage.Checks) != 6 || len(e.Coverage.Checks) != 6 || e.ProjectResult.Coverage.Checks != nil {
						t.Fatal("body checks missing or leaked to project")
					}
					for i, c := range e.BodyResult.Coverage.Checks {
						if c.ID != ids[i] || !c.Complete || len(c.Locations) == 0 || c.Reasons == nil || len(c.Reasons) != 0 {
							t.Fatalf("incomplete check: %+v", c)
						}
						for _, p := range c.Locations {
							if p == nil || p.SourceID != e.Sources[0].ID || p.Start < 0 || p.End > len(text) || p.End < p.Start || p.Display.Start != bytePoint(text, p.Start) || p.Display.End != bytePoint(text, p.End) {
								t.Fatalf("bad original check location: %+v", p)
							}
						}
					}
					binding := e.BodyResult.Coverage.Checks[3].Locations
					if binding[0].Start != strings.Index(text, "X =") || binding[0].Display.Start != (point{4, 5}) || binding[1].Start != strings.Index(text, "x As Long") || binding[2].Start != strings.Index(text, "Long") || binding[3].Start != strings.Index(text, literal+nl) {
						t.Fatalf("binding positions: %+v", binding)
					}
					status, ordinaryData, stderr := runBinary(arguments(path))
					ordinary := decode(t, ordinaryData)
					if status != 3 || stderr != "" || *ordinary.Verdict != "indeterminate" || !reflect.DeepEqual(ordinary.Input, e.Input) || !reflect.DeepEqual(ordinary.Sources, e.Sources) || !reflect.DeepEqual(ordinary.Diagnostics, e.ProjectResult.Diagnostics) || !reflect.DeepEqual(ordinary.Coverage, e.ProjectResult.Coverage) || bytes.Contains(ordinaryData, []byte(`"body_result":`)) || bytes.Contains(ordinaryData, []byte(`"project_result":`)) || bytes.Contains(ordinaryData, []byte(`"checks":`)) {
						t.Fatalf("ordinary v1 changed: %s", ordinaryData)
					}
				}
			}
		}
	})
	t.Run("shape-unknown-recovery-and-independent-violations", func(t *testing.T) {
		for _, tc := range []struct {
			name, text, module, project, code string
			attributes                        bool
			exit                              int
			body                              string
		}{
			{"31", bodyExample, strings.Repeat("A", 31), "Demo", "", true, 0, "valid"},
			{"32", bodyExample, strings.Repeat("A", 32), "Demo", "compile.module-name-length", true, 1, "indeterminate"},
			{"module-project", bodyExample, "dEMO", "Demo", "compile.module-project-name-conflict", true, 1, "indeterminate"},
			{"unknown-reference-VBA", bodyExample, "VBA", "Demo", "", true, 0, "valid"},
			{"unknown-project-VBA", bodyExample, "Main", "VBA", "", true, 0, "valid"},
			{"attributes", bodyExample, "Main", "Demo", "", false, 3, "indeterminate"},
			{"unicode-name", bodyExample, "日本語", "Demo", "", true, 3, "indeterminate"},
			{"32768", strings.Replace(bodyExample, "x = 1", "x = 32768", 1), "Main", "Demo", "", true, 3, "indeterminate"},
			{"unknown-y", strings.Replace(bodyExample, "x = 1", "y = 1", 1), "Main", "Demo", "", true, 3, "indeterminate"},
			{"recovery", strings.Replace(bodyExample, "x = 1", "x =", 1), "Main", "Demo", "compile.syntax.missing-let-expression", true, 1, "invalid"},
			{"colon", strings.Replace(bodyExample, "Long\n", "Long: ", 1), "Main", "Demo", "", true, 3, "indeterminate"},
			{"continued", strings.Replace(bodyExample, "As Long", "As _\nLong", 1), "Main", "Demo", "", true, 3, "indeterminate"},
			{"directive", "#If True Then\n" + bodyExample + "#End If\n", "Main", "Demo", "", true, 3, "indeterminate"},
			{"extra", bodyExample + "Public Sub Other()\nEnd Sub\n", "Main", "Demo", "", true, 3, "indeterminate"},
			{"duplicate-and-unknown", strings.Replace(bodyExample, "Dim x As Long", "Dim x As ExternalType\nDim X As Long", 1), "Main", "Demo", "compile.duplicate-local", true, 1, "invalid"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				args := []string{"compile", "--scope", compile.StandardModuleBodyScope, "--json", "--project", tc.project, "--module", tc.module + "=" + inputFile(t, tc.text)}
				if tc.attributes {
					args = append(args, "--attributes-known-empty")
				}
				status, data, stderr := runBinary(args)
				e := decodeBody(t, data)
				want := tc.body
				if tc.code != "" {
					want = "invalid"
				}
				if status != tc.exit || stderr != "" || *e.Verdict != want || *e.BodyResult.Verdict != tc.body || e.Input.References != nil || !e.DiagnosticsComplete || e.ProjectResult.Coverage.Complete || !slices.Equal(e.ProjectResult.Coverage.Reasons, []string{"unsupported", "unverified"}) {
					t.Fatalf("exit=%d %s %s", status, data, stderr)
				}
				if tc.code != "" && !slices.ContainsFunc(e.Diagnostics, func(f finding) bool { return f.Kind == "violation" && f.InternalCode == tc.code }) {
					t.Fatalf("independent violation lost: %s", data)
				}
				if tc.name == "duplicate-and-unknown" {
					f := e.BodyResult.Diagnostics[slices.IndexFunc(e.BodyResult.Diagnostics, func(f finding) bool { return f.InternalCode == tc.code })]
					if f.Primary.Start != strings.Index(tc.text, "X As Long") || len(f.Related) != 1 || f.Related[0].Location.Start != strings.Index(tc.text, "x As ExternalType") || len(e.BodyResult.Coverage.Reasons) == 0 {
						t.Fatalf("body violation/gaps/sites lost: %+v", f)
					}
				}
				if tc.name == "recovery" && !slices.ContainsFunc(e.BodyResult.Diagnostics, func(f finding) bool {
					return f.InternalCode == "parser.recovery.missing" && f.Kind == "unverified" && f.Primary != nil && f.Primary.Start == f.Primary.End
				}) {
					t.Fatal("zero width recovery lost")
				}
			})
		}
	})
	t.Run("multiple-and-export-origins", func(t *testing.T) {
		path := inputFile(t, bodyExample)
		for _, same := range []bool{false, true} {
			name := "Other"
			want := 3
			if same {
				name = "sAMPLE"
				want = 1
			}
			status, data, stderr := runBinary(append(bodyArguments(path), "--module", name+"="+path))
			e := decodeBody(t, data)
			if status != want || stderr != "" || *e.BodyResult.Verdict != "indeterminate" || e.Sources[0].ID == e.Sources[1].ID || e.Sources[0].SHA256 != e.Sources[1].SHA256 || len(e.Input.Modules) != 2 {
				t.Fatalf("%d %s %s", status, data, stderr)
			}
			if same && !slices.ContainsFunc(e.ProjectResult.Diagnostics, func(f finding) bool {
				return f.InternalCode == "compile.duplicate-module" && f.Primary == nil && len(f.Related) == 0
			}) {
				t.Fatal("logical metadata gained invented location")
			}
		}
		text := "\ufeffAttribute VB_Name = \"Actual\"\r\n" + strings.ReplaceAll(bodyExample, "\n", "\r\n")
		path = inputFile(t, text)
		for _, duplicate := range []bool{false, true} {
			args := []string{"compile", "--scope", compile.StandardModuleBodyScope, "--json", "--project", "Demo", "--standard-export", path}
			want := 3
			if duplicate {
				args = append(args, "--standard-export", path)
				want = 1
			}
			status, data, stderr := runBinary(args)
			e := decodeBody(t, data)
			if status != want || stderr != "" || *e.BodyResult.Verdict != "indeterminate" || *e.Input.Modules[0].Name != "Actual" || !slices.Equal(e.BodyResult.Coverage.Reasons, []string{"unsupported", "unverified"}) {
				t.Fatalf("%d %s %s", status, data, stderr)
			}
			if duplicate {
				index := slices.IndexFunc(e.ProjectResult.Diagnostics, func(f finding) bool { return f.InternalCode == "compile.duplicate-module" })
				if index < 0 {
					t.Fatal("missing duplicate export")
				}
				f := e.ProjectResult.Diagnostics[index]
				if f.Primary.Start != 24 || f.Primary.End != 30 || f.Primary.SourceID != e.Sources[1].ID || len(f.Related) != 1 || f.Related[0].Location.SourceID != e.Sources[0].ID || f.Related[0].Location.Start != 24 {
					t.Fatalf("original export sites lost: %+v", f)
				}
			}
		}
	})
	t.Run("arguments-errors-help-version-text", func(t *testing.T) {
		path := inputFile(t, bodyExample)
		for _, args := range [][]string{
			{"compile", "--scope=unknown", "--json"}, {"compile", "--scope=", "--json"}, {"compile", "--scope", "--json"},
		} {
			status, data, stderr := runBinary(args)
			if status != 2 {
				t.Fatalf("%d %s %s", status, data, stderr)
			}
			if args[len(args)-2] == "--scope" {
				if len(data) != 0 {
					t.Fatal("scope value became JSON flag")
				}
				continue
			}
			e := decode(t, data)
			if e.Failure.Kind != "argument_error" || e.Verdict != nil {
				t.Fatalf("%s", data)
			}
		}
		for _, args := range [][]string{
			{"compile", "--scope", compile.StandardModuleBodyScope, "--json"},
			append(bodyArguments(path), "extra"),
			{"compile", "./src", "--scope", compile.StandardModuleBodyScope, "--json"},
			append(bodyArguments(path), "--module", "Other=missing-file.bas"),
			bodyArguments(inputFile(t, "\xff")),
			bodyArguments(t.TempDir()),
			append(bodyArguments(path), "--bad"),
			append(bodyArguments(path), "--standard-export", path),
		} {
			status, data, stderr := runBinary(args)
			e := decodeBody(t, data)
			if status != 2 || stderr != "" || e.Processing != "input_error" || e.Verdict != nil || e.BodyResult.Verdict != nil || e.ProjectResult.Verdict != nil || e.Coverage != nil || e.DiagnosticsComplete || e.Failure.Position != nil {
				t.Fatalf("%q: %d %s %s", args, status, data, stderr)
			}
		}
		for _, args := range [][]string{
			{"compile", "--scope", compile.StandardModuleBodyScope, "--json", "--help"},
			{"compile", "--help", "--scope", compile.StandardModuleBodyScope, "--json"},
			{"compile", "--version"},
		} {
			status, data, stderr := runBinary(args)
			if status != 0 || stderr != "" || bytes.HasPrefix(data, []byte("{")) {
				t.Fatalf("%d %s %s", status, data, stderr)
			}
		}
		for _, tc := range []struct {
			args   []string
			json   bool
			status int
		}{
			{append(bodyArguments(path), "--json=false"), false, 0},
			{append(bodyArguments(path), "--json=false", "--json"), true, 0},
			{append(bodyArguments(path), "--scope="+compile.StandardModuleBodyScope), true, 0},
			{append(bodyArguments(path), "--version"), true, 2},
			{[]string{"compile", "./src", "--scope", "--json"}, false, 2},
			{[]string{"compile", "./src", "--scope=--json"}, false, 2},
			{[]string{"compile", "./src", "--", "--scope", compile.StandardModuleBodyScope, "--json"}, false, 2},
			{[]string{"compile", "./src", "--json", "--scope", compile.StandardModuleBodyScope, "--json=false"}, false, 2},
			{[]string{"compile", "--json=false", "./src", "--scope", compile.StandardModuleBodyScope, "--json"}, true, 2},
		} {
			status, data, stderr := runBinary(tc.args)
			if status != tc.status {
				t.Fatalf("%q: %d %s %s", tc.args, status, data, stderr)
			}
			if tc.json {
				decodeBody(t, data)
			} else if bytes.HasPrefix(data, []byte("{")) {
				t.Fatalf("false mode became JSON: %s", data)
			}
			if status == 0 && !tc.json && (!bytes.Contains(data, []byte(compile.StandardModuleBodyScope)) || !bytes.Contains(data, []byte("indeterminate")) || !bytes.Contains(data, []byte("unused-dependencies")) || !bytes.Contains(data, []byte("unsupported"))) {
				t.Fatalf("body/project text missing: %s", data)
			}
		}
	})
}
