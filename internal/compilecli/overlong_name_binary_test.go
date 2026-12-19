package compilecli

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func checkOverlongNameContract(t *testing.T, runBinary func([]string) (int, []byte, string)) {
	name := strings.Repeat("A", 256)
	for _, newline := range []string{"\n", "\r\n"} {
		for _, bom := range []string{"", "\ufeff"} {
			for _, export := range []bool{false, true} {
				text := "Option Explicit" + newline + "Sub Work()" + newline + "End Sub" + newline
				if export {
					text = "Attribute VB_Name = \"" + name + "\"" + newline + text
				}
				text = bom + text
				path := inputFile(t, text)
				args := []string{"compile", "--json", "--project", name}
				if export {
					args = append(args, "--standard-export", path, "--standard-export", path)
				} else {
					args = append(args, "--module", name+"="+path, "--module", name+"="+path)
				}
				status, data, stderr := runBinary(args)
				e := decode(t, data)
				if status != 1 || stderr != "" || *e.Verdict != "invalid" || e.Coverage.Complete || len(e.Sources) != 2 || e.Sources[0].ID == e.Sources[1].ID || e.Input.References != nil || e.Input.TargetProfile != nil || e.Input.Constants != nil {
					t.Fatalf("OL06 verdict/identity lost: %d %s %s", status, data, stderr)
				}
				hash := sha256.Sum256([]byte(text))
				for i, src := range e.Sources {
					if src.ByteLength != len(text) || src.SHA256 != hex.EncodeToString(hash[:]) || *e.Input.Modules[i].Name != name || e.Input.Modules[i].AttributesKnownEmpty {
						t.Fatalf("OL06 bytes/metadata lost: %s", data)
					}
				}
				count, projectGap, referenceGap, context := 0, false, false, 0
				for _, f := range e.Diagnostics {
					projectGap = projectGap || f.InternalCode == "compile.project-checks-unverified" && f.Kind == "unsupported"
					referenceGap = referenceGap || f.InternalCode == "compile.references-unverified" && f.Kind == "unverified"
					if f.InternalCode == "compile.context" {
						context++
					}
					if f.Kind != "violation" {
						continue
					}
					if f.InternalCode != "compile.module-name-length" || f.Code != nil || f.Microsoft != nil || len(f.Related) != 0 || (f.Primary != nil) != export {
						t.Fatalf("OL05 invented comparison/evidence: %+v", f)
					}
					if export {
						p := f.Primary
						start := len(bom) + 21
						if p.SourceID != e.Sources[count].ID || p.Start != start || p.End != start+len(name) || p.Display.Start != bytePoint(text, start) || p.Display.End != bytePoint(text, start+len(name)) {
							t.Fatalf("OL06 original export token lost: %+v", f)
						}
					}
					count++
				}
				if count != 2 || context != 2 || !projectGap || !referenceGap {
					t.Fatalf("OL06 independent facts/gaps lost: %s", data)
				}
			}
		}
	}
}
