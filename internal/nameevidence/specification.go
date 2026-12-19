package nameevidence

import (
	_ "embed"
	"errors"
	"fmt"
	"strings"
)

// This finite transcription is cross-checked against the pinned DOCX by
// conformance/spec/check_colorconstants_study.py. It is not a type-library
// artifact, a target profile, or a namespace completeness declaration.
//
//go:embed colorconstants.json
var colorConstantsJSON string

type specificationSource struct {
	Document       string `json:"document"`
	Revision       string `json:"revision"`
	Published      string `json:"published"`
	ArtifactSHA256 string `json:"artifact_sha256"`
	ArtifactBytes  int    `json:"artifact_bytes"`
}

type specificationRecord struct {
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Library       string `json:"library"`
	Parent        string `json:"parent"`
	Section       string `json:"section"`
	TableRow      int    `json:"table_row"`      // Zero denotes the module heading, never a table row.
	PublicSection string `json:"public_section"` // Member classification only, not target accessibility.
}

type specificationInput struct {
	raw     rawArtifact // Owned transcription bytes; hash is NOT the DOCX hash.
	source  specificationSource
	records []specificationRecord
}

// Only the embedded, bounded transcription is used by load. This reader has no
// file/path or compiler connection. Structural corruption is an input error;
// the independent DOCX checker establishes the actual names and provenance.
func readSpecification(raw []byte) (*specificationInput, error) {
	if len(raw) > maxArtifactBytes {
		return nil, errors.New("nameevidence: specification byte limit")
	}
	p := &specificationInput{raw: own(raw)}
	var data struct {
		Source  specificationSource   `json:"source"`
		Records []specificationRecord `json:"records"`
	}
	if err := decode(p.raw.bytes, &data); err != nil {
		return nil, fmt.Errorf("nameevidence: specification: %w", err)
	}
	if data.Source != (specificationSource{"MS-VBAL", "3.0", "2026-08-18", "5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262", 363552}) || len(data.Records) != 9 {
		return nil, errors.New("nameevidence: specification pin or finite record count mismatch")
	}
	seen := make(map[string]bool)
	for i, r := range data.Records {
		if !plainLatin(r.Name) || seen[strings.ToLower(r.Name)] || r.Library != "VBA" || r.Section != "6.1.2.1" || r.TableRow != i {
			return nil, errors.New("nameevidence: specification record or discovery location mismatch")
		}
		seen[strings.ToLower(r.Name)] = true
		if i == 0 {
			if r.Name != "ColorConstants" || r.Kind != "procedural-module" || r.Parent != "VBA" || r.PublicSection != "" {
				return nil, errors.New("nameevidence: specification module mismatch")
			}
		} else if r.Kind != "constant" || r.Parent != "ColorConstants" || r.PublicSection != "6.1.2" {
			return nil, errors.New("nameevidence: specification member mismatch")
		}
	}
	p.source, p.records = data.Source, data.Records
	return p, nil
}

type artifactCandidate struct {
	libraryIndex int    // Discovery in the original manifest; never reference rank.
	record       record // Original kind, spelling, JSON pointer and parent pointer.
}

type specificationCandidate struct {
	source                         specificationSource
	record                         specificationRecord
	globalNamespace, accessibility searchState // Always unknown in this experiment.
}

// Separate source collections deliberately have no shared order or winner.
// A zero-length collection means no matching record in these finite inputs,
// never absence from a target namespace. All values returned here are copies.
type candidateSet struct {
	artifacts     []artifactCandidate
	specification []specificationCandidate
}

func (p *partialInput) candidates(r request) (candidateSet, error) {
	if !p.matchesRequest(r) {
		return candidateSet{}, errors.New("nameevidence: candidate request identity mismatch")
	}
	var out candidateSet
	for i, lib := range p.libraries {
		for _, rec := range lib.records {
			// Only this experiment's Latin names are compared. Unsupported names
			// remain in raw artifact records without inventing a Unicode resolver.
			if plainLatin(rec.name) && strings.EqualFold(rec.name, r.name) {
				out.artifacts = append(out.artifacts, artifactCandidate{i, rec})
			}
		}
	}
	for _, rec := range p.specification.records {
		if strings.EqualFold(rec.Name, r.name) {
			out.specification = append(out.specification, specificationCandidate{source: p.specification.source, record: rec})
		}
	}
	return out, nil
}
