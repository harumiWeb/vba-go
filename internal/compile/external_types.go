package compile

import (
	"cmp"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// These private snapshots describe only accessible modules in the type-binding
// context of 5.6.10. They contain no object values, signatures or capabilities.
// Unknown, inaccessible or unrepresentable host layouts must remain incomplete.
type externalModuleKind uint8

const (
	externalClass externalModuleKind = iota + 1
	externalProcedural
)

type externalModule struct {
	name, identity string
	kind           externalModuleKind
}

type externalTypeReference struct {
	name, identity        string // Opaque snapshot identity; supplier includes relevant version.
	priority              int    // Explicit positive rank; smaller means higher precedence.
	modules               []externalModule
	modulesComplete       bool // Only accessible module names/classifications, NOT members.
	typeMembersKnownEmpty bool // Separate tier 5 assertion; never inferred from modules.
}

type externalTypeMetadata struct {
	references []externalTypeReference
}

// A name-only fact, deliberately outside the executable-operation inventory.
// The local declaration and type use retain their actual source ownership.
type externalTypeBinding struct {
	local, typ                 syntax.Atom
	referenceName, referenceID string
	priority                   int
	declarationID              string
}

// withTypeMetadata creates a private, owned experiment input. Reference names
// retain their independent completeness contract from the existing constructor.
// No exported API, discovery of installed libraries, or machine defaults.
func (p *Project) withTypeMetadata(metadata externalTypeMetadata) *Project {
	owned := *p
	refs := slices.Clone(metadata.references)
	for i := range refs {
		refs[i].modules = slices.Clone(refs[i].modules)
	}
	owned.typeMetadata = &externalTypeMetadata{refs}
	return &owned
}

func bindExternalType(r *Result, p *Project, declarations []moduleDeclarations, item syntax.Item) {
	pending := func(reason string) { r.gap("compile.type-lookup-unverified", item.Type.Span, reason) }
	if p.typeMetadata == nil {
		r.gapWithReason(diagnostic.Unverified, "compile.type-lookup-unverified", item.Type.Span, "Type binding is unchecked; external metadata, if needed, has not been acquired")
		return
	}
	if !item.SimpleType {
		pending("Only a single plain identifier type-expression is checked")
		return
	}
	// This source slice contains only standard modules and no normalized UDTs or
	// Enums. Unknown declarations/attributes/recovery anywhere can hide tier 1/3
	// candidates, so never prove absence through them. Locals and procedures are
	// intentionally NOT candidates in the type binding context.
	for _, d := range declarations {
		if !d.complete {
			pending("Source type namespace declarations or attributes are incomplete")
			return
		}
	}
	if !p.referenceNamesKnown || !syntax.IsPlainIdentifier(p.name) {
		pending("The project namespace name set is incomplete or unsupported")
		return
	}
	// Check the full project tier without confusing a reference's name with its
	// types or assigning significance to the input name-set order.
	names := map[string]bool{strings.ToLower(p.name): true}
	for _, m := range p.modules {
		key := strings.ToLower(m.name)
		if !syntax.IsPlainIdentifier(m.name) || len(m.name) > 31 || names[key] {
			pending("Project module names are unsupported or collide in the project tier")
			return
		}
		names[key] = true
	}
	refNames := map[string]bool{}
	for _, name := range p.referenceNames {
		key := strings.ToLower(name)
		if !syntax.IsPlainIdentifier(name) || names[key] {
			pending("Reference project names are unsupported or collide in the project tier")
			return
		}
		names[key], refNames[key] = true, true
	}
	if names[strings.ToLower(item.Type.Text)] {
		// All higher source tiers are empty in this normalized slice. A project
		// or procedural-module expression is not a type (5.6.16.7). No lower-tier
		// metadata can rescue the selected project-tier match.
		r.Violations = append(r.Violations, Violation{Code: "compile.not-a-type", Span: item.Type.Span})
		return
	}
	refs := slices.Clone(p.typeMetadata.references)
	if len(refs) != len(refNames) {
		pending("Type metadata does not cover the independently supplied reference names")
		return
	}
	seenNames, identities, priorities := map[string]bool{}, map[string]bool{}, map[int]bool{}
	for _, ref := range refs {
		key := strings.ToLower(ref.name)
		if !syntax.IsPlainIdentifier(ref.name) || !refNames[key] || seenNames[key] || strings.TrimSpace(ref.identity) == "" || identities[ref.identity] || ref.priority <= 0 || priorities[ref.priority] {
			pending("Reference type identities or explicit precedence are missing, conflicting or inconsistent")
			return
		}
		seenNames[key], identities[ref.identity], priorities[ref.priority] = true, true, true
		ids := map[string]bool{}
		for _, m := range ref.modules {
			if !syntax.IsPlainIdentifier(m.name) || len(m.name) > 31 || strings.TrimSpace(m.identity) == "" || ids[m.identity] || m.kind != externalClass && m.kind != externalProcedural {
				pending("External module names, declaration identities or classifications are unsupported or inconsistent")
				return
			}
			ids[m.identity] = true
		}
	}
	// Tier 3 is empty under the above complete source-declaration gate. In tier
	// 4, a partial higher-priority namespace can still hide a winning match.
	slices.SortFunc(refs, func(a, b externalTypeReference) int { return cmp.Compare(a.priority, b.priority) })
	for _, ref := range refs {
		if !ref.modulesComplete {
			pending("A preceding or selected reference module namespace is incomplete")
			return
		}
		var matches []externalModule
		for _, m := range ref.modules {
			if strings.EqualFold(m.name, item.Type.Text) {
				matches = append(matches, m)
			}
		}
		if len(matches) > 1 {
			r.Violations = append(r.Violations, Violation{Code: "compile.ambiguous-type", Span: item.Type.Span})
			return
		}
		if len(matches) == 1 {
			match := matches[0]
			if match.kind != externalClass {
				r.Violations = append(r.Violations, Violation{Code: "compile.not-a-type", Span: item.Type.Span})
				return
			}
			r.typeBindings = append(r.typeBindings, externalTypeBinding{item.Name, item.Type, ref.name, ref.identity, ref.priority, match.identity})
			return
		}
	}
	// UDT/Enum member lookup and its additional restrictions are not implemented.
	// Only an explicitly known-empty final tier permits a negative conclusion.
	for _, ref := range refs {
		if !ref.typeMembersKnownEmpty {
			pending("Referenced UDT/Enum type-member namespaces have not been established as empty")
			return
		}
	}
	r.Violations = append(r.Violations, Violation{Code: "compile.type-not-found", Span: item.Type.Span})
}
