package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// StandardModuleBodyScope versions the six obligations, independently of CLI schemas.
const StandardModuleBodyScope = "standard-module-body-v1"

// BodySpecification identifies the exact normative basis of these obligations.
// It is not an acquired target profile or a Microsoft observation.
const BodySpecification = "MS-VBAL/3.0/2026-08-18/5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262"

// BodyCheck records one required obligation and its original source sites.
type BodyCheck struct {
	ID        string
	Complete  bool
	Locations []source.Span
	Gaps      []diagnostic.Diagnostic
}

// BodyResult is internal compiler evidence, independent of project coverage.
// All positions keep the original snapshot identity, including related sites.
type BodyResult struct {
	Scope, Specification string
	Checks               []BodyCheck
	Violations           []Violation
	Gaps                 []diagnostic.Diagnostic
	Shapes               []syntax.BodyShape
	Assignment           *BodyAssignmentEvidence
}

// BodyAssignmentEvidence reuses the existing checked Let fact and IR types.
// Target/declaration/literal sites in Fact and the builtin type site keep their
// distinct roles; consumers need not infer relationships from an unlabelled list.
type BodyAssignmentEvidence struct {
	Fact                   Assignment
	BuiltinType            syntax.Atom
	SourceType, TargetType string
}

func (r BodyResult) Complete() bool {
	if len(r.Checks) != 6 || len(r.Gaps) != 0 {
		return false
	}
	for _, c := range r.Checks {
		if !c.Complete {
			return false
		}
	}
	return true
}

func (r BodyResult) Verdict() string {
	if len(r.Violations) > 0 {
		return "invalid"
	}
	if r.Complete() {
		return "valid"
	}
	return "indeterminate"
}

// BodyInspection retains every ordinary project fact/gap alongside the narrower
// body proposition. It does not change reference knowledge or project coverage.
type BodyInspection struct {
	Project ProjectResult
	Body    BodyResult
}

func (r BodyInspection) Verdict() string {
	if len(r.Project.Violations) > 0 || r.Body.Verdict() == "invalid" {
		return "invalid"
	}
	return r.Body.Verdict()
}

// CheckStandardModuleBody explicitly requests ADR-0004 evidence. The normal
// CheckProject path and the saved comparison adapter do not select this mode.
func CheckStandardModuleBody(p *Project) (BodyInspection, error) {
	project, err := checkProject(p, true)
	if err != nil {
		return BodyInspection{}, err
	}
	b := BodyResult{Scope: StandardModuleBodyScope, Specification: BodySpecification, Shapes: project.bodyShapes}
	var whole []source.Span
	for _, m := range project.Modules {
		s, _ := m.Source.Span(0, len(m.Source.Text()))
		whole = append(whole, s)
		b.Violations = append(b.Violations, m.Result.Violations...)
		b.Gaps = append(b.Gaps, m.Result.Gaps...)
	}
	add := func(id string, ok bool, reason diagnostic.Reason, sites []source.Span) {
		c := BodyCheck{ID: id, Complete: ok, Locations: sites}
		if !ok {
			if len(sites) == 0 {
				sites = []source.Span{{}}
			}
			for _, s := range sites {
				g := diagnostic.Diagnostic{Code: diagnostic.Code("compile.body." + id), Kind: diagnostic.Incomplete, Reason: reason, Span: s, Message: "ADR-0004 obligation pending: " + id}
				c.Gaps = append(c.Gaps, g)
				b.Gaps = append(b.Gaps, g)
			}
		}
		b.Checks = append(b.Checks, c)
	}
	identityKnown := syntax.IsPlainIdentifier(p.name)
	for _, m := range p.modules {
		identityKnown = identityKnown && syntax.IsPlainIdentifier(m.name) && len(m.name) <= 31 && !strings.EqualFold(p.name, m.name) && m.attributesKnownEmpty
	}
	// Record independent shape/count/format and evidence failures separately.
	inputUnsupported := len(p.modules) != 1
	for _, m := range p.modules {
		inputUnsupported = inputUnsupported || m.standardExport
	}
	if inputUnsupported && !identityKnown {
		for _, s := range whole {
			b.Gaps = append(b.Gaps, diagnostic.Diagnostic{Code: "compile.body.input-shape", Kind: diagnostic.Incomplete, Reason: diagnostic.Unsupported, Span: s, Message: "Body scope requires one standard-module body"})
		}
	}
	inputReason := diagnostic.Unverified
	if inputUnsupported && identityKnown {
		inputReason = diagnostic.Unsupported
	}
	context := !inputUnsupported && identityKnown
	add("input-context", context, inputReason, whole)
	shape := len(p.modules) == 1 && project.bodyShapes[0].Complete
	shapeSites := whole
	if len(p.modules) == 1 && len(project.bodyShapes[0].Pending) > 0 {
		shapeSites = project.bodyShapes[0].Pending
	}
	var proc, local, assignment syntax.Item
	normalized := false
	if len(project.bodySyntax) == 1 {
		m := project.bodySyntax[0]
		if len(m.Recovery) == 0 && len(m.Items) == 2 && m.Items[0].Kind == syntax.Explicit && m.Items[1].Kind == syntax.Sub {
			proc = m.Items[1]
			if len(proc.Parameters) == 0 && !proc.Private && len(proc.Body) == 2 && proc.Body[0].Kind == syntax.Local && proc.Body[1].Kind == syntax.Assignment {
				local, assignment = proc.Body[0], proc.Body[1]
				normalized = true
			}
		}
	}
	shape = shape && normalized
	shapeReason := diagnostic.Unsupported
	if len(project.bodySyntax) == 1 && len(project.bodySyntax[0].Recovery) > 0 {
		shapeReason = diagnostic.Unverified
	}
	add("source-shape", shape, shapeReason, shapeSites)
	declarations := shape && context
	if declarations {
		names := []string{p.name, p.modules[0].name, proc.Name.Text, local.Name.Text}
		for i, name := range names {
			declarations = declarations && syntax.IsPlainIdentifier(name)
			for _, prior := range names[:i] {
				declarations = declarations && !strings.EqualFold(name, prior)
			}
		}
		ls, le := local.Span.Bounds()
		as, _ := assignment.Span.Bounds()
		declarations = declarations && ls < le && le <= as && strings.EqualFold(local.Type.Text, "Long") && len(project.Modules[0].Result.Violations) == 0
	}
	declSites := whole
	if normalized {
		declSites = []source.Span{proc.Name.Span, local.Name.Span, local.Type.Span}
	}
	add("declarations", declarations, diagnostic.Unverified, declSites)
	// Reuse checked source/declaration identities, source types and integer facts.
	// No second lookup, integer classifier or conversion rule is introduced.
	bound := false
	assigned := false
	var bindingSites []source.Span
	if declarations {
		r := project.Modules[0].Result
		ir := r.ir
		if ir != nil && len(ir.procedures) == 1 && len(ir.procedures[0].operations) == 1 {
			op := ir.procedures[0].operations[0]
			a := op.assignment
			id := boundID{local.Name.Span, boundLocalRole}
			if a != nil && a.integer != nil {
				fact := a.integer
				sym, exists := ir.symbols[id]
				bound = exists && sym.owner == ir.procedures[0].id && sym.kind == syntax.Local && strings.EqualFold(sym.typ.Text, "Long") && a.target.id == id && a.target.typ == "Long" && a.value.typ == "Integer" && fact.Declaration.Span == local.Name.Span && fact.Target.Span == assignment.Name.Span && fact.Literal.Span == assignment.Value.Span
				assigned = bound && op.span == assignment.Span && fact.Span == assignment.Span && a.value.site.Span == fact.Literal.Span && a.target.site.Span == fact.Target.Span
				if assigned {
					b.Assignment = &BodyAssignmentEvidence{Fact: *fact, BuiltinType: local.Type, SourceType: a.value.typ, TargetType: a.target.typ}
				}
				bindingSites = []source.Span{fact.Target.Span, fact.Declaration.Span, local.Type.Span, fact.Literal.Span}
			}
		}
	}
	if len(bindingSites) == 0 {
		bindingSites = whole
		if normalized {
			bindingSites = []source.Span{assignment.Name.Span, local.Name.Span, local.Type.Span, assignment.Value.Span}
		}
	}
	add("binding-types", bound, diagnostic.Unverified, bindingSites)
	add("assignment", assigned, diagnostic.Unverified, bindingSites)
	// Only the closed full-source shape AND the existing positive binding facts
	// justify non-use. Unknown project dependencies remain untouched above.
	add("unused-dependencies", shape && declarations && bound && assigned, diagnostic.Unverified, whole)
	return BodyInspection{Project: project, Body: b}, nil
}
