package compile

import (
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// A name-specific search result, NOT completeness of a whole value/type library.
// Zero is unknown; matches and ambiguity do not establish a binding here.
type nameSearchState uint8

const (
	nameUnknown nameSearchState = iota
	nameAbsent
	namePresent
	nameAmbiguous
)

type nameSearchFact struct {
	state                nameSearchState
	identity, provenance string // Versioned search snapshot and its evidence source.
}

func (f nameSearchFact) provesAbsence() bool {
	return f.state == nameAbsent && strings.TrimSpace(f.identity) != "" && strings.TrimSpace(f.provenance) != ""
}

type referenceNameEvidence struct {
	name, identity string
	priority       int
	modules        nameSearchFact // Default context tier 5, accessible procedural modules.
	members        nameSearchFact // Tier 6, including global-class default-instance members.
}

type nameEvidenceOrigin uint8

const syntheticNameEvidence nameEvidenceOrigin = 1

// This private experiment accepts only explicitly synthetic target-name facts.
// It does not acquire metadata or claim that the mandatory standard library is
// empty. Directly available standard-library/host entities are separate from
// referenced projects (including implicit ones) and must each exclude this name.
// Scope is the exact immutable project and caller module, not a module spelling.
type targetNameEvidence struct {
	project         *byte
	caller          source.Snapshot
	name            string
	origin          nameEvidenceOrigin
	provenance      string
	standardLibrary nameSearchFact
	directHost      nameSearchFact
	references      []referenceNameEvidence
}

func (p *Project) withTargetNameEvidence(evidence []targetNameEvidence) *Project {
	owned := *p
	owned.nameEvidence = slices.Clone(evidence)
	for i := range owned.nameEvidence {
		owned.nameEvidence[i].references = slices.Clone(evidence[i].references)
	}
	return &owned
}

// Proves only absence. Existing checks retain all independent gaps and never receive
// a fabricated location or binding from these facts. RHS checks are independent.
func checkUndeclaredTargets(r *Result, p *Project, declarations []moduleDeclarations, caller int, module syntax.Module) {
	if len(p.nameEvidence) == 0 || !declarations[caller].complete || !declarations[caller].explicit {
		return
	}
	for _, proc := range module.Items {
		if proc.Kind != syntax.Sub && proc.Kind != syntax.Function {
			continue
		}
		scopeKnown := true
		for _, item := range proc.Body {
			if syntax.UnverifiedScope(item) {
				scopeKnown = false
			}
		}
		if !scopeKnown {
			continue
		}
		var checkItems func([]syntax.Item)
		checkItems = func(items []syntax.Item) {
			for _, item := range items {
				if item.Kind == syntax.SingleCase || item.Kind == syntax.BlockIf || item.Kind == syntax.ForNext || item.Kind == syntax.DoWhile || item.Kind == syntax.DoUntil {
					checkItems(item.Body)
					checkItems(item.Alternative)
					continue
				}
				if item.Kind != syntax.Assignment && item.Kind != syntax.ArithmeticAssignment && item.Kind != syntax.ComparisonAssignment && item.Kind != syntax.ValueAssignment {
					continue
				}
				if sourceTiersExclude(p, declarations, caller, proc, item) && externalTiersExclude(p, caller, item.Name.Text) {
					r.Violations = append(r.Violations, Violation{Code: "compile.undeclared-name", Span: item.Name.Span})
					// Earlier local-only checks cannot yet distinguish absent from
					// unknown. Retire only that target's provisional lookup gap, not
					// RHS, type, reference, or unsupported-operation evidence.
					r.Gaps = slices.DeleteFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
						return g.Code == "compile.name-lookup-unverified" && g.Span == item.Name.Span ||
							g.Code == "compile.value-assignment-unverified" && (g.Span == item.Name.Span || g.Span == item.Span)
					})
				}
			}
		}
		checkItems(proc.Body)
	}
}

func sourceTiersExclude(p *Project, declarations []moduleDeclarations, caller int, proc, use syntax.Item) bool {
	name := use.Name.Text
	if !syntax.IsPlainIdentifier(name) || proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, name) {
		return false
	}
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			return false
		}
	}
	start, _ := use.Span.Bounds()
	for _, local := range proc.Body {
		localStart, _ := local.Span.Bounds()
		if local.Kind == syntax.Local && localStart < start && strings.EqualFold(local.Name.Text, name) {
			return false
		}
	}
	// Unknown module declarations could hide any variable/constant/Enum/property.
	// Recognized procedure bodies do not contribute to a different namespace.
	for i, d := range declarations {
		if !d.complete {
			return false
		}
		for _, variable := range d.variables[strings.ToLower(name)] {
			if i == caller || !variable.Private {
				return false
			}
		}
		for _, candidate := range d.procedures[strings.ToLower(name)] {
			if i == caller || !candidate.Private {
				return false
			}
		}
	}
	if !p.referenceNamesKnown || !syntax.IsPlainIdentifier(p.name) || strings.EqualFold(p.name, name) {
		return false
	}
	seen := map[string]bool{strings.ToLower(p.name): true}
	for _, m := range p.modules {
		key := strings.ToLower(m.name)
		if !syntax.IsPlainIdentifier(m.name) || len(m.name) > 31 || seen[key] || strings.EqualFold(m.name, name) {
			return false
		}
		seen[key] = true
	}
	for _, ref := range p.referenceNames {
		key := strings.ToLower(ref)
		if !syntax.IsPlainIdentifier(ref) || seen[key] || strings.EqualFold(ref, name) {
			return false
		}
		seen[key] = true
	}
	return true
}

func externalTiersExclude(p *Project, caller int, name string) bool {
	if p.identity == nil {
		return false
	}
	var selected *targetNameEvidence
	for i := range p.nameEvidence {
		e := &p.nameEvidence[i]
		if e.project == p.identity && e.caller == p.modules[caller].source && strings.EqualFold(e.name, name) {
			if selected != nil { // Conflicting/duplicate inputs are not merged.
				return false
			}
			selected = e
		}
	}
	if selected == nil {
		return false
	}
	e := selected
	if e.origin != syntheticNameEvidence || strings.TrimSpace(e.provenance) == "" || !syntax.IsPlainIdentifier(e.name) || !e.standardLibrary.provesAbsence() || !e.directHost.provesAbsence() || len(e.references) != len(p.referenceNames) {
		return false
	}
	names := map[string]bool{}
	for _, name := range p.referenceNames {
		names[strings.ToLower(name)] = true
	}
	ids, priorities := map[string]bool{}, map[int]bool{}
	for _, ref := range e.references {
		key := strings.ToLower(ref.name)
		if !names[key] || strings.TrimSpace(ref.identity) == "" || ids[ref.identity] || ref.priority <= 0 || priorities[ref.priority] || !ref.modules.provesAbsence() || !ref.members.provesAbsence() {
			return false
		}
		delete(names, key)
		ids[ref.identity], priorities[ref.priority] = true, true
	}
	return len(names) == 0
}
