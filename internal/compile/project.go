package compile

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/parser"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// ModuleInput describes an abstract named standard-module body. Name supplies
// logical VB_Name identity, not evidence of an imported header. As with Input,
// AttributesKnownEmpty asserts only the absence of additional attributes.
type ModuleInput struct {
	Name, Text           string
	AttributesKnownEmpty bool
}

type projectModule struct {
	name                 string
	source               source.Snapshot
	attributesKnownEmpty bool
	standardExport       bool
}

// Project owns a fixed, in-memory source project with standard modules only.
// A caller can separately assert a complete reference name set. The private
// type-name experiment can additionally receive explicit reference module
// metadata; member/signature metadata and runtime hosts remain unavailable.
// Construction does not validate VBA semantics or close a member namespace.
// Separate private synthetic target-name evidence can exclude one value name;
// type metadata and reference names alone never provide that evidence.
type Project struct {
	identity             *byte // Private identity shared only by owned metadata views.
	name                 string
	modules              []projectModule
	referenceNames       []string
	referenceNamesKnown  bool
	typeMetadata         *externalTypeMetadata
	nameEvidence         []targetNameEvidence
	conditionalConstants []conditionalConstant
}

// NewProjectWithReferenceNames additionally asserts that names enumerates ALL
// reference project names participating in the project namespace tier, including
// implicit references when applicable. The caller must establish completeness;
// nil here is an explicit empty set, unlike NewProject's unknown set. Names are
// copied, never resolved against the machine. This says nothing about referenced
// members, order, signatures, host metadata, or project validity.
func NewProjectWithReferenceNames(name string, modules []ModuleInput, names []string) (*Project, error) {
	p, err := NewProject(name, modules)
	if err != nil {
		return nil, err
	}
	p.referenceNames = slices.Clone(names)
	p.referenceNamesKnown = true
	return p, nil
}

// NewProject copies the module list and gives every module its own immutable
// source identity, even when two bodies are byte-identical. Invalid UTF-8 is an
// input processing error; uncertain names/attributes remain compile gaps.
func NewProject(name string, modules []ModuleInput) (*Project, error) {
	if len(modules) == 0 {
		return nil, errors.New("compile: project requires at least one standard module")
	}
	p := &Project{name: name, identity: new(byte)}
	for _, m := range modules {
		snapshot, err := source.NewSnapshot(m.Text)
		if err != nil {
			return nil, fmt.Errorf("compile: module %q: %w", m.Name, err)
		}
		p.modules = append(p.modules, projectModule{name: m.Name, source: snapshot, attributesKnownEmpty: m.AttributesKnownEmpty})
	}
	return p, nil
}

// NewProjectFromStandardExports accepts explicitly identified UTF-8 standard
// module exports. Filenames are not inputs and additional attributes remain
// unknown. CheckProject obtains names only from complete supported CST headers.
func NewProjectFromStandardExports(name string, texts []string) (*Project, error) {
	inputs := make([]ModuleInput, len(texts))
	for i, text := range texts {
		inputs[i].Text = text
	}
	p, err := NewProject(name, inputs)
	if err != nil {
		return nil, err
	}
	for i := range p.modules {
		p.modules[i].standardExport = true
	}
	return p, nil
}

// ModuleResult associates local checks and their positions with the exact
// project-owned module revision. Duplicate names never merge module results.
type ModuleResult struct {
	Name   string
	Source source.Snapshot
	Result Result
}

// ProjectResult keeps module-local evidence separate from project-level facts
// and gaps. Even gap-free module results cannot establish project validity.
type ProjectResult struct {
	ir         *boundProject
	bodySyntax []syntax.Module // Populated only for the explicit internal body inspection.
	bodyShapes []syntax.BodyShape
	Modules    []ModuleResult
	Violations []Violation
	Gaps       []diagnostic.Diagnostic
}

// CheckProject collects module declarations before checking any procedure body.
// It checks limited local statements, distinct supported module names and a narrow
// set of qualified procedure calls, qualified accessible module Long variables,
// and same-module simple Function Long values
// with required ByVal Long parameters, plus simple external class type names when private metadata is
// supplied. Private synthetic target-name evidence can additionally establish
// absence for simple assignment targets. Whole-project verification remains pending.
func CheckProject(p *Project) (ProjectResult, error) {
	return checkProject(p, false)
}

func checkProject(p *Project, inspectBody bool) (ProjectResult, error) {
	return checkProjectWithStructure(p, inspectBody, nil)
}

func checkProjectWithStructure(p *Project, inspectBody bool, proof *projectStructureProof) (ProjectResult, error) {
	return checkProjectInspected(p, inspectBody, proof, nil)
}

func checkProjectInspected(p *Project, inspectBody bool, proof *projectStructureProof, checks *twoModuleCheckProof) (ProjectResult, error) {
	if p == nil || len(p.modules) == 0 {
		return ProjectResult{}, errors.New("compile: project requires at least one standard module")
	}
	r := ProjectResult{Gaps: []diagnostic.Diagnostic{
		{Code: "compile.project-checks-unverified", Kind: diagnostic.Incomplete, Reason: diagnostic.Unsupported, Message: "Only limited local, module identity, qualified procedure/module variable and same-module Function call/value checks have been checked; project-wide semantics remain unverified"},
		{Code: "compile.references-unverified", Kind: diagnostic.Incomplete, Reason: diagnostic.Unverified, Message: "Ordered reference member/signature metadata, including implicit references, has not been acquired"},
	}}
	modules := make([]syntax.Module, len(p.modules))
	declarations := make([]moduleDeclarations, len(p.modules))
	// Resolved names are local to this inspection; project snapshots and input
	// provenance remain immutable across repeated CheckProject calls.
	resolved := slices.Clone(p.modules)
	nameSites := make([]source.Span, len(p.modules))
	var shapes []syntax.BodyShape
	if checks != nil {
		shapes = make([]syntax.BodyShape, len(p.modules))
	}
	constants := p.conditionalBooleans()
	for i, m := range p.modules {
		var parsed syntax.Module
		var err error
		if m.standardExport {
			var doc *parser.Document
			doc, err = parser.ParseStandardModuleSnapshot(m.source)
			if err == nil {
				var name syntax.Atom
				parsed, name, err = doc.StandardExportSyntax(constants)
				doc.Close()
				resolved[i].name, nameSites[i] = name.Text, name.Span
			}
		} else {
			if inspectBody || checks != nil {
				var doc *parser.Document
				doc, err = parser.ParseStandardModuleSnapshot(m.source)
				if err == nil {
					parsed, err = doc.SyntaxWithProjectConditionalBooleans(constants)
					if err == nil && inspectBody {
						var shape syntax.BodyShape
						shape, err = doc.StandardModuleBodyShape()
						r.bodyShapes = append(r.bodyShapes, shape)
					}
					if err == nil && checks != nil {
						parsed = moduleSyntaxForCheck(parsed, false)
						provider := len(parsed.Items) == 2 && parsed.Items[1].Kind == syntax.Function
						shapes[i], err = doc.TwoModuleCheckShape(provider)
					}
					doc.Close()
				}
			} else {
				parsed, err = parseSourceWithConditionalBooleans(m.source, constants)
			}
		}
		if inspectBody && m.standardExport {
			r.bodyShapes = append(r.bodyShapes, syntax.BodyShape{})
		}
		if err != nil {
			return ProjectResult{}, fmt.Errorf("compile: module %q: %w", m.name, err)
		}
		modules[i] = moduleSyntaxForCheck(parsed, false)
		declarations[i] = collectDeclarations(resolved[i], modules[i])
	}
	// Existing project binders consult module identity on their Project view.
	view := *p
	view.modules = resolved
	p = &view
	if proof != nil {
		proof.captureInputs(p, nameSites)
	}
	r.Violations = projectStructureViolations(p, nameSites, proof)
	for i, m := range p.modules {
		in := Input{ProjectName: p.name, ModuleName: m.name, AttributesKnownEmpty: m.attributesKnownEmpty}
		local := checkWithBindings(in, modules[i], func(r *Result, proc, call syntax.Item) {
			bindQualifiedCall(r, p, declarations, i, proc, call)
		}, func(r *Result, item syntax.Item) {
			bindExternalType(r, p, declarations, item)
		}, func(proc, use syntax.Item, qualifier, member syntax.Atom) (syntax.Item, bool) {
			target, _ := resolveQualifiedModule(p, declarations, i, proc, use, qualifier)
			if target < 0 {
				return syntax.Item{}, false
			}
			d := declarations[target]
			key := strings.ToLower(member.Text)
			if !d.explicit || len(d.variables[key]) != 1 || len(d.procedures[key]) != 0 {
				return syntax.Item{}, false
			}
			variable := d.variables[key][0]
			return variable, !variable.Private || target == i
		}, false)
		if m.standardExport && !nameSites[i].HasLocation() {
			whole, _ := m.source.Span(0, len(m.source.Text()))
			local.gap("compile.export-name-unverified", whole, "No unique supported standard-module VB_Name header established; filename is not name evidence")
		}
		checkUndeclaredTargets(&local, p, declarations, i, modules[i])
		r.Modules = append(r.Modules, ModuleResult{m.name, m.source, local})
	}
	r.ir = buildBoundProject(modules, &r)
	if checks != nil {
		checks.capture(p, modules, shapes, r)
	}
	if inspectBody {
		r.bodySyntax = modules
	}
	return r, nil
}
