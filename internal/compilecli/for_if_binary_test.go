package compilecli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
)

func checkForIfContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	for _, nl := range []string{"\n", "\r\n"} {
		for _, tc := range []struct {
			id, head, statements, tail, extra string
			violations                        map[string]int
			complete                          bool // Local module facts only; project/body remain pending.
		}{
			{"FI01-comparison", "Sub Work()", "For i = 2 To 1\nIf i > 0 Then\neXiT\tFoR\ni = i + 1\nElse\nExit Sub\ni = 2\nEnd If\ni = 3\nNext I\ni = 4", "End Sub", "", nil, true},
			{"FI02-function", "Function Work() As Long", "For i = 1 To 2\nIf i > 0 Then\nExit Function\nWork = i\nElse\nExit For\nWork = i + 1\nEnd If\nNext i", "End Function", "", nil, true},
			{"FI03-condition", "Sub Work()", "For i = 1 To 2\nIf unresolved Then\nExit For\nElse\nExit Sub\nEnd If\nNext i", "End Sub", "", nil, false},
			{"FI04-mismatch", "Sub Work()", "For i = 2 To 1\nIf unresolved Then\nExit Function\nElse\nExit Function\nEnd If\nNext j", "End Sub", "", map[string]int{"compile.exit-procedure-mismatch": 2, "compile.for-next-mismatch": 1}, false},
			{"FI04-inverse", "Function Work() As Long", "For i = 2 To 1\nIf False Then\nExit Sub\nElse\nExit Sub\nEnd If\nNext i", "End Function", "", map[string]int{"compile.exit-procedure-mismatch": 2}, true},
			{"FI04-following", "Sub Work()", "For i = 1 To 2\nIf True Then\nExit For\nEnd If\nNext i\nExit For", "End Sub", "", map[string]int{"compile.exit-for-without-loop": 1}, true},
			{"FI04-arity", "Sub Work()", "For i = 2 To 1\nIf unresolved Then\nExit For\ni = Calc(1, 2)\nElse\nExit Sub\ni = Calc(3, 4)\nEnd If\ni = Calc(5, 6)\nNext i\ni = Calc(7, 8)", "End Sub", "Function Calc(ByVal x As Long) As Long\nEnd Function\n", map[string]int{"compile.argument-count": 4}, false},
			{"FI05-declaration", "Sub Work()", "For i = 1 To 2\nIf unresolved Then\nExit Function\nElse\nConst hidden As Long = 1\nEnd If\nNext j", "End Sub", "", nil, false},
			{"FI05-recovery", "Sub Work()", "For i = 1 To 2\nIf True Then\nExit Function\nx =\nEnd If\nNext i", "End Sub", "", nil, false},
			{"FI06-deeper", "Sub Work()", "For i = 1 To 2\nIf True Then\nIf False Then\nExit For\nEnd If\nEnd If\nNext i", "End Sub", "", nil, false},
			{"FI06-inverse", "Sub Work()", "If True Then\nFor i = 1 To 2\nExit For\nNext i\nEnd If", "End Sub", "", nil, false},
			{"FI06-double-loop", "Sub Work()", "For i = 1 To 2\nFor j = 1 To 2\nIf True Then\nExit For\nEnd If\nNext j\nNext i", "End Sub", "", nil, false},
		} {
			text := "\ufeff" + strings.ReplaceAll("Option Explicit\n' 日本語😀\n"+tc.head+"\nDim i As Long\nDim j As Long\n"+tc.statements+"\n"+tc.tail+"\n"+tc.extra, "\n", nl)
			path := inputFile(t, text)
			status, data, stderr := runBinary(arguments(path))
			e := decode(t, data)
			wantStatus, wantVerdict := 3, "indeterminate"
			if len(tc.violations) > 0 {
				wantStatus, wantVerdict = 1, "invalid"
			}
			hash := sha256.Sum256([]byte(text))
			if status != wantStatus || stderr != "" || e.SchemaVersion != 1 || e.Processing != "completed" || *e.Verdict != wantVerdict || e.Coverage.Complete || !e.DiagnosticsComplete || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) || e.Sources[0].ByteLength != len(text) || bytes.Count(data, []byte("\n")) != 1 {
				t.Fatalf("%s: %d %s %s", tc.id, status, data, stderr)
			}
			counts := map[string]int{}
			projectGaps := 0
			for _, f := range e.Diagnostics {
				if f.Code != nil || f.Microsoft != nil {
					t.Fatal("formal/Microsoft evidence invented")
				}
				if f.Kind != "violation" {
					if f.InternalCode == "compile.project-checks-unverified" || f.InternalCode == "compile.references-unverified" {
						projectGaps++
					} else if tc.complete {
						t.Fatalf("%s unsupported local gap: %+v", tc.id, f)
					}
					continue
				}
				counts[f.InternalCode]++
				if f.Primary == nil || len(f.Related) != 1 || f.Primary.SourceID != f.Related[0].Location.SourceID {
					t.Fatalf("%s sites: %+v", tc.id, f)
				}
				start, end := f.Primary.Start, f.Primary.End
				previous := f.Related[0].Location
				switch f.InternalCode {
				case "compile.exit-procedure-mismatch":
					word := "Exit Function"
					if strings.HasPrefix(tc.head, "Function") {
						word = "Exit Sub"
					}
					if text[start:end] != word || previous.Start != strings.Index(text, "Work") {
						t.Fatal("procedure mismatch locations lost")
					}
				case "compile.exit-for-without-loop":
					if start != strings.LastIndex(text, "Exit For") || text[start:end] != "Exit For" || previous.Start != strings.Index(text, "Work") {
						t.Fatal("sibling loop treated as enclosing")
					}
				case "compile.for-next-mismatch":
					if start != strings.Index(text, "Next j")+5 || text[start:end] != "j" || previous.Start != strings.Index(text, "For i")+4 {
						t.Fatal("Next sites lost")
					}
				case "compile.argument-count":
					if !strings.HasPrefix(text[start:end], "Calc(") || previous.Start != strings.Index(text, "Function Calc")+9 {
						t.Fatal("arity sites lost")
					}
				default:
					t.Fatalf("unexpected violation: %+v", f)
				}
				line := strings.Count(text[:start], "\n") + 1
				column := start - strings.LastIndex(text[:start], "\n")
				if f.Primary.Display.Start != (point{line, column}) {
					t.Fatal("LF/CRLF display position lost")
				}
			}
			if projectGaps != 2 || len(counts) != len(tc.violations) {
				t.Fatalf("%s counts=%v project=%d", tc.id, counts, projectGaps)
			}
			for code, n := range tc.violations {
				if counts[code] != n {
					t.Fatalf("%s lost diagnostics: %v", tc.id, counts)
				}
			}
			bodyStatus, bodyData, bodyStderr := runBinary(bodyArguments(path))
			b := decodeBody(t, bodyData)
			if bodyStatus != wantStatus || bodyStderr != "" || b.SchemaVersion != 2 || b.BodyResult.Coverage.Complete || *b.BodyResult.Verdict != wantVerdict || len(b.BodyResult.Coverage.Checks) != 6 || !reflect.DeepEqual(b.ProjectResult.Diagnostics, e.Diagnostics) || !reflect.DeepEqual(b.ProjectResult.Coverage, e.Coverage) {
				t.Fatalf("%s v2: %d %s %s", tc.id, bodyStatus, bodyData, bodyStderr)
			}
		}
	}
	t.Log("FI01..08 entry contract: 12 cases x LF/CRLF x JSON v1/v2; original sites, both branches and post-Exit diagnostics; project/body remain pending")
}
