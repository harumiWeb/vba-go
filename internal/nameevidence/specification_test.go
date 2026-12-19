package nameevidence

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Independent expectations from the pinned MS-VBAL 3.0 / 2026-08-18,
// section 6.1.2.1 heading and table rows, not observed Microsoft results.
func TestNS01FiniteSpecificationRecords(t *testing.T) {
	for i, name := range []string{"ColorConstants", "vbBlack", "vbBlue", "vbCyan", "vbGreen", "vbMagenta", "vbRed", "vbWhite", "vbYellow"} {
		for _, spelling := range []string{name, strings.ToLower(name), strings.ToUpper(name)} {
			r := testRequest(t)
			r.name = spelling
			p, err := load(r, []byte(`{"schema_version":1,"libraries":[]}`), nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := p.candidates(r)
			if err != nil || len(got.artifacts) != 0 || len(got.specification) != 1 {
				t.Fatalf("%s: %+v, %v", spelling, got, err)
			}
			c := got.specification[0]
			want := specificationRecord{name, "constant", "VBA", "ColorConstants", "6.1.2.1", i, "6.1.2"}
			if i == 0 {
				want.Kind, want.Parent, want.PublicSection = "procedural-module", "VBA", ""
			}
			if c.record != want || c.source != (specificationSource{"MS-VBAL", "3.0", "2026-08-18", "5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262", 363552}) {
				t.Fatalf("name/kind/parent/heading/table/pin lost: %+v", c)
			}
			if c.globalNamespace != unknown || c.accessibility != unknown || p.unknowns() != (unknowns{}) {
				t.Fatal("documentary presence became target evidence")
			}
		}
	}
}

func TestNS02SeparateProvidersKindsAndDiscoveryOrder(t *testing.T) {
	m := []byte(`{"schema_version":1,"libraries":[{"name":"VBA","libid":"claimed-first","major":1,"minor":0,"lcid":0,"output":"same"},{"name":"Other","libid":"claimed-second","major":1,"minor":0,"lcid":0,"output":"same"}]}`)
	a := []byte(`{"types":[{"name":"vbRed","kind":"class","library":"VBA","methods":[{"name":"VBRED","kind":"function"}]},{"name":"vbred","kind":"enum","library":"VBA"}],"constants":[{"name":"vbRed","kind":"constant","library":"VBA"}]}`)
	b := []byte(strings.ReplaceAll(string(a), `"VBA"`, `"Other"`))
	first, second := artifactInput{0, "same", a, sha256.Sum256(a)}, artifactInput{1, "same", b, sha256.Sum256(b)}
	r := testRequest(t)
	r.name = "vbRed"
	wantRecords := []record{
		{"vbRed", "class", "VBA", "/types/0", ""},
		{"VBRED", "function", "VBA", "/types/0/methods/0", "/types/0"},
		{"vbred", "enum", "VBA", "/types/1", ""},
		{"vbRed", "constant", "VBA", "/constants/0", ""},
	}
	for _, inputs := range [][]artifactInput{{first, second}, {second, first}} {
		p, err := load(r, m, inputs)
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.candidates(r)
		if err != nil || len(got.artifacts) != 8 || len(got.specification) != 1 {
			t.Fatalf("providers or kinds merged: %+v, %v", got, err)
		}
		for i, c := range got.artifacts {
			want := wantRecords[i%4]
			if i >= 4 {
				want.library = "Other"
			}
			if c.libraryIndex != i/4 || c.record != want {
				t.Fatalf("original manifest/record order or location changed: %+v", c)
			}
		}
		if p.libraries[0].claim.LIBID != "claimed-first" || p.libraries[1].claim.LIBID != "claimed-second" || p.libraries[0].artifact.sha256 != sha256.Sum256(a) || p.libraries[1].artifact.sha256 != sha256.Sum256(b) {
			t.Fatal("artifact provenance lost")
		}
		if got.specification[0].record.Kind != "constant" || got.specification[0].record.Parent != "ColorConstants" || got.specification[0].record.TableRow != 6 || got.specification[0].source.ArtifactSHA256 == fmt.Sprintf("%x", p.libraries[0].artifact.sha256) || p.unknowns() != (unknowns{}) {
			t.Fatal("separate documentary source became artifact identity or rank")
		}
	}
}

func TestNS03NoMatchingRecordIsNotAbsence(t *testing.T) {
	for _, name := range []string{"y", "vbCr", "unlisted"} {
		for _, raw := range [][]byte{nil, []byte(`{"types":[],"constants":[]}`), []byte(artifactFixture)} {
			r := testRequest(t)
			r.name = name
			p, err := load(r, []byte(manifestFixture), []artifactInput{inputFor(raw)})
			if err != nil {
				t.Fatal(err)
			}
			c, err := p.candidates(r)
			if err != nil || len(c.artifacts) != 0 || len(c.specification) != 0 || p.unknowns() != (unknowns{}) {
				t.Fatalf("finite miss became a search proof: %+v, %v", c, err)
			}
			if (p.libraries[0].artifact == nil) != (raw == nil) {
				t.Fatal("missing artifact and empty artifact conflated")
			}
		}
	}
	r := testRequest(t)
	p, err := load(r, []byte(manifestFixture), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "Y", "vbRed"} {
		other := r
		other.name = name
		got, err := p.candidates(other)
		if err == nil || !reflect.DeepEqual(got, candidateSet{}) {
			t.Fatal("different or empty requested name must fail without partial output")
		}
	}
}

func TestNS04OwnershipAndRequestGuard(t *testing.T) {
	raw := []byte(colorConstantsJSON)
	pin, err := readSpecification(raw)
	if err != nil {
		t.Fatal(err)
	}
	wantHash := sha256.Sum256(raw)
	raw[0] = '!'
	if pin.raw.sha256 != wantHash || pin.raw.bytes[0] != '{' || pin.records[6].Name != "vbRed" || pin.source.ArtifactSHA256 == fmt.Sprintf("%x", wantHash) {
		t.Fatal("owned transcription/hash confused with DOCX provenance")
	}
	r := testRequest(t)
	r.name = "vbRed"
	a := []byte(`{"types":[],"constants":[{"name":"vbRed","library":"Example","kind":"constant"}]}`)
	m := []byte(manifestFixture)
	p, err := load(r, m, []artifactInput{inputFor(a)})
	if err != nil {
		t.Fatal(err)
	}
	before, err := p.candidates(r)
	if err != nil {
		t.Fatal(err)
	}
	a[0], m[0] = '!', '!'
	got, err := p.candidates(r)
	if err != nil || !reflect.DeepEqual(before, got) {
		t.Fatal("caller bytes changed candidates")
	}
	got.specification[0].record.Name = "changed"
	got.specification[0].source.Revision = "changed"
	got.artifacts[0].record.name = "changed"
	again, err := p.candidates(r)
	if err != nil || !reflect.DeepEqual(before, again) || !bytes.Equal(p.specification.raw.bytes, []byte(colorConstantsJSON)) {
		t.Fatal("candidate result mutates owned input")
	}
	for _, other := range []request{
		{&projectIdentity{1}, r.caller, r.name, r.conditions},
		{r.project, testRequest(t).caller, r.name, r.conditions},
		{r.project, r.caller, r.name, "different-conditions"},
	} {
		got, err := p.candidates(other)
		if err == nil || !reflect.DeepEqual(got, candidateSet{}) {
			t.Fatal("project/caller/conditions identity mismatch reused input")
		}
	}
}

func TestNS05CorruptSpecificationFailsWithoutPartialResult(t *testing.T) {
	for _, raw := range []string{
		"", "null", "{}", colorConstantsJSON[:40], colorConstantsJSON + "{}",
		strings.Replace(colorConstantsJSON, `"revision": "3.0"`, `"revision": "3.0", "revision": "3.0"`, 1),
		strings.Replace(colorConstantsJSON, `"revision": "3.0"`, `"revision": "future"`, 1),
		strings.Replace(colorConstantsJSON, `"artifact_bytes": 363552`, `"artifact_bytes": 1`, 1),
		strings.Replace(colorConstantsJSON, `"vbRed"`, `""`, 1),
		strings.Replace(colorConstantsJSON, `"vbRed"`, `"VBbLACK"`, 1),
		strings.Replace(colorConstantsJSON, `"procedural-module"`, `"constant"`, 1),
		strings.Replace(colorConstantsJSON, `"parent": "ColorConstants"`, `"parent": "Other"`, 1),
		strings.Replace(colorConstantsJSON, `"section": "6.1.2.1"`, `"section": "6.1.2.2"`, 1),
		strings.Replace(colorConstantsJSON, `"table_row": 6`, `"table_row": 5`, 1),
		strings.Replace(colorConstantsJSON, `"public_section": "6.1.2"`, `"public_section": ""`, 1),
		strings.Replace(colorConstantsJSON, `"library": "VBA"`, `"library": "Other"`, 1),
	} {
		p, err := readSpecification([]byte(raw))
		if err == nil || p != nil {
			t.Fatalf("corrupt specification returned partial success: %+v, %v", p, err)
		}
	}
}
