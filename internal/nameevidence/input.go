// Package nameevidence contains a private, offline artifact ingestion experiment.
// It is not connected to compilation and cannot produce name-search proofs.
package nameevidence

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/harumiWeb/vba-go/internal/source"
)

const (
	maxArtifactBytes = 32 << 20
	maxTotalBytes    = 64 << 20
	maxLibraries     = 256
	maxRecords       = 200_000
	maxJSONTokens    = 2_000_000
	maxJSONDepth     = 64
)

// This handle deliberately has no conversion from compile.Project. A later
// integration must establish project ownership independently of artifact hashes.
type projectIdentity struct{ marker byte }

type request struct {
	project    *projectIdentity
	caller     source.Snapshot
	name       string
	conditions string // Opaque caller snapshot identity, not inferred host settings.
}

// The caller explicitly associates bytes with one manifest entry and its output
// label. Output is never opened as a path. ExpectedSHA256 checks that association;
// it authenticates neither the producer nor project membership.
type artifactInput struct {
	libraryIndex   int
	output         string
	bytes          []byte // nil means explicitly unavailable; empty non-nil is invalid JSON.
	expectedSHA256 [32]byte
}

type rawArtifact struct {
	bytes  []byte
	sha256 [32]byte
}

type producerClaim struct {
	SchemaVersion    int    `json:"schema_version"`
	Generator        string `json:"generator"`
	GeneratorVersion string `json:"generator_version"`
	CatalogRevision  *int   `json:"catalog_revision"`
	GeneratedAt      string `json:"generated_at"`
	Platform         string `json:"platform"`
	Arch             string `json:"arch"`
}

type libraryClaim struct {
	Name   string `json:"name"`
	LIBID  string `json:"libid"`
	Major  *int   `json:"major"`
	Minor  *int   `json:"minor"`
	LCID   *int   `json:"lcid"`
	Source string `json:"source"`
	Output string `json:"output"`
}

type record struct {
	name, kind, library string
	pointer             string // JSON pointer in this library's exact raw artifact.
	parent              string // Containing type pointer; empty for top-level records.
}

type library struct {
	claim           libraryClaim
	manifestPointer string
	artifact        *rawArtifact // nil is missing, never a known-empty namespace.
	records         []record
}

// All fields remain private, including owned bytes. No mutable accessor or
// compiler evidence conversion exists in this experiment.
type partialInput struct {
	request       request
	manifest      rawArtifact
	producer      producerClaim
	libraries     []library
	specification *specificationInput
}

type searchState uint8

const unknown searchState = 0

type unknowns struct {
	referenceSet, rank, standardLibrary, directHost, modules, members searchState
}

func (*partialInput) unknowns() unknowns { return unknowns{} }

// matchesRequest is an identity guard only, not permission to use the catalog as
// target-project evidence. Name comparison is deliberately exact: no Latin or
// Unicode name resolver is introduced at this ingestion boundary.
func (p *partialInput) matchesRequest(r request) bool { return p.request == r }

func load(r request, manifest []byte, inputs []artifactInput) (*partialInput, error) {
	if r.project == nil || !r.caller.IsValid() || !plainLatin(r.name) || r.conditions == "" {
		return nil, errors.New("nameevidence: incomplete or unsupported request")
	}
	if len(inputs) > maxLibraries || len(manifest) > maxArtifactBytes {
		return nil, errors.New("nameevidence: input limit")
	}
	total := len(manifest)
	for _, in := range inputs {
		if len(in.bytes) > maxArtifactBytes || len(in.bytes) > maxTotalBytes-total {
			return nil, errors.New("nameevidence: byte limit")
		}
		total += len(in.bytes)
	}
	p := &partialInput{request: r, manifest: own(manifest)}
	var m struct {
		producerClaim
		Libraries []libraryClaim `json:"libraries"`
	}
	if err := decode(p.manifest.bytes, &m); err != nil {
		return nil, fmt.Errorf("nameevidence: manifest: %w", err)
	}
	if m.SchemaVersion != 1 || m.Libraries == nil || len(m.Libraries) > maxLibraries {
		return nil, errors.New("nameevidence: unsupported manifest shape/schema or library limit")
	}
	p.producer = m.producerClaim
	for i, claim := range m.Libraries {
		if claim.Name == "" || claim.LIBID == "" || claim.Output == "" || claim.Major == nil || claim.Minor == nil || claim.LCID == nil || *claim.Major < 0 || *claim.Minor < 0 || *claim.LCID < 0 {
			return nil, fmt.Errorf("nameevidence: library %d: incomplete identity/output", i)
		}
		p.libraries = append(p.libraries, library{claim: claim, manifestPointer: fmt.Sprintf("/libraries/%d", i)})
	}
	seen := make(map[int]bool)
	recordsLeft := maxRecords
	for _, in := range inputs {
		i := in.libraryIndex
		if i < 0 || i >= len(p.libraries) || seen[i] || in.output != p.libraries[i].claim.Output {
			return nil, errors.New("nameevidence: invalid or duplicate artifact association")
		}
		seen[i] = true
		if in.bytes == nil {
			continue
		}
		a := own(in.bytes)
		if in.expectedSHA256 == ([32]byte{}) || a.sha256 != in.expectedSHA256 {
			return nil, errors.New("nameevidence: artifact hash mismatch or missing expected hash")
		}
		records, err := readRecords(a.bytes, p.libraries[i].claim.Name, &recordsLeft)
		if err != nil {
			return nil, fmt.Errorf("nameevidence: library %d: %w", i, err)
		}
		p.libraries[i].artifact, p.libraries[i].records = &a, records
	}
	specification, err := readSpecification([]byte(colorConstantsJSON))
	if err != nil {
		return nil, err
	}
	p.specification = specification
	return p, nil
}

func own(b []byte) rawArtifact {
	b = bytes.Clone(b)
	return rawArtifact{bytes: b, sha256: sha256.Sum256(b)}
}

func plainLatin(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && (c >= '0' && c <= '9' || c == '_')) {
			return false
		}
	}
	return true
}

// Only the record envelope is interpreted. Signatures, values, flags and other
// fields remain in raw bytes; they are not silently converted to semantic facts.
func readRecords(raw []byte, libraryName string, left *int) ([]record, error) {
	var root map[string]json.RawMessage
	if err := decode(raw, &root); err != nil {
		return nil, err
	}
	if root == nil {
		return nil, errors.New("unsupported artifact root")
	}
	if _, versioned := root["schema_version"]; versioned {
		return nil, errors.New("unsupported versioned artifact envelope")
	}
	var records []record
	for _, group := range []string{"types", "constants"} {
		var rows []json.RawMessage
		if err := json.Unmarshal(root[group], &rows); err != nil || rows == nil {
			return nil, fmt.Errorf("unsupported %s array", group)
		}
		if len(rows) > *left {
			return nil, errors.New("record limit")
		}
		for i, row := range rows {
			var entry struct {
				Name       string            `json:"name"`
				Kind       string            `json:"kind"`
				Library    string            `json:"library"`
				Properties []json.RawMessage `json:"properties"`
				Methods    []json.RawMessage `json:"methods"`
			}
			if err := json.Unmarshal(row, &entry); err != nil || entry.Name == "" || entry.Kind == "" || entry.Library != libraryName {
				return nil, errors.New("unsupported record envelope or library mismatch")
			}
			if group == "constants" && entry.Kind != "constant" || group == "types" && !supportedKind(entry.Kind) {
				return nil, errors.New("unsupported record kind")
			}
			pointer := fmt.Sprintf("/%s/%d", group, i)
			records = append(records, record{entry.Name, entry.Kind, entry.Library, pointer, ""})
			*left -= 1
			for _, members := range []struct {
				name string
				rows []json.RawMessage
			}{{"properties", entry.Properties}, {"methods", entry.Methods}} {
				if len(members.rows) > *left {
					return nil, errors.New("record limit")
				}
				for j, member := range members.rows {
					var value struct {
						Name string `json:"name"`
						Kind string `json:"kind"`
					}
					if err := json.Unmarshal(member, &value); err != nil || value.Name == "" {
						return nil, errors.New("unsupported member envelope")
					}
					// Do not invent a kind when the original member has no kind field.
					records = append(records, record{value.Name, value.Kind, entry.Library, fmt.Sprintf("%s/%s/%d", pointer, members.name, j), pointer})
					*left -= 1
				}
			}
		}
	}
	return records, nil
}

func supportedKind(kind string) bool {
	switch kind {
	case "interface", "class", "enum", "module", "record", "alias":
		return true
	}
	return false
}

// Walk before decoding to reject duplicate keys (including escaped equivalents),
// invalid UTF-8, excess depth/tokens and trailing JSON. The size limit is checked
// before ownership or decoder allocation. UTF-8 BOM is accepted for parsing only;
// the owned bytes/hash always include it, line endings and original Unicode.
func decode(raw []byte, dst any) error {
	if len(raw) > maxArtifactBytes || !utf8.Valid(raw) {
		return errors.New("invalid UTF-8 or byte limit")
	}
	parse := bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	d := json.NewDecoder(bytes.NewReader(parse))
	d.UseNumber()
	tokens := maxJSONTokens
	var walk func(int) error
	walk = func(depth int) error {
		tokens--
		if depth >= maxJSONDepth || tokens < 0 {
			return errors.New("JSON depth/token limit")
		}
		t, err := d.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'):
			seen := make(map[string]bool)
			for d.More() {
				tokens--
				key, err := d.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok || seen[name] {
					return errors.New("duplicate or invalid JSON key")
				}
				seen[name] = true
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		case json.Delim('['):
			for d.More() {
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		case json.Delim('}'), json.Delim(']'):
			return errors.New("unexpected JSON delimiter")
		}
		return nil
	}
	if err := walk(0); err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing JSON")
	}
	if err := json.Unmarshal(parse, dst); err != nil {
		return fmt.Errorf("unsupported input shape: %w", err)
	}
	return nil
}
