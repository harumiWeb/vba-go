package compile

import (
	"errors"
	"slices"

	"github.com/harumiWeb/vba-go/internal/source"
)

type structureRule uint8

const (
	moduleLength structureRule = iota
	moduleDistinct
	moduleProjectConflict
	moduleReferenceConflict
	referenceDistinct
	structureRuleCount
)

// Counts describe visits to supported input-name gates, not a specification
// coverage denominator. checked and pending may coexist for a partial rule.
// Zero pending is only about that narrow rule; it is never project completion.
type structureRuleProof struct {
	checked, pending int
	violations       []Violation
}

type structureModuleInput struct {
	name                 string
	snapshot             source.Snapshot
	nameSite             source.Span
	nameOrigin           string
	kindOrigin           string
	attributesKnownEmpty bool // Caller assertion, never inferred from the CST.
}

// This private experiment is tied to the submitted source project, not a
// workbook inventory, acquired profile or host. There is deliberately no
// Complete/Verdict method, serialized schema or saved-metadata adapter.
type projectStructureProof struct {
	projectIdentity *byte
	projectName     string // Explicit logical input; no fabricated source site.
	specification   string
	modules         []structureModuleInput // Exactly the submitted order/identities.
	referenceNames  []string
	referenceOrigin string // unknown or caller-complete-name-set, including empty.
	rules           [structureRuleCount]structureRuleProof
	// Independent missing evidence, even for an explicit reference named VBA.
	standardLibraryPending  bool
	directHostPending       bool
	generalStructurePending bool // Full identifiers, header/kind/project rules, etc.
}

// inspectTwoModuleStructure is the sole opt-in entrance. It reuses ordinary
// checking and preserves every violation/gap; it does not alter input knowledge.
func inspectTwoModuleStructure(p *Project) (ProjectResult, projectStructureProof, error) {
	if p == nil || len(p.modules) != 2 {
		return ProjectResult{}, projectStructureProof{}, errors.New("compile: structure experiment requires exactly two submitted standard modules")
	}
	var proof projectStructureProof
	r, err := checkProjectWithStructure(p, false, &proof)
	if err != nil {
		return ProjectResult{}, projectStructureProof{}, err
	}
	return r, proof, nil
}

func (proof *projectStructureProof) captureInputs(p *Project, sites []source.Span) {
	proof.projectIdentity, proof.projectName = p.identity, p.name
	proof.specification = BodySpecification // Same exact revision/hash, not body scope.
	proof.referenceNames = slices.Clone(p.referenceNames)
	proof.referenceOrigin = "unknown"
	if p.referenceNamesKnown {
		proof.referenceOrigin = "caller-complete-name-set"
	}
	proof.standardLibraryPending = true
	proof.directHostPending = true
	proof.generalStructurePending = true
	for i, m := range p.modules {
		nameOrigin, kindOrigin := "caller-logical-name", "caller-standard-module-body"
		if m.standardExport {
			kindOrigin = "caller-standard-module-export"
			nameOrigin = "unverified-export-name"
			if sites[i].HasLocation() {
				nameOrigin = "cst-vb-name"
			}
		}
		proof.modules = append(proof.modules, structureModuleInput{
			name: m.name, snapshot: m.source, nameSite: sites[i], nameOrigin: nameOrigin,
			kindOrigin: kindOrigin, attributesKnownEmpty: m.attributesKnownEmpty,
		})
	}
}
