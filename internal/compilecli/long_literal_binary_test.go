package compilecli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
)

// DL01..07 use both Run and the actual binary; project/body completion stays separate.
func checkDecimalLongContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	t.Helper()
	for _, literal := range []string{"32766", "32767", "32768", "32769", "2147483645", "2147483646", "00032768", "2147483647", "2147483648", "999999999999999999999999", "32768&", "-32768", "&H8000", "&O100000", "(32768)", "32768 + 1"} {
		for _, nl := range []string{"\n", "\r\n"} {
			text := "\ufeff" + strings.ReplaceAll(strings.Replace(bodyExample, "Option Explicit", "Option Explicit ' 日本語😀", 1), "\n", nl)
			text = strings.Replace(text, "x = 1", "X = "+literal, 1)
			path := inputFile(t, text)
			status, data, stderr := runBinary(arguments(path))
			e := decode(t, data)
			if status != 3 || stderr != "" || e.SchemaVersion != 1 || e.Processing != "completed" || *e.Verdict != "indeterminate" || e.Coverage.Complete || !e.DiagnosticsComplete || e.Input.References != nil || e.Input.TargetProfile != nil {
				t.Fatalf("DL07 %s: %d %s %s", literal, status, data, stderr)
			}
			localComplete := literal == "32766" || literal == "32767" || literal == "32768" || literal == "32769" || literal == "2147483645" || literal == "2147483646" || literal == "00032768"
			localGaps := 0
			gapToken := literal
			if literal == "(32768)" || literal == "32768 + 1" {
				gapToken = "32768"
			}
			for _, f := range e.Diagnostics {
				if f.Kind == "violation" || f.Code != nil || f.Microsoft != nil {
					t.Fatalf("DL03 invented invalid/Microsoft evidence: %+v", f)
				}
				if f.InternalCode != "compile.project-checks-unverified" && f.InternalCode != "compile.references-unverified" {
					localGaps++
				}
				if f.InternalCode == "compile.unsupported-literal" && (f.Primary == nil || text[f.Primary.Start:f.Primary.End] != gapToken || f.Primary.Start != strings.Index(text, "X = ")+4+strings.Index(literal, gapToken)) {
					t.Fatalf("DL06 literal gap source lost: %+v", f)
				}
			}
			if (localGaps == 0) != localComplete {
				t.Fatalf("DL02/03 %s local gaps=%d: %s", literal, localGaps, data)
			}
			hash := sha256.Sum256([]byte(text))
			if e.Sources[0].ByteLength != len(text) || e.Sources[0].SHA256 != hex.EncodeToString(hash[:]) || bytes.Count(data, []byte("\n")) != 1 {
				t.Fatal("DL06 original source/hash or JSON framing lost")
			}
			bodyStatus, bodyData, bodyStderr := runBinary(bodyArguments(path))
			b := decodeBody(t, bodyData)
			wantBodyStatus, wantBody := 3, "indeterminate"
			if literal == "32766" || literal == "32767" {
				wantBodyStatus, wantBody = 0, "valid"
			}
			if bodyStatus != wantBodyStatus || bodyStderr != "" || *b.BodyResult.Verdict != wantBody || *b.ProjectResult.Verdict != "indeterminate" || b.ProjectResult.Coverage.Complete || !reflect.DeepEqual(e.Input, b.Input) || !reflect.DeepEqual(e.Sources, b.Sources) || !reflect.DeepEqual(e.Diagnostics, b.ProjectResult.Diagnostics) || !reflect.DeepEqual(e.Coverage, b.ProjectResult.Coverage) {
				t.Fatalf("DL07 %s body/project contract changed: %d %s %s", literal, bodyStatus, bodyData, bodyStderr)
			}
		}
	}
}
