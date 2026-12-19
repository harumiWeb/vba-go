package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// SumToStaticScope is an explicit, closed initial static verification profile.
const SumToStaticScope = "single-module-long-function-v1"

// LongFunctionFeaturesStaticScope checks a wider set of bound Long-function
// operations without changing the original SumTo profile contract.
const LongFunctionFeaturesStaticScope = "single-module-long-function-features-v1"

// StaticProfileInspection keeps the ordinary project result separate from the
// profile proposition. A profile success never changes project coverage.
type StaticProfileInspection struct {
	Scope   string
	Project ProjectResult
	Result  Result
	Gaps    []diagnostic.Diagnostic
	Checks  []ProfileCheck
}

type ProfileCheck struct {
	ID        string
	Complete  bool
	Locations []source.Span
}

func (r StaticProfileInspection) Complete() bool {
	if len(r.Gaps) != 0 || len(r.Result.Gaps) != 0 || r.hasViolations() || len(r.Checks) != 5 {
		return false
	}
	for _, check := range r.Checks {
		if !check.Complete {
			return false
		}
	}
	return r.Result.ir != nil && r.Result.ir.coverage.complete()
}

func (r StaticProfileInspection) hasViolations() bool {
	if len(r.Project.Violations) != 0 || len(r.Result.Violations) != 0 {
		return true
	}
	for _, module := range r.Project.Modules {
		if len(module.Result.Violations) != 0 {
			return true
		}
	}
	return false
}

func (r StaticProfileInspection) Verdict() string {
	if r.hasViolations() {
		return "invalid"
	}
	if r.Complete() {
		return "valid"
	}
	return "indeterminate"
}

// CheckStaticProfile reuses the normal parser, local binder, static checks and
// bound facts. Its shape gate intentionally depends on declaration roles and
// supported syntax kinds, never on procedure or variable spellings.
func CheckStaticProfile(p *Project) (StaticProfileInspection, error) {
	return checkStaticProfile(p, SumToStaticScope, true)
}

// CheckLongFunctionFeaturesProfile accepts the existing statically checked
// Long function forms without requiring the SumTo loop-plus-arithmetic slice.
func CheckLongFunctionFeaturesProfile(p *Project) (StaticProfileInspection, error) {
	return checkStaticProfile(p, LongFunctionFeaturesStaticScope, false)
}

func checkStaticProfile(p *Project, scope string, requireLoopArithmetic bool) (StaticProfileInspection, error) {
	project, err := checkProject(p, true)
	if err != nil {
		return StaticProfileInspection{}, err
	}
	inspection := StaticProfileInspection{Scope: scope, Project: project}
	if len(project.Modules) != 0 {
		inspection.Result = project.Modules[0].Result
	}
	add := func(id string, complete bool, sites ...source.Span) {
		inspection.Checks = append(inspection.Checks, ProfileCheck{ID: id, Complete: complete, Locations: sites})
		if !complete {
			if len(sites) == 0 {
				if len(project.Modules) != 0 {
					whole, _ := project.Modules[0].Source.Span(0, len(project.Modules[0].Source.Text()))
					sites = []source.Span{whole}
				}
			}
			for _, site := range sites {
				inspection.Gaps = append(inspection.Gaps, diagnostic.Diagnostic{Code: diagnostic.Code("compile.profile." + id), Kind: diagnostic.Incomplete, Reason: diagnostic.Unverified, Span: site, Message: "Initial static profile obligation pending: " + id})
			}
		}
	}

	inputOK := p != nil && len(p.modules) == 1 && !p.modules[0].standardExport && p.modules[0].attributesKnownEmpty && syntax.IsPlainIdentifier(p.name) && syntax.IsPlainIdentifier(p.modules[0].name) && len(p.modules[0].name) <= 31 && !strings.EqualFold(p.name, p.modules[0].name)
	add("closed-input", inputOK)
	if len(project.Modules) != 1 || len(project.bodySyntax) != 1 || len(project.bodyShapes) != 1 {
		add("source-and-static-coverage", false)
		add("long-function-shape", false)
		add("closed-name-resolution", false)
		add("bound-declarations-and-types", false)
		return inspection, nil
	}

	module := project.bodySyntax[0]
	local := project.Modules[0].Result
	whole, _ := module.Source.Span(0, len(module.Source.Text()))
	sourceComplete := module.TokenInventoryComplete && len(module.Recovery) == 0 && len(module.Items) == 2 && module.Items[0].Kind == syntax.Explicit && module.Items[1].Kind == syntax.Function && local.ir != nil && local.ir.coverage.complete() && len(local.Gaps) == 0
	add("source-and-static-coverage", sourceComplete, whole)

	shape := false
	closedNames := false
	types := false
	longValuesOnly := true
	resultAssignment := false
	usesLoop, arithmeticAssignment := false, false
	var shapeSites, nameSites, typeSites []source.Span
	if len(module.Items) == 2 && module.Items[1].Kind == syntax.Function && local.ir != nil {
		proc := module.Items[1]
		shape = !proc.Private && len(proc.Parameters) == 1 && strings.EqualFold(proc.Type.Text, "Long") && proc.Parameters[0].PassingMode == syntax.ByVal && strings.EqualFold(proc.Parameters[0].Type.Text, "Long") && proc.Parameters[0].Optional.Text == "" && proc.Parameters[0].ParamArray.Text == "" && len(local.ir.procedures) == 1
		shapeSites = []source.Span{proc.Span}
		locals := 0
		for _, item := range proc.Body {
			if item.Kind == syntax.Local {
				locals++
				shape = shape && strings.EqualFold(item.Type.Text, "Long")
				typeSites = append(typeSites, item.Type.Span)
			} else if item.Kind != syntax.ForNext && item.Kind != syntax.ArithmeticAssignment && item.Kind != syntax.Assignment && item.Kind != syntax.ValueAssignment {
				shape = false
				shapeSites = append(shapeSites, item.Span)
			}
		}
		if len(local.ir.procedures) == 1 {
			boundProc := local.ir.procedures[0]
			closedNames = len(boundProc.parameters) == 1 && boundProc.result != (boundID{}) && len(local.ir.symbols) == locals+3
			for id := range local.ir.symbols {
				if id.role == boundModuleVariableRole {
					closedNames = false
				}
				if id.role != boundProcedureRole && id.role != boundResultRole && id.role != boundParameterRole && id.role != boundLocalRole {
					closedNames = false
				}
			}
			var inspectValue func(boundValue)
			inspectValue = func(value boundValue) {
				if value.typ == "String" || value.intrinsic != intrinsic.Invalid {
					longValuesOnly = false
					typeSites = append(typeSites, value.site.Span)
				}
				if value.call != nil || value.declaration != (boundID{}) && value.declaration.role != boundLocalRole && value.declaration.role != boundParameterRole {
					closedNames = false
				}
				if value.binary != nil {
					inspectValue(value.binary.left)
					inspectValue(value.binary.right)
				}
				if value.group != nil {
					inspectValue(*value.group)
				}
				for _, argument := range value.arguments {
					inspectValue(argument)
				}
			}
			var inspectOperations func([]boundOperation)
			inspectOperations = func(operations []boundOperation) {
				for _, op := range operations {
					if op.call != nil || op.jump != nil || op.branch != nil || op.exit != nil {
						closedNames = false
					}
					if op.loop != nil {
						usesLoop = true
						if op.loop.counter.id.role != boundLocalRole {
							closedNames = false
						}
						inspectValue(op.loop.start.value)
						inspectValue(op.loop.limit.value)
						inspectValue(op.loop.step.value)
						inspectOperations(op.loop.body)
					}
					if op.assignment != nil {
						if op.assignment.target.id.role != boundLocalRole && op.assignment.target.id.role != boundResultRole {
							closedNames = false
						}
						inspectValue(op.assignment.value)
						if op.assignment.value.binary != nil {
							arithmeticAssignment = true
						}
						if op.assignment.target.id == boundProc.result {
							resultAssignment = true
						}
					}
				}
			}
			inspectOperations(boundProc.operations)
			types = len(boundProc.parameters) == 1 && strings.EqualFold(local.ir.symbols[boundProc.parameters[0]].typ.Text, "Long") && strings.EqualFold(local.ir.symbols[boundProc.result].typ.Text, "Long")
			for id, symbol := range local.ir.symbols {
				if (id.role == boundLocalRole || id.role == boundParameterRole || id.role == boundProcedureRole || id.role == boundResultRole) && !strings.EqualFold(symbol.typ.Text, "Long") {
					types = false
				}
			}
			types = types && longValuesOnly
		}
	}
	shape = shape && resultAssignment && (!requireLoopArithmetic || usesLoop && arithmeticAssignment)
	types = types && shape
	if len(nameSites) == 0 {
		nameSites = []source.Span{whole}
	}
	if len(typeSites) == 0 {
		typeSites = []source.Span{whole}
	}
	add("long-function-shape", shape, shapeSites...)
	add("closed-name-resolution", closedNames, nameSites...)
	add("bound-declarations-and-types", types, typeSites...)
	inspection.Result.Gaps = append(inspection.Result.Gaps, inspection.Gaps...)
	return inspection, nil
}
