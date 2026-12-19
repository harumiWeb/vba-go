package compilecli

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
)

// ST01..08 expectations precede these tests in m1-string-line-end-study.md.
// Recovery does not prove a syntax violation; an independent semantic error
// still wins the verdict. Both JSON contracts are exercised through Run.
func checkStringLineEndContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	wrap := func(s string) string {
		return "Option Explicit\nSub Work()\nDim s As String\n" + s + "End Sub\n"
	}
	for _, tc := range []struct {
		id, text string
		semantic bool
	}{
		{"ST01-flat", wrap("s = \"open\n"), false},
		{"ST02-eof", "Option Explicit\nSub Work()\nDim s As String\ns = \"open", false},
		{"ST02-quote-pair", wrap("s = \"open\"\"\n"), false},
		{"ST03-apostrophe", wrap("' s = \"open\ns = \"closed\"\n"), false},
		{"ST03-rem", wrap("Rem s = \"open\ns = \"closed\"\n"), false},
		{"ST03-continued-comment", wrap("' continued _\ns = \"open\ns = \"closed\"\n"), false},
		{"ST04-date", wrap("s = #1/1/2000# ' \"open\n"), false},
		{"ST04-date-token-quote", wrap("s = #1/\"open/2000#\n"), false},
		{"ST04-bracket-token-quote", wrap("s = [a\"open]\n"), false},
		{"ST04-other-token", wrap("s = 1 ' \"open\n"), false},
		{"ST04-colon", wrap("s = \"closed\": s = \"open\n"), false},
		{"ST04-continuation", wrap("s = _\n\"open\n"), false},
		{"ST04-string-underscore", wrap("s = \"open _\n"), false},
		{"ST05-excluded", wrap("#If False Then\ns = \"open\n#Else\ns = \"closed\"\n#End If\n"), false},
		{"ST05-unknown", wrap("#If UnknownFlag Then\ns = \"open\n#End If\n"), false},
		{"ST05-included", wrap("#If True Then\ns = \"open\n#End If\n"), false},
		{"ST06-next-literal", wrap("s = \"open\ns = \"closed\"\n"), false},
		{"ST06-missing-end", strings.TrimSuffix(wrap("s = \"open\n"), "End Sub\n"), false},
		{"ST07-independent", wrap("s = \"open\n") + "Sub Other()\nDim x As Long\nDim X As Long\nEnd Sub\n", true},
		{"ST08-closed", wrap("s = \"closed\"\n"), false},
		{"ST08-empty", wrap("s = \"\"\n"), false},
		{"ST08-escaped", wrap("s = \"a\"\"b\"\n"), false},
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
						if tc.semantic {
							wantStatus, wantVerdict = 1, "invalid"
						}
						hash := sha256.Sum256([]byte(text))
						if status != wantStatus || stderr != "" || e.Processing != "completed" || e.Verdict == nil || *e.Verdict != wantVerdict || e.Coverage.Complete || !e.DiagnosticsComplete || len(e.Sources) != 1 || e.Sources[0].ByteLength != len(text) || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) {
							t.Fatalf("%d %s %s", status, data, stderr)
						}
						project := e.Diagnostics
						if body {
							if e.SchemaVersion != 2 || e.BodyResult == nil || e.ProjectResult == nil || e.BodyResult.Coverage.Complete || len(e.BodyResult.Coverage.Checks) != 6 {
								t.Fatalf("body scope changed: %s", data)
							}
							project = e.ProjectResult.Diagnostics
						} else if e.SchemaVersion != 1 || e.BodyResult != nil || e.ProjectResult != nil {
							t.Fatalf("v1 contract changed: %s", data)
						}
						for _, kind := range []string{"unsupported", "unverified"} {
							if !slices.ContainsFunc(project, func(f finding) bool { return f.Kind == kind }) {
								t.Fatalf("project gap lost: %s", data)
							}
						}
						violations := 0
						for _, f := range e.Diagnostics {
							if f.Code != nil || f.Microsoft != nil {
								t.Fatal("invented public ID or Microsoft observation")
							}
							if p := f.Primary; p != nil {
								if p.SourceID != e.Sources[0].ID || p.Start < 0 || p.End < p.Start || p.End > len(text) || p.Display.Start != bytePoint(text, p.Start) || p.Display.End != bytePoint(text, p.End) {
									t.Fatalf("original source location lost: %+v", p)
								}
							}
							if f.Kind == "violation" {
								violations++
								if !tc.semantic || f.InternalCode != "compile.duplicate-local" || f.Primary == nil || text[f.Primary.Start:f.Primary.End] != "X" || len(f.Related) != 1 {
									t.Fatalf("unexpected violation: %+v", f)
								}
							}
						}
						wantViolations := 1
						if body {
							// ADR-0004 preserves the shared fact in both propositions
							// and therefore twice in their aggregate diagnostics.
							wantViolations = 2
							for _, result := range []*scopedResult{e.BodyResult, e.ProjectResult} {
								count := 0
								for _, f := range result.Diagnostics {
									if f.Kind == "violation" {
										count++
									}
								}
								if tc.semantic && (*result.Verdict != "invalid" || count != 1) {
									t.Fatalf("shared semantic fact lost: %s", data)
								}
							}
						}
						if tc.semantic && violations != wantViolations {
							t.Fatalf("independent semantic violation lost: %s", data)
						}
						if tc.id == "ST01-flat" && !slices.ContainsFunc(e.Diagnostics, func(f finding) bool {
							return f.InternalCode == "parser.recovery.error" && f.Kind == "unverified" && f.Primary != nil && text[f.Primary.Start:f.Primary.End] == `s = "open`
						}) {
							t.Fatalf("recovery evidence lost: %s", data)
						}
					}
				})
			}
		}
	}
}
