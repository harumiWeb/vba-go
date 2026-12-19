package compilecli

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
)

func checkMissingLetContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Run("IL05-multiple-source-identity", func(t *testing.T) {
		text := "\ufeff' 日本語😀\r\nOption Explicit\r\nSub Work()\r\nx =\r\nEnd Sub\r\n"
		path := inputFile(t, text)
		for _, body := range []bool{false, true} {
			args := arguments(path)
			if body {
				args = bodyArguments(path)
			}
			args = append(args, "--module", "Aux="+path)
			status, data, stderr := runBinary(args)
			var e envelope
			if body {
				e = decodeBody(t, data)
			} else {
				e = decode(t, data)
			}
			if status != 1 || stderr != "" || *e.Verdict != "invalid" || len(e.Sources) != 2 || e.Sources[0].ID == e.Sources[1].ID || e.Sources[0].SHA256 != e.Sources[1].SHA256 || e.Coverage.Complete {
				t.Fatalf("source identity/verdict lost: %d %s %s", status, data, stderr)
			}
			groups := [][]finding{e.Diagnostics}
			if body {
				groups = [][]finding{e.ProjectResult.Diagnostics, e.BodyResult.Diagnostics}
				if len(e.BodyResult.Coverage.Checks) != 6 || e.BodyResult.Coverage.Complete {
					t.Fatalf("body scope changed: %s", data)
				}
			}
			want := strings.Index(text, "x =") + len("x =")
			for _, fs := range groups {
				for _, src := range e.Sources {
					count := 0
					for _, f := range fs {
						if f.InternalCode == "compile.syntax.missing-let-expression" && f.Primary != nil && f.Primary.SourceID == src.ID {
							count++
							p := f.Primary
							if f.Kind != "violation" || f.Code != nil || f.Microsoft != nil || p.Start != want || p.End != want || p.Display.Start != bytePoint(text, want) {
								t.Fatalf("original fact location lost: %+v", f)
							}
						}
					}
					if count != 1 {
						t.Fatalf("source %s has %d syntax facts: %s", src.ID, count, data)
					}
				}
			}
		}
	})
	wrap := func(body string) string {
		return "Option Explicit\nPublic Sub Work()\nDim x As Long\n" + body + "End Sub\n"
	}
	for _, tc := range []struct {
		id, text         string
		syntax, semantic bool
	}{
		{"LE01-flat", wrap("Let x =\n"), true, false},
		{"LE01-spaces", wrap("  lEt\tx\t= \t\n"), true, false},
		{"LE01-following", wrap("Let x =\nx = 1\n"), true, false},
		{"LE02-ordinary-positive", wrap("x = 1\n"), false, false},
		{"LE02-let-positive", wrap("Let x = 1\n"), false, false},
		{"LE02-unary", wrap("Let x = -1\n"), false, false},
		{"LE02-name", wrap("Let x = x\n"), false, false},
		{"LE02-group", wrap("Let x = (1)\n"), false, false},
		{"LE02-string", wrap("Let x = \"open\n"), false, false},
		{"LE02-date", wrap("Let x = #1/1/2000#\n"), false, false},
		{"IL01-implicit", wrap("x =\n"), true, false},
		{"IL01-undeclared", "Option Explicit\nSub Work()\nx =\nEnd Sub\n", true, false},
		{"IL01-later-declaration", "Option Explicit\nSub Work()\nx =\nDim x As Long\nEnd Sub\n", true, false},
		{"IL01-no-explicit", "Sub Work()\nx =\nEnd Sub\n", true, false},
		{"IL01-implicit-spaces", wrap(" \tSomeName\t= \t\n"), true, false},
		{"IL02-comparison", wrap("Foo x =\n"), false, false},
		{"IL02-named", wrap("Foo x:=\n"), false, false},
		{"IL02-initializer", wrap("Dim y As Long =\n"), false, false},
		{"IL02-ambiguous", wrap("x ==\n"), false, false},
		{"IL03-implicit-comment", wrap("x = ' comment\n"), false, false},
		{"IL03-implicit-colon", wrap("y = 1: x =\n"), false, false},
		{"IL03-implicit-continuation", wrap("x = _\n1\n"), false, false},
		{"IL03-implicit-comment-continuation", wrap("' continued _\nx =\n"), false, false},
		{"IL03-implicit-rem-continuation", wrap("Rem continued _\nx =\n"), false, false},
		{"IL03-implicit-eof", "Option Explicit\nSub Work()\nx =", false, false},
		{"IL03-implicit-bare-cr", wrap("x =\r"), false, false},
		{"IL03-implicit-u2028", wrap("x =\u2028"), false, false},
		{"IL03-implicit-u2029", wrap("x =\u2029"), false, false},
		{"IL03-implicit-eom", wrap("x =\x19\n"), false, false},
		{"IL03-implicit-selected", wrap("#If True Then\nx =\n#End If\n"), false, false},
		{"IL03-implicit-excluded", wrap("#If False Then\nx =\n#End If\n"), false, false},
		{"IL03-implicit-unknown", wrap("#If Flag Then\nx =\n#End If\n"), false, false},
		{"IL04-implicit-independent", wrap("x =\n") + "Sub Other()\nDim y As Long\nDim Y As Long\nDim z As UnknownType\nEnd Sub\n", true, true},
		{"IL04-implicit-pending-with-semantic", wrap("x = ' comment\n") + "Sub Other()\nDim y As Long\nDim Y As Long\nEnd Sub\n", false, true},
		{"LE03-comment", wrap("Let x = ' comment\n"), false, false},
		{"LE03-quoted", wrap("' Let x =\nx = 1\n"), false, false},
		{"LE03-colon", wrap("Let x = : x = 1\n"), false, false},
		{"LE03-continuation", wrap("Let x = _\n1\n"), false, false},
		{"LE03-comment-continuation", wrap("' continued _\nLet x =\n"), false, false},
		{"LE03-rem-continuation", wrap("Rem continued _\nLet x =\n"), false, false},
		{"LE03-eof", "Option Explicit\nSub Work()\nLet x =", false, false},
		{"LE03-missing-end", "Option Explicit\nSub Work()\nLet x =\n", false, false},
		{"LE04-excluded", wrap("#If False Then\nLet x =\n#End If\n"), false, false},
		{"LE04-selected", wrap("#If True Then\nLet x =\n#End If\n"), false, false},
		{"LE04-unknown", wrap("#If Flag Then\nLet x =\n#End If\n"), false, false},
		{"LE05-independent", wrap("Let x =\n") + "Sub Other()\nDim y As Long\nDim Y As Long\nDim z As UnknownType\nEnd Sub\n", true, true},
		{"LE05-pending-with-semantic", wrap("Let x = ' comment\n") + "Sub Other()\nDim y As Long\nDim Y As Long\nEnd Sub\n", false, true},
	} {
		for _, nl := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\ufeff"} {
				t.Run(tc.id+nl+bom, func(t *testing.T) {
					text := bom + strings.ReplaceAll("' 日本語😀\n"+tc.text, "\n", nl)
					path := inputFile(t, text)
					for _, body := range []bool{false, true} {
						args := arguments(path)
						if body {
							args = bodyArguments(path)
						}
						status, data, stderr := runBinary(args)
						var e envelope
						if body {
							e = decodeBody(t, data)
						} else {
							e = decode(t, data)
						}
						wantStatus, wantVerdict := 3, "indeterminate"
						if tc.syntax || tc.semantic {
							wantStatus, wantVerdict = 1, "invalid"
						}
						if body && (tc.id == "LE02-ordinary-positive" || tc.id == "LE03-quoted") {
							wantStatus, wantVerdict = 0, "valid"
						}
						hash := sha256.Sum256([]byte(text))
						if status != wantStatus || stderr != "" || e.Processing != "completed" || e.Verdict == nil || *e.Verdict != wantVerdict || !e.DiagnosticsComplete || len(e.Sources) != 1 || e.Sources[0].ByteLength != len(text) || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) {
							t.Fatalf("%d %s %s", status, data, stderr)
						}
						project := e.Diagnostics
						groups := [][]finding{project}
						if body {
							if e.SchemaVersion != 2 || e.BodyResult == nil || e.ProjectResult == nil || len(e.BodyResult.Coverage.Checks) != 6 {
								t.Fatalf("v2 scope lost: %s", data)
							}
							project = e.ProjectResult.Diagnostics
							groups = [][]finding{project, e.BodyResult.Diagnostics}
						} else if e.SchemaVersion != 1 || e.BodyResult != nil || e.ProjectResult != nil {
							t.Fatalf("v1 changed: %s", data)
						}
						for _, kind := range []string{"unsupported", "unverified"} {
							if !slices.ContainsFunc(project, func(f finding) bool { return f.Kind == kind }) {
								t.Fatalf("project gap lost: %s", data)
							}
						}
						for _, fs := range groups {
							count, semantic := 0, 0
							for _, f := range fs {
								if f.Code != nil || f.Microsoft != nil {
									t.Fatal("invented formal ID or Microsoft evidence")
								}
								if p := f.Primary; p != nil && (p.SourceID != e.Sources[0].ID || p.Start < 0 || p.End < p.Start || p.End > len(text) || p.Display.Start != bytePoint(text, p.Start) || p.Display.End != bytePoint(text, p.End)) {
									t.Fatalf("original location lost: %+v", p)
								}
								if f.Kind != "violation" {
									continue
								}
								switch f.InternalCode {
								case "compile.syntax.missing-let-expression":
									count++
									p := f.Primary
									if !tc.syntax || p == nil || p.Start != p.End || p.Start == 0 || text[p.Start-1] != '=' || !strings.HasPrefix(f.Message, "Syntax violation:") || len(f.Related) != 0 {
										t.Fatalf("incorrect syntax evidence: %+v", f)
									}
									if !slices.ContainsFunc(project, func(g finding) bool {
										return g.InternalCode == "parser.recovery.missing" && g.Kind == "unverified" && g.Primary != nil && *g.Primary == *p
									}) {
										t.Fatalf("same-site recovery lost: %s", data)
									}
								case "compile.duplicate-local":
									semantic++
									if !tc.semantic || f.Primary == nil || text[f.Primary.Start:f.Primary.End] != "Y" || len(f.Related) != 1 {
										t.Fatalf("semantic evidence lost: %+v", f)
									}
								default:
									t.Fatalf("unexpected violation: %+v", f)
								}
							}
							if (count == 1) != tc.syntax || count > 1 || (semantic == 1) != tc.semantic || semantic > 1 {
								t.Fatalf("syntax %d semantic %d: %s", count, semantic, data)
							}
						}
						if (tc.syntax || tc.semantic) && e.Coverage.Complete {
							t.Fatalf("gaps turned complete: %s", data)
						}
					}
				})
			}
		}
	}
}
