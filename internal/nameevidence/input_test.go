package nameevidence

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
)

// Expectations describe the input contract in item 144, not Microsoft results.
const manifestFixture = `{"schema_version":1,"generator":"synthetic","generator_version":"dev","catalog_revision":4,"generated_at":"claimed-time","platform":"claimed-os","arch":"claimed-arch","libraries":[{"name":"Example","libid":"synthetic-id","major":1,"minor":9,"lcid":0,"source":"synthetic","output":"../../never-open.json"}]}`
const artifactFixture = `{"types":[{"name":"Example.Global","library":"Example","kind":"interface","source":"synthetic","properties":[{"name":"Value"}],"methods":[{"name":"Run"}]},{"name":"Example.Global","library":"Example","kind":"class"},{"name":"example.global","library":"Example","kind":"class"}],"constants":[{"name":"N","library":"Example","kind":"constant","value":"1"}],"progids":{}}`

func testRequest(t *testing.T) request {
	t.Helper()
	s, err := source.NewSnapshot("Option Explicit\nSub Main()\ny = 1\nEnd Sub\n")
	if err != nil {
		t.Fatal(err)
	}
	return request{&projectIdentity{1}, s, "y", "synthetic-conditions-v1"}
}

func inputFor(raw []byte) artifactInput {
	return artifactInput{0, "../../never-open.json", raw, sha256.Sum256(raw)}
}

func TestNE01PreservedClaimsAndLocations(t *testing.T) {
	m, a := []byte(manifestFixture), []byte(artifactFixture)
	p, err := load(testRequest(t), m, []artifactInput{inputFor(a)})
	if err != nil {
		t.Fatal(err)
	}
	if p.manifest.sha256 != sha256.Sum256(m) || p.libraries[0].artifact.sha256 != sha256.Sum256(a) || !bytes.Equal(p.manifest.bytes, m) {
		t.Fatal("raw identity lost")
	}
	c := p.libraries[0].claim
	if c.Name != "Example" || c.LIBID != "synthetic-id" || *c.Major != 1 || *c.Minor != 9 || *c.LCID != 0 || c.Source != "synthetic" || p.libraries[0].manifestPointer != "/libraries/0" {
		t.Fatalf("library claim changed: %+v", c)
	}
	if p.producer.Generator != "synthetic" || p.producer.GeneratorVersion != "dev" || *p.producer.CatalogRevision != 4 || p.producer.GeneratedAt != "claimed-time" || p.producer.Platform != "claimed-os" || p.producer.Arch != "claimed-arch" {
		t.Fatalf("producer claims changed: %+v", p.producer)
	}
	r := p.libraries[0].records
	if len(r) != 6 || r[0] != (record{"Example.Global", "interface", "Example", "/types/0", ""}) || r[1] != (record{"Value", "", "Example", "/types/0/properties/0", "/types/0"}) || r[2].pointer != "/types/0/methods/0" || r[5].pointer != "/constants/0" {
		t.Fatalf("record identity/location changed: %+v", r)
	}
}

func TestNE03NoMergingOrPriority(t *testing.T) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(manifestFixture), &m); err != nil {
		t.Fatal(err)
	}
	m["libraries"] = json.RawMessage(`[ {"name":"Example","libid":"first","major":1,"minor":0,"lcid":0,"output":"same"}, {"name":"Example","libid":"second","major":2,"minor":0,"lcid":0,"output":"same"} ]`)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	a := []byte(artifactFixture)
	first, second := artifactInput{0, "same", a, sha256.Sum256(a)}, artifactInput{1, "same", a, sha256.Sum256(a)}
	for _, inputs := range [][]artifactInput{{first, second}, {second, first}} {
		p, err := load(testRequest(t), raw, inputs)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.libraries) != 2 || p.libraries[0].claim.LIBID != "first" || p.libraries[1].claim.LIBID != "second" {
			t.Fatal("manifest entries merged or reordered")
		}
		for _, lib := range p.libraries {
			if len(lib.records) != 6 || lib.records[0].kind != "interface" || lib.records[3].kind != "class" || lib.records[4].name != "example.global" {
				t.Fatal("same name, distinct kind/case merged")
			}
		}
		if p.unknowns() != (unknowns{}) {
			t.Fatal("catalog order became priority")
		}
	}
}

func TestNE04UnknownIsNotEmptyOrAbsent(t *testing.T) {
	for _, a := range [][]byte{nil, []byte(`{"types":[],"constants":[]}`), []byte(artifactFixture)} {
		p, err := load(testRequest(t), []byte(manifestFixture), []artifactInput{inputFor(a)})
		if err != nil {
			t.Fatal(err)
		}
		if p.unknowns() != (unknowns{unknown, unknown, unknown, unknown, unknown, unknown}) || (p.libraries[0].artifact == nil) != (a == nil) {
			t.Fatal("read success promoted a namespace claim or missing became empty")
		}
	}
	p, err := load(testRequest(t), []byte(strings.ReplaceAll(manifestFixture, `"source":"synthetic",`, "")), nil)
	if err != nil || p.libraries[0].claim.Source != "" || p.libraries[0].artifact != nil {
		t.Fatalf("unacquired source/file must remain unknown: %v", err)
	}
}

func TestNE05InvalidInputs(t *testing.T) {
	a := []byte(artifactFixture)
	for _, tc := range []struct {
		name, manifest, artifact string
	}{
		{"schema", strings.Replace(manifestFixture, `"schema_version":1`, `"schema_version":2`, 1), artifactFixture},
		{"missing-schema", `{ "libraries":[] }`, artifactFixture},
		{"null-libraries", `{"schema_version":1,"libraries":null}`, artifactFixture},
		{"missing-version", strings.Replace(manifestFixture, `"major":1,`, "", 1), artifactFixture},
		{"negative-version", strings.Replace(manifestFixture, `"major":1`, `"major":-1`, 1), artifactFixture},
		{"duplicate-manifest-key", strings.Replace(manifestFixture, `"schema_version":1`, `"schema_version":1,"schema_version":1`, 1), artifactFixture},
		{"duplicate-escaped-key", manifestFixture, `{"types":[],"\u0074ypes":[],"constants":[]}`},
		{"duplicate-nested-key", manifestFixture, strings.Replace(artifactFixture, `"name":"Value"`, `"name":"Value","name":"Other"`, 1)},
		{"trailing", manifestFixture, artifactFixture + `{}`},
		{"truncated", manifestFixture, artifactFixture[:20]},
		{"missing-array", manifestFixture, `{"types":[]}`},
		{"null-array", manifestFixture, `{"types":null,"constants":[]}`},
		{"wrong-array", manifestFixture, `{"types":{},"constants":[]}`},
		{"null-root", manifestFixture, `null`},
		{"versioned-artifact", manifestFixture, `{"schema_version":2,"types":[],"constants":[]}`},
		{"null-record", manifestFixture, `{"types":[null],"constants":[]}`},
		{"kind", manifestFixture, strings.Replace(artifactFixture, `"interface"`, `"future-kind"`, 1)},
		{"wrong-library", manifestFixture, strings.Replace(artifactFixture, `"library":"Example"`, `"library":"Other"`, 1)},
		{"member", manifestFixture, strings.Replace(artifactFixture, `{"name":"Value"}`, `{"unknown":true}`, 1)},
		{"invalid-utf8", manifestFixture, string([]byte{0xff})},
		{"empty", manifestFixture, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := load(testRequest(t), []byte(tc.manifest), []artifactInput{inputFor([]byte(tc.artifact))})
			if err == nil || p != nil {
				t.Fatalf("must return input failure, no partial success: %v", err)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		inputs []artifactInput
	}{
		{"duplicate", []artifactInput{inputFor(a), inputFor(a)}},
		{"wrong-output", []artifactInput{{0, "other", a, sha256.Sum256(a)}}},
		{"unknown-index", []artifactInput{{1, "../../never-open.json", a, sha256.Sum256(a)}}},
		{"negative-index", []artifactInput{{-1, "../../never-open.json", a, sha256.Sum256(a)}}},
		{"hash", []artifactInput{{0, "../../never-open.json", a, sha256.Sum256([]byte("other"))}}},
		{"no-hash", []artifactInput{{0, "../../never-open.json", a, [32]byte{}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if p, err := load(testRequest(t), []byte(manifestFixture), tc.inputs); err == nil || p != nil {
				t.Fatal("invalid association accepted")
			}
		})
	}
}

func TestNE05Limits(t *testing.T) {
	r := testRequest(t)
	oversize := bytes.Repeat([]byte{' '}, maxArtifactBytes+1)
	for _, tc := range []struct {
		name     string
		manifest []byte
		inputs   []artifactInput
	}{
		{"manifest-bytes", oversize, nil},
		{"artifact-bytes", []byte(manifestFixture), []artifactInput{inputFor(oversize)}},
		{"total-bytes", []byte(manifestFixture), []artifactInput{inputFor(oversize[:maxArtifactBytes]), inputFor(oversize[:maxArtifactBytes])}},
		{"mappings", []byte(manifestFixture), make([]artifactInput, maxLibraries+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := load(r, tc.manifest, tc.inputs); err == nil {
				t.Fatal("limit ignored")
			}
		})
	}
	for _, raw := range []string{strings.Repeat("[", maxJSONDepth+1) + strings.Repeat("]", maxJSONDepth+1), "[" + strings.Repeat("0,", maxJSONTokens) + "0]"} {
		var dst json.RawMessage
		if err := decode([]byte(raw), &dst); err == nil {
			t.Fatal("JSON budget ignored")
		}
	}
	lib := `{"name":"Example","libid":"id","major":1,"minor":0,"lcid":0,"output":"x"}`
	if _, err := load(r, []byte(`{"schema_version":1,"libraries":[`+strings.Repeat(lib+",", maxLibraries)+lib+`]}`), nil); err == nil {
		t.Fatal("library limit ignored")
	}
	left := 1
	if _, err := readRecords([]byte(artifactFixture), "Example", &left); err == nil {
		t.Fatal("record budget ignored")
	}
	left = 6
	if _, err := readRecords([]byte(artifactFixture), "Example", &left); err != nil || left != 0 {
		t.Fatalf("exact record budget: %d %v", left, err)
	}
}

func TestNE06OwnershipAndRequestIdentity(t *testing.T) {
	r := testRequest(t)
	m, a := []byte(manifestFixture), []byte(artifactFixture)
	p, err := load(r, m, []artifactInput{inputFor(a)})
	if err != nil {
		t.Fatal(err)
	}
	m[0], a[0] = 'x', 'x'
	if p.manifest.bytes[0] != '{' || p.libraries[0].artifact.bytes[0] != '{' || !p.matchesRequest(r) {
		t.Fatal("borrowed input or lost request identity")
	}
	copyRequest := r
	copyRequest.project = &projectIdentity{1}
	if p.matchesRequest(copyRequest) {
		t.Fatal("same text project shared evidence")
	}
	copyRequest = r
	copyRequest.caller, err = source.NewSnapshot(r.caller.Text())
	if err != nil {
		t.Fatal(err)
	}
	if p.matchesRequest(copyRequest) {
		t.Fatal("same text caller shared evidence")
	}
	for _, field := range []string{"name", "conditions"} {
		copyRequest = r
		if field == "name" {
			copyRequest.name = "Y"
		} else {
			copyRequest.conditions = "other"
		}
		if p.matchesRequest(copyRequest) {
			t.Fatal("different request shared evidence")
		}
	}
	for _, name := range []string{"", "é", "ｙ", "1y", "y.z"} {
		copyRequest = r
		copyRequest.name = name
		if _, err := load(copyRequest, []byte(manifestFixture), nil); err == nil {
			t.Fatalf("unsupported name %q", name)
		}
	}
}

func TestNE07RawHashNoNormalization(t *testing.T) {
	// Independently calculated SHA-256 of the exact ASCII bytes below.
	const empty = `{"types":[],"constants":[]}`
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(empty))); got != "801ba73439ae6e787f2145a50999b433a04b2093841356525eefb2702b8c73be" {
		t.Fatalf("fixed raw hash differs: %s", got)
	}
	seen := make(map[[32]byte]bool)
	for _, raw := range []string{empty, "\ufeff" + empty, "\r\n" + empty, "\n" + empty, strings.Replace(artifactFixture, "Value", "é", 1), strings.Replace(artifactFixture, "Value", "e\u0301", 1)} {
		p, err := load(testRequest(t), []byte(manifestFixture), []artifactInput{inputFor([]byte(raw))})
		if err != nil {
			t.Fatal(err)
		}
		a := p.libraries[0].artifact
		if !bytes.Equal(a.bytes, []byte(raw)) || a.sha256 != sha256.Sum256([]byte(raw)) || seen[a.sha256] {
			t.Fatal("normalized bytes/hash")
		}
		seen[a.sha256] = true
	}
}
