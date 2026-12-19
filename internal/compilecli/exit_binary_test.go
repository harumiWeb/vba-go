package compilecli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Production Run statuses and existing schemas; no executable VBA claim.
func checkExitContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	for _, nl := range []string{"\n", "\r\n"} {
		for _, tc := range []struct {
			id, procedure, statement, end string
			mismatch                      bool
		}{
			{"EX01-sub", "Sub Work()", "eXiT\tSuB", "End Sub", false},
			{"EX01-function", "Function Work() As Long", "Exit Function", "End Function", false},
			{"EX02-sub", "Sub Work()", "Exit Function", "End Sub", true},
			{"EX02-function", "Function Work() As Long", "Exit Sub", "End Function", true},
		} {
			text := "\ufeff" + strings.ReplaceAll("Option Explicit\n' 日本語😀\n"+tc.procedure+"\nDim x As Long\nx = 1\n\t"+tc.statement+" ' trailing\nx = 2\n"+tc.end+"\n", "\n", nl)
			path := inputFile(t, text)
			status, data, stderr := runBinary(arguments(path))
			e := decode(t, data)
			wantStatus, wantVerdict := 3, "indeterminate"
			if tc.mismatch {
				wantStatus, wantVerdict = 1, "invalid"
			}
			hash := sha256.Sum256([]byte(text))
			if status != wantStatus || stderr != "" || e.SchemaVersion != 1 || e.Processing != "completed" || *e.Verdict != wantVerdict || e.Coverage.Complete || !e.DiagnosticsComplete || e.Input.References != nil || e.Input.TargetProfile != nil || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) || e.Sources[0].ByteLength != len(text) || bytes.Count(data, []byte("\n")) != 1 {
				t.Fatalf("%s: %d %s %s", tc.id, status, data, stderr)
			}
			mismatches := 0
			for _, f := range e.Diagnostics {
				if f.Code != nil || f.Microsoft != nil {
					t.Fatal("formal diagnostic/reference evidence invented")
				}
				if f.InternalCode == "compile.unsupported" || f.InternalCode == "compile.exit-context-unverified" {
					t.Fatalf("EX01 supported leaf became gap: %+v", f)
				}
				if f.InternalCode != "compile.exit-procedure-mismatch" {
					continue
				}
				mismatches++
				if f.Kind != "violation" || f.Primary.Start != strings.Index(text, tc.statement) || f.Primary.End != strings.Index(text, tc.statement)+len(tc.statement) || f.Primary.Display.Start != (point{6, 2}) || len(f.Related) != 1 || f.Related[0].Location.Start != strings.Index(text, "Work") || f.Primary.SourceID != f.Related[0].Location.SourceID {
					t.Fatalf("EX02/03 source locations: %+v", f)
				}
			}
			wantMismatches := 0
			if tc.mismatch {
				wantMismatches = 1
			}
			if mismatches != wantMismatches {
				t.Fatalf("EX02 mismatch count %d", mismatches)
			}
			bodyStatus, bodyData, bodyStderr := runBinary(bodyArguments(path))
			b := decodeBody(t, bodyData)
			if bodyStatus != wantStatus || bodyStderr != "" || b.SchemaVersion != 2 || b.BodyResult.Coverage.Complete || *b.BodyResult.Verdict != wantVerdict || !reflect.DeepEqual(b.ProjectResult.Diagnostics, e.Diagnostics) || !reflect.DeepEqual(b.ProjectResult.Coverage, e.Coverage) {
				t.Fatalf("EX07 initial body scope changed: %d %s %s", bodyStatus, bodyData, bodyStderr)
			}
		}
	}
	// Both existing arity violations survive the terminating statement.
	text := "Option Explicit\nSub Work()\nDim x As Long\nx = Calculate(1, 2)\nExit Sub\nx = Calculate(3, 4)\nEnd Sub\nFunction Calculate(ByVal incoming As Long) As Long\nEnd Function\n"
	status, data, stderr := runBinary(arguments(inputFile(t, text)))
	e := decode(t, data)
	count := 0
	for _, f := range e.Diagnostics {
		if f.InternalCode == "compile.argument-count" {
			count++
		}
	}
	if status != 1 || stderr != "" || count != 2 {
		t.Fatalf("EX04 lost static errors: %d %s %s", status, data, stderr)
	}
	for _, statements := range []string{"Const hidden As Long = 1\nExit Function\n", "If True Then\nIf False Then\nExit Function\nEnd If\nEnd If\n", "Exit Property\n", "Exit Sub: Exit Function\n"} {
		status, data, stderr := runBinary(arguments(inputFile(t, "Option Explicit\nSub Work()\n"+statements+"End Sub\n")))
		e := decode(t, data)
		if status != 3 || stderr != "" || *e.Verdict != "indeterminate" || slices.ContainsFunc(e.Diagnostics, func(f finding) bool { return f.Kind == "violation" }) {
			t.Fatalf("EX05/06 uncertainty became invalid: %d %s %s", status, data, stderr)
		}
	}
	t.Log("EX01..07 entry contract: matching/mismatched exits, LF/CRLF/BOM positions, both arity errors, pending contexts and initial body scope checked")
	checkStructuredExitContract(t, runBinary)
	checkForIfContract(t, runBinary)
	checkIndependentExitContract(t, runBinary)
}

func checkIndependentExitContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	for _, function := range []bool{false, true} {
		head, tail, wrong := "Sub Work()\n", "End Sub\n", "Exit Function"
		if function {
			head, tail, wrong = "Function Work() As Long\n", "End Function\n", "Exit Sub"
		}
		for _, before := range []bool{false, true} {
			for _, nl := range []string{"\n", "\r\n"} {
				statements := "If True Then\n\t" + wrong + " ' comment\nElse\n\t" + wrong + "\nEnd If\n"
				unknown := "For i = 1 To 1\nConst hidden As Long = 1\nNext i\n"
				if before {
					statements = unknown + statements
				} else {
					statements += unknown
				}
				text := "\ufeff" + strings.ReplaceAll("Option Explicit\n' 日本語😀\n"+head+"Dim i As Long\n"+statements+"Dim later As Long\nDim LATER As Long\n"+tail, "\n", nl)
				path := inputFile(t, text)
				status, data, stderr := runBinary(arguments(path))
				e := decode(t, data)
				if status != 1 || stderr != "" || e.SchemaVersion != 1 || *e.Verdict != "invalid" || e.Coverage.Complete || !e.DiagnosticsComplete {
					t.Fatalf("IX01/04 v1: %d %s %s", status, data, stderr)
				}
				mismatches, duplicates, bodyGaps := 0, 0, 0
				for _, f := range e.Diagnostics {
					if f.Code != nil || f.Microsoft != nil {
						t.Fatal("formal/reference evidence invented")
					}
					switch f.InternalCode {
					case "compile.exit-context-unverified":
						t.Fatal("known mismatches suppressed")
					case "compile.for-body-unverified":
						bodyGaps++
						if f.Primary.Start != strings.Index(text, "Const") || f.Primary.End != strings.Index(text, "Const")+len("Const hidden As Long = 1") {
							t.Fatal("independent gap location lost")
						}
					case "compile.duplicate-local":
						duplicates++
						if f.Kind != "violation" || f.Primary.Start != strings.Index(text, "LATER") {
							t.Fatal("later violation location lost")
						}
					case "compile.exit-procedure-mismatch":
						start := strings.Index(text, wrong)
						if mismatches == 1 {
							start = strings.LastIndex(text, wrong)
						}
						mismatches++
						if f.Kind != "violation" || f.Primary.Start != start || f.Primary.End != start+len(wrong) || len(f.Related) != 1 || f.Related[0].Location.Start != strings.Index(text, "Work") || f.Primary.SourceID != f.Related[0].Location.SourceID {
							t.Fatalf("IX01 original sites: %+v", f)
						}
					}
				}
				if mismatches != 2 || duplicates != 1 || bodyGaps != 1 {
					t.Fatalf("IX01/04 counts: %d %d %d", mismatches, duplicates, bodyGaps)
				}
				status, data, stderr = runBinary(bodyArguments(path))
				b := decodeBody(t, data)
				if status != 1 || stderr != "" || b.SchemaVersion != 2 || *b.BodyResult.Verdict != "invalid" || b.BodyResult.Coverage.Complete || !reflect.DeepEqual(b.ProjectResult.Diagnostics, e.Diagnostics) || !reflect.DeepEqual(b.ProjectResult.Coverage, e.Coverage) {
					t.Fatalf("IX04 v2: %d %s %s", status, data, stderr)
				}
			}
		}
	}
	t.Log("IX01/04 entry contract: both mismatch directions and If branches before/after unknown For, retained body gaps and later duplicates, LF/CRLF/BOM/Unicode original sites and JSON v1/v2")
}

func checkStructuredExitContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	for _, nl := range []string{"\n", "\r\n"} {
		for _, tc := range []struct {
			id, head, statements, tail, code, statement string
		}{
			{"SX01-if", "Sub Work()", "If False Then\nExit Sub\nElse\nExit Sub\nEnd If", "End Sub", "", ""},
			{"SX01-for", "Function Work() As Long", "Dim i As Long\nFor i = 2 To 1\nExit Function\neXiT\tFoR\ni = 3\nNext i", "End Function", "", ""},
			{"SX02-if", "Sub Work()", "If False Then\n\tExit Function ' comment\nEnd If", "End Sub", "compile.exit-procedure-mismatch", "Exit Function"},
			{"SX02-function", "Function Work() As Long", "If True Then\nElse\n\tExit Sub\nEnd If", "End Function", "compile.exit-procedure-mismatch", "Exit Sub"},
			{"SX02-for-procedure", "Sub Work()", "Dim i As Long\nFor i = 1 To 2\nExit Function\nExit For\nNext i", "End Sub", "compile.exit-procedure-mismatch", "Exit Function"},
			{"SX02-no-loop", "Sub Work()", "If False Then\n\tExit For\nEnd If", "End Sub", "compile.exit-for-without-loop", "Exit For"},
			{"SX02-sibling", "Sub Work()", "Dim i As Long\nFor i = 1 To 2\nNext i\nExit For", "End Sub", "compile.exit-for-without-loop", "Exit For"},
			{"SX03-condition", "Sub Work()", "If unresolved Then\n\tExit Function\nEnd If", "End Sub", "compile.exit-procedure-mismatch", "Exit Function"},
			{"SX03-unknown-loop", "Sub Work()", "Const hidden As Long = 1\nIf True Then\nExit For\nEnd If", "End Sub", "", ""},
			{"SX03-unknown-procedure", "Sub Work()", "If True Then\nExit Function\nElse\nConst hidden As Long = 1\nEnd If", "End Sub", "", ""},
			{"SX06-nested", "Sub Work()", "Dim i As Long\nFor i = 1 To 2\nIf False Then\nIf True Then\nExit For\nEnd If\nEnd If\nNext i", "End Sub", "", ""},
			{"SX06-recovery", "Sub Work()", "If True Then\nExit Function\nx =\nEnd If", "End Sub", "", ""},
		} {
			text := "\ufeff" + strings.ReplaceAll("Option Explicit\n' 日本語😀\n"+tc.head+"\n"+tc.statements+"\n"+tc.tail+"\n", "\n", nl)
			path := inputFile(t, text)
			status, data, stderr := runBinary(arguments(path))
			e := decode(t, data)
			wantStatus, wantVerdict := 3, "indeterminate"
			if tc.code != "" {
				wantStatus, wantVerdict = 1, "invalid"
			}
			hash := sha256.Sum256([]byte(text))
			if status != wantStatus || stderr != "" || e.SchemaVersion != 1 || *e.Verdict != wantVerdict || e.Coverage.Complete || !e.DiagnosticsComplete || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) || e.Sources[0].ByteLength != len(text) || bytes.Count(data, []byte("\n")) != 1 {
				t.Fatalf("%s: %d %s %s", tc.id, status, data, stderr)
			}
			count := 0
			for _, f := range e.Diagnostics {
				if f.Code != nil || f.Microsoft != nil {
					t.Fatal("formal/reference evidence invented")
				}
				if f.Kind != "violation" {
					continue
				}
				count++
				start := strings.Index(text, tc.statement)
				if tc.code == "" || f.InternalCode != tc.code || f.Primary.Start != start || f.Primary.End != start+len(tc.statement) || len(f.Related) != 1 || f.Related[0].Location.Start != strings.Index(text, "Work") || f.Primary.SourceID != f.Related[0].Location.SourceID {
					t.Fatalf("%s sites: %+v", tc.id, f)
				}
			}
			wantCount := 0
			if tc.code != "" {
				wantCount = 1
			}
			if count != wantCount {
				t.Fatalf("%s violation count %d", tc.id, count)
			}
			bodyStatus, bodyData, bodyStderr := runBinary(bodyArguments(path))
			b := decodeBody(t, bodyData)
			if bodyStatus != wantStatus || bodyStderr != "" || b.SchemaVersion != 2 || b.BodyResult.Coverage.Complete || *b.BodyResult.Verdict != wantVerdict || !reflect.DeepEqual(b.ProjectResult.Diagnostics, e.Diagnostics) || !reflect.DeepEqual(b.ProjectResult.Coverage, e.Coverage) {
				t.Fatalf("%s v2: %d %s %s", tc.id, bodyStatus, bodyData, bodyStderr)
			}
		}
	}
	t.Log("SX01..07 entry contract: structured exits, known mismatches versus unknown context, original LF/CRLF/Unicode spans and JSON v1/v2 pending scopes checked")
}
