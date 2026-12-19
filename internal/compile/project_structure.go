package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// projectStructureViolations checks only positive identity facts (MS-VBAL
// 4.1/4.2). An unknown reference set is never an empty one, and the existence
// of the VBA host project alone does not establish this input's references.
// Sites are actual export name tokens or zero spans for input metadata.
func projectStructureViolations(p *Project, sites []source.Span, proof *projectStructureProof) []Violation {
	var violations []Violation
	// Record at the actual existing rule gates, never from absence of diagnostics.
	record := func(rule structureRule, checked bool) {
		if proof != nil {
			if checked {
				proof.rules[rule].checked++
			} else {
				proof.rules[rule].pending++
			}
		}
	}
	add := func(rule structureRule, v Violation) {
		violations = append(violations, v)
		if proof != nil {
			proof.rules[rule].violations = append(proof.rules[rule].violations, v)
		}
	}
	references := map[string]bool{}
	foreignReference := false
	if p.referenceNamesKnown {
		for _, name := range p.referenceNames {
			latin := syntax.IsLatinName(name)
			record(referenceDistinct, latin)
			if !latin {
				foreignReference = true
				continue
			}
			key := strings.ToLower(name)
			if references[key] {
				add(referenceDistinct, Violation{Code: "compile.duplicate-reference-name"})
			}
			references[key] = true
		}
	} else {
		record(referenceDistinct, false)
	}
	names := map[string]source.Span{}
	latinProject := syntax.IsLatinName(p.name)
	for i, m := range p.modules {
		site := sites[i]
		// The 4.2 length limit is independent of our name-comparison gate.
		// ASCII spelling proves one byte per character even beyond 255.
		latinSpelling := syntax.HasLatinNameSpelling(m.name)
		record(moduleLength, latinSpelling)
		if len(m.name) > 31 && latinSpelling {
			add(moduleLength, Violation{Code: "compile.module-name-length", Span: site})
		}
		latin := syntax.IsLatinName(m.name)
		record(moduleDistinct, latin)
		record(moduleProjectConflict, latin && latinProject)
		record(moduleReferenceConflict, latin && p.referenceNamesKnown)
		if latin && p.referenceNamesKnown && foreignReference {
			// The supported comparisons ran, but foreign reference comparisons did not.
			record(moduleReferenceConflict, false)
		}
		if !latin {
			continue
		}
		if latinProject && strings.EqualFold(m.name, p.name) {
			add(moduleProjectConflict, Violation{Code: "compile.module-project-name-conflict", Span: site})
		}
		key := strings.ToLower(m.name)
		if references[key] {
			add(moduleReferenceConflict, Violation{Code: "compile.module-reference-name-conflict", Span: site})
		}
		if previous, ok := names[key]; ok {
			add(moduleDistinct, Violation{Code: "compile.duplicate-module", Span: site, Previous: previous})
		} else {
			names[key] = site
		}
	}
	return violations
}
