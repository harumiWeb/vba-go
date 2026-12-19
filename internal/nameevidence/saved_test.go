package nameevidence

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

// Independent synthetic layouts from MS-OVBA 15.0 2.3.4.2.2.2/2.3.4.2.2.5;
// not a writer roundtrip or an observed Microsoft project. Names deliberately
// repeat: this is a storage experiment, not a claim of legal project identity.
const savedA = `*\G{11111111-1111-1111-1111-111111111111}#1.a#409##Synthetic A`
const savedB = `*\H{22222222-2222-2222-2222-222222222222}#2.0#0##Synthetic B`
const savedModule = "Attribute VB_Name = \"Example\"\r\n"

func syntheticReference(name, libid string) []byte {
	var b []byte
	if name != "" {
		b = binary.LittleEndian.AppendUint16(b, 0x16)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(name)))
		b = append(b, name...)
		b = binary.LittleEndian.AppendUint16(b, 0x3e)
		b = binary.LittleEndian.AppendUint32(b, uint32(2*len(name)))
		for _, c := range []byte(name) {
			b = append(b, c, 0)
		}
	}
	b = binary.LittleEndian.AppendUint16(b, 0xd)
	b = binary.LittleEndian.AppendUint32(b, uint32(10+len(libid)))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(libid)))
	b = append(b, libid...)
	return append(b, make([]byte, 6)...)
}

func savedFixture(t *testing.T, refs []byte, module string) (request, savedBytes) {
	t.Helper()
	r := testRequest(t)
	var err error
	r.caller, err = source.NewSnapshot(module)
	if err != nil {
		t.Fatal(err)
	}
	// Uninterpreted explicit prefix/suffix. The caller, not this reader,
	// identifies PROJECTINFORMATION end / PROJECTMODULES start.
	dir := append([]byte{0x7b, 0x7c, 0x7d}, refs...)
	end := len(dir)
	dir = append(dir, 0x0f, 0, 0xff)
	return r, savedBytes{dir, []byte(module), byteRange{3, end}, 1252}
}

func TestSP01OrderOptionalNameDuplicatesAndClaims(t *testing.T) {
	a, b := syntheticReference("Twin", savedA), syntheticReference("Twin", savedB)
	for _, refs := range [][]byte{append(bytes.Clone(a), b...), append(bytes.Clone(b), a...), append(bytes.Clone(a), a...), syntheticReference("", savedA)} {
		r, in := savedFixture(t, refs, savedModule)
		s, err := loadSaved(r, in)
		if err != nil {
			t.Fatal(err)
		}
		wantCount := 2
		if len(refs) == len(syntheticReference("", savedA)) {
			wantCount = 1
		}
		if len(s.references) != wantCount || s.unknowns() != (unknowns{}) {
			t.Fatal("references merged or knowledge promoted")
		}
		pos := 3
		for i, ref := range s.references {
			if ref.storedIndex != i || ref.location.start != pos || !bytes.Equal(ref.raw.bytes, in.dir[pos:ref.location.end]) || ref.raw.sha256 != sha256.Sum256(ref.raw.bytes) {
				t.Fatal("storage location/order/hash lost")
			}
			if wantCount == 1 && ref.name != nil || wantCount == 2 && (ref.name == nil || *ref.name != "Twin") {
				t.Fatal("optional name lost")
			}
			pos = ref.location.end
		}
		first := s.references[0]
		if bytes.Equal(refs[:min(len(a), len(refs))], a) && (first.libid != savedA || first.guid != "{11111111-1111-1111-1111-111111111111}" || first.major != 1 || first.minor != 10 || first.lcid != 1033 || first.path != "" || first.display != "Synthetic A") {
			t.Fatal("LIBID/hex identity changed")
		}
		if pos != in.references.end {
			t.Fatal("did not consume exactly caller block")
		}
	}
}

func TestSP02IgnoredOuterLengthAndReservedFields(t *testing.T) {
	for _, size := range []uint32{0, 1, math.MaxUint32} {
		ref := syntheticReference("", savedA)
		binary.LittleEndian.PutUint32(ref[2:6], size)
		for i := len(ref) - 6; i < len(ref); i++ {
			ref[i] = 0xff
		}
		r, in := savedFixture(t, ref, savedModule)
		s, err := loadSaved(r, in)
		if err != nil || len(s.references) != 1 || s.references[0].declaredSize != size {
			t.Fatalf("ignored field used as length/validity: %v", err)
		}
	}
	ref := syntheticReference("Twin", savedA)
	// REFERENCENAME Reserved is ignored, while the UTF-16 bytes remain checked.
	ref[10], ref[11] = 0x55, 0xaa
	r, in := savedFixture(t, ref, savedModule)
	if _, err := loadSaved(r, in); err != nil {
		t.Fatal(err)
	}
}

func TestSP03EveryTruncationAndUnsupportedKinds(t *testing.T) {
	for _, ref := range [][]byte{syntheticReference("Twin", savedA), syntheticReference("", savedA)} {
		for n := 1; n < len(ref); n++ {
			r, in := savedFixture(t, ref[:n], savedModule)
			if s, err := loadSaved(r, in); err == nil || s != nil {
				t.Fatalf("partial reference accepted at %d", n)
			}
		}
	}
	for _, kind := range []uint16{0xf, 0xe, 0x2f, 0x33, 0x16, 0xffff} {
		ref := append(syntheticReference("", savedA), binary.LittleEndian.AppendUint16(nil, kind)...)
		r, in := savedFixture(t, ref, savedModule)
		if s, err := loadSaved(r, in); err == nil || s != nil || !strings.Contains(err.Error(), "at ") {
			t.Fatalf("unsupported kind returned partial success: %v", err)
		}
	}
	for _, location := range []byteRange{{-1, 3}, {4, 3}, {0, math.MaxInt}, {math.MaxInt, math.MaxInt}, {3, 3}} {
		r, in := savedFixture(t, syntheticReference("", savedA), savedModule)
		in.references = location
		if s, err := loadSaved(r, in); err == nil || s != nil {
			t.Fatal("invalid boundary accepted")
		}
	}
	r, in := savedFixture(t, nil, savedModule)
	s, err := loadSaved(r, in)
	if err != nil || len(s.references) != 0 || s.unknowns() != (unknowns{}) {
		t.Fatal("empty explicit block must remain unknown")
	}
	for _, dir := range [][]byte{nil, {}, {0xf}, {0xf, 0}} {
		in.dir = dir
		if s, err := loadSaved(r, in); err == nil || s != nil {
			t.Fatal("outside/partial marker accepted")
		}
	}
}

func TestSP04EncodingLengthsAndLimits(t *testing.T) {
	for _, offset := range []int{2, 6} { // Name length / LIBID length.
		ref := syntheticReference("", savedA)
		if offset == 2 {
			ref = syntheticReference("Twin", savedA)
		}
		binary.LittleEndian.PutUint32(ref[offset:offset+4], math.MaxUint32)
		r, in := savedFixture(t, ref, savedModule)
		if s, err := loadSaved(r, in); err == nil || s != nil {
			t.Fatal("huge field length accepted")
		}
	}
	for _, mutate := range []func(*savedBytes){
		func(in *savedBytes) { in.codepage = 65001 },
		func(in *savedBytes) { in.codepage = 932 },
		func(in *savedBytes) { in.dir[9] = 0x80 }, // name non-ASCII
		func(in *savedBytes) { in.dir[9] = 0 },
		func(in *savedBytes) { in.dir[19] = 0xff }, // mismatched UTF-16 name
		func(in *savedBytes) { in.dir = make([]byte, maxSavedBytes+1) },
		func(in *savedBytes) { in.module = make([]byte, maxSavedBytes+1) },
		func(in *savedBytes) { in.references.end++ },
	} {
		r, in := savedFixture(t, syntheticReference("Twin", savedA), savedModule)
		mutate(&in)
		if s, err := loadSaved(r, in); err == nil || s != nil {
			t.Fatal("bad encoding/limit/boundary accepted")
		}
	}
	for _, libid := range []string{"", savedA + "\x00", strings.Replace(savedA, "#1.a", "#10000.a", 1), strings.Replace(savedA, "#409", "#100000000", 1), strings.Replace(savedA, "11111111", "!1111111", 1), strings.Replace(savedA, `*\G`, `*\X`, 1), strings.Replace(savedA, "Synthetic A", strings.Repeat("x", 256), 1), savedA + "\xff"} {
		r, in := savedFixture(t, syntheticReference("", libid), savedModule)
		if s, err := loadSaved(r, in); err == nil || s != nil {
			t.Fatal("unsupported LIBID shape accepted")
		}
	}
	for _, count := range []int{maxSavedReferences, maxSavedReferences + 1} {
		r, in := savedFixture(t, bytes.Repeat(syntheticReference("", savedA), count), savedModule)
		s, err := loadSaved(r, in)
		if count == maxSavedReferences && (err != nil || len(s.references) != count) || count > maxSavedReferences && (err == nil || s != nil) {
			t.Fatal("reference count boundary ignored")
		}
	}
}

func TestSP05OwnershipAndSnapshotGuards(t *testing.T) {
	r, in := savedFixture(t, syntheticReference("Twin", savedA), savedModule)
	s, err := loadSaved(r, in)
	if err != nil {
		t.Fatal(err)
	}
	wantDir, wantSource := sha256.Sum256(in.dir), sha256.Sum256(in.module)
	in.dir[0], in.module[0] = '!', '!'
	if s.dir.sha256 != wantDir || s.module.sha256 != wantSource || s.dir.bytes[0] == '!' || s.module.bytes[0] == '!' || !s.matchesRequest(r) || s.snapshot != r.caller {
		t.Fatal("ownership/request identity lost")
	}
	for _, which := range []string{"project", "caller", "conditions", "name"} {
		other := r
		switch which {
		case "project":
			other.project = &projectIdentity{1}
		case "caller":
			other.caller, _ = source.NewSnapshot(r.caller.Text())
		case "conditions":
			other.conditions = "other"
		case "name":
			other.name = "Y"
		}
		if s.matchesRequest(other) {
			t.Fatal("request boundary bypassed")
		}
	}
	for _, module := range []string{"different", savedModule + "\x00", savedModule + "é"} {
		_, in := savedFixture(t, nil, module)
		if s, err := loadSaved(r, in); err == nil || s != nil {
			t.Fatal("encoding/snapshot mismatch accepted")
		}
	}
	for _, bad := range []request{{}, {r.project, r.caller, "", "conditions"}, {r.project, r.caller, "y", ""}} {
		_, in := savedFixture(t, nil, savedModule)
		if s, err := loadSaved(bad, in); err == nil || s != nil {
			t.Fatal("incomplete request accepted")
		}
	}
}

func TestSP06AttributeObservationsNotEffectiveSemantics(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         attributeState
		count        int
	}{
		{"missing", savedModule, attributeMissing, 1},
		{"false", savedModule + "Attribute VB_GlobalNameSpace = False\r\n", attributeFalse, 2},
		{"true", savedModule + "Attribute vb_globalnamespace = True\n", attributeTrue, 2},
		{"duplicate", savedModule + "Attribute VB_GlobalNameSpace = False\nAttribute VB_GlobalNameSpace = True\n", attributeDuplicate, 3},
		{"string-value", savedModule + "Attribute VB_GlobalNameSpace = \"False\"\n", attributeUnknown, 2},
		{"numeric-value", savedModule + "Attribute VB_GlobalNameSpace = 0\n", attributeUnknown, 2},
		{"comment", savedModule + "' Attribute VB_GlobalNameSpace = True\nRem Attribute VB_GlobalNameSpace = False\n", attributeMissing, 1},
		{"string", savedModule + "Sub Main()\nDim x As String\nx = \"Attribute VB_GlobalNameSpace = True\"\nEnd Sub\n", attributeMissing, 1},
		{"after-body", savedModule + "Option Explicit\nAttribute VB_GlobalNameSpace = False\n", attributeUnknown, 1},
		{"continued-comment", savedModule + "' comment _\nAttribute VB_GlobalNameSpace = True\n", attributeUnknown, 0},
		{"recovery", savedModule + "Attribute VB_GlobalNameSpace =\n", attributeUnknown, 0},
		// The pinned grammar recovers this layout; a recovered tree yields no
		// header observations, including the earlier VB_Name.
		{"inline", savedModule + "Attribute VB_GlobalNameSpace = False : Option Explicit\n", attributeUnknown, 0},
		{"trailing-comment", savedModule + "Attribute VB_GlobalNameSpace = False ' comment\n", attributeUnknown, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, in := savedFixture(t, nil, tc.source)
			s, err := loadSaved(r, in)
			if err != nil {
				t.Fatal(err)
			}
			if s.globalNamespace != tc.want || len(s.attributes) != tc.count || s.unknowns() != (unknowns{}) {
				t.Fatalf("attribute state=%v count=%d, want %v/%d (header=%v)", s.globalNamespace, len(s.attributes), tc.want, tc.count, s.headerScanned)
			}
			for _, a := range s.attributes {
				start, end := a.Span.Bounds()
				if a.Span.Source() != r.caller || !strings.HasPrefix(string(s.module.bytes[start:end]), "Attribute") {
					t.Fatal("attribute snapshot/span lost")
				}
			}
			if tc.name == "false" {
				start, end := s.attributes[1].Span.Bounds()
				if start != 31 || end != 67 {
					t.Fatalf("original CRLF bytes changed: %d,%d", start, end)
				}
			}
		})
	}
}

// Explicit opt-in to the item156 fixed extracted-stream fixture, never an
// implicit repository search. The fixture is not redistributed or claimed as
// authenticated Microsoft capture; no LIBID path is opened or printed.
func TestSP07ExplicitSavedFixture(t *testing.T) {
	root := os.Getenv("VBA_GO_SAVED_FIXTURE_DIR")
	if root == "" {
		t.Skip("item156 extracted fixture not explicitly supplied")
	}
	dir, err := os.ReadFile(filepath.Join(root, "dir.plain"))
	if err != nil {
		t.Fatal("explicit dir fixture unavailable")
	}
	if len(dir) != 1145 || fmt.Sprintf("%x", sha256.Sum256(dir)) != "23358a9566c164ff271753acb838a4fdec82d8234af2754819d232ce6dc87b4f" {
		t.Fatal("item156 dir fixture hash mismatch")
	}
	for _, tc := range []struct {
		name  string
		start int
	}{{"ThisWorkbook", 99}, {"Sheet1", 93}, {"Module1", -1}, {"Class1", 93}} {
		t.Run(tc.name, func(t *testing.T) {
			module, err := os.ReadFile(filepath.Join(root, "modules", tc.name+".plain"))
			if err != nil {
				t.Fatal("explicit source fixture unavailable")
			}
			r, in := savedFixture(t, nil, string(module))
			in.dir, in.references = dir, byteRange{132, 627}
			s, err := loadSaved(r, in)
			if err != nil {
				t.Fatal(err)
			}
			if len(s.references) != 3 {
				t.Fatal("item156 reference count differs")
			}
			for i, want := range []struct {
				name     string
				location byteRange
				guid     string
				major    uint16
			}{
				{"stdole", byteRange{132, 272}, "{00020430-0000-0000-C000-000000000046}", 2},
				{"Office", byteRange{272, 466}, "{2DF8D04C-5BFA-101B-BDE5-00AA0044DE52}", 2},
				{"Scripting", byteRange{466, 627}, "{420B2830-E718-11CF-893D-00A0C9054228}", 1},
			} {
				ref := s.references[i]
				if ref.name == nil || *ref.name != want.name || ref.location != want.location || ref.guid != want.guid || ref.major != want.major || ref.minor != 0 || ref.lcid != 0 {
					t.Fatal("item156 storage evidence differs")
				}
			}
			wantState := attributeMissing
			if tc.start >= 0 {
				wantState = attributeFalse
			}
			if s.globalNamespace != wantState || s.unknowns() != (unknowns{}) {
				t.Fatalf("item156 module state differs: %d", s.globalNamespace)
			}
			for _, a := range s.attributes {
				if strings.EqualFold(a.Name.Text, "VB_GlobalNameSpace") {
					start, _ := a.Span.Bounds()
					if start != tc.start {
						t.Fatal("item156 source position differs")
					}
				}
			}
		})
	}
}

func FuzzSavedReferenceBounds(f *testing.F) {
	for _, raw := range [][]byte{{}, syntheticReference("Twin", savedA), {0xe, 0}, {0xff}} {
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 4096 {
			return
		}
		r, in := savedFixture(t, raw, savedModule)
		s, err := loadSaved(r, in)
		if err != nil {
			if s != nil {
				t.Fatal("failure leaked partial result")
			}
			return
		}
		pos := 3
		for _, ref := range s.references {
			if ref.location.start != pos || ref.location.end <= pos || ref.location.end > in.references.end || !bytes.Equal(ref.raw.bytes, in.dir[pos:ref.location.end]) {
				t.Fatal("unsafe position")
			}
			pos = ref.location.end
		}
		if pos != in.references.end || s.unknowns() != (unknowns{}) {
			t.Fatal("partial scan presented as success")
		}
	})
}
