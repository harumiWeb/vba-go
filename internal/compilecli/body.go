package compilecli

import (
	"fmt"
	"slices"

	"github.com/harumiWeb/vba-go/internal/compile"
)

func (e *envelope) selectBody() {
	e.SchemaVersion = 2
	e.Scope = new(compile.StandardModuleBodyScope)
	e.BodyResult = &scopedResult{Scope: compile.StandardModuleBodyScope, Diagnostics: []finding{}}
	e.ProjectResult = &scopedResult{Scope: scope, Diagnostics: []finding{}}
}

func verdictExit(verdict string) int {
	switch verdict {
	case "valid":
		return 0
	case "invalid":
		return 1
	default:
		return 3
	}
}

// body projects compiler-owned completion evidence, never reconstructing VBA
// shape, binding, types or dependency usage in the CLI.
func (e *envelope) body(r compile.BodyInspection) error {
	if r.Body.Scope != compile.StandardModuleBodyScope || r.Body.Specification != compile.BodySpecification {
		return fmt.Errorf("compiler returned an unknown body evidence contract")
	}
	e.finish()
	e.ProjectResult = &scopedResult{Scope: scope, Verdict: e.Verdict, Coverage: e.Coverage, Diagnostics: e.Diagnostics}
	local := r.Project
	local.Modules = slices.Clone(local.Modules)
	for i := range local.Modules {
		local.Modules[i].Result = compile.Result{}
	}
	local.Violations, local.Gaps = r.Body.Violations, r.Body.Gaps
	b := *e
	b.Diagnostics = []finding{}
	if err := b.project(local); err != nil {
		return err
	}
	b.finish()
	ids := []string{"input-context", "source-shape", "declarations", "binding-types", "assignment", "unused-dependencies"}
	if len(r.Body.Checks) != len(ids) {
		return fmt.Errorf("compiler returned an incomplete body check set")
	}
	for i, c := range r.Body.Checks {
		if c.ID != ids[i] {
			return fmt.Errorf("compiler returned an unknown body check %q", c.ID)
		}
		check := bodyCheck{ID: c.ID, Complete: c.Complete, Locations: []*location{}, Reasons: []string{}}
		for _, s := range c.Locations {
			if !s.HasLocation() {
				check.Locations = append(check.Locations, nil)
				continue
			}
			index := slices.IndexFunc(r.Project.Modules, func(m compile.ModuleResult) bool { return m.Source == s.Source() })
			if index < 0 {
				return fmt.Errorf("compiler returned an unowned body check location")
			}
			start, end := s.Bounds()
			text := s.Source().Text()
			check.Locations = append(check.Locations, &location{e.Sources[index].ID, start, end, display{bytePoint(text, start), bytePoint(text, end)}})
		}
		// Reuse the ordinary diagnostic projection/classification for each
		// obligation's gaps as well as the aggregate body gaps.
		g := b
		g.Diagnostics = []finding{}
		local.Violations, local.Gaps = nil, c.Gaps
		if err := g.project(local); err != nil {
			return err
		}
		g.finish()
		check.Reasons = g.Coverage.Reasons
		if !c.Complete && len(check.Reasons) == 0 {
			check.Reasons = []string{"unverified"}
		}
		b.Coverage.Checks = append(b.Coverage.Checks, check)
	}
	// A missing obligation can never become success through an empty diagnostic
	// list, even if a future compiler accidentally omits its pending diagnostic.
	if !r.Body.Complete() && b.Coverage.Complete {
		b.Coverage.Complete = false
		b.Coverage.Reasons = []string{"unverified"}
		if *b.Verdict != "invalid" {
			b.Verdict = new("indeterminate")
		}
	}
	e.BodyResult = &scopedResult{Scope: r.Body.Scope, Verdict: b.Verdict, Coverage: b.Coverage, Diagnostics: b.Diagnostics}
	// Preserve every diagnostic of both propositions, including shared facts.
	// Ownership remains explicit in the two nested result objects.
	aggregate := r.Project
	aggregate.Violations = append(slices.Clone(aggregate.Violations), r.Body.Violations...)
	aggregate.Gaps = append(slices.Clone(aggregate.Gaps), r.Body.Gaps...)
	e.Diagnostics = []finding{}
	if err := e.project(aggregate); err != nil {
		return err
	}
	e.Verdict, e.Coverage = b.Verdict, b.Coverage
	if *e.ProjectResult.Verdict == "invalid" {
		e.Verdict = new("invalid")
	}
	return nil
}

// staticProfile preserves project diagnostics as a nested result while the
// explicit profile receives its own independent static verdict.
func (e *envelope) staticProfile(r compile.StaticProfileInspection) error {
	if r.Project.Modules == nil || len(r.Project.Modules) != len(e.Sources) || len(r.Project.Modules) == 0 {
		return fmt.Errorf("compiler returned an inconsistent profile module set")
	}
	e.finish()
	e.ProjectResult = &scopedResult{Scope: scope, Verdict: e.Verdict, Coverage: e.Coverage, Diagnostics: e.Diagnostics}
	profile := *e
	profile.Diagnostics = []finding{}
	profile.Verdict = nil
	profile.Coverage = nil
	profile.ProjectResult = nil
	profile.Scope = new(compile.SumToStaticScope)
	modules := slices.Clone(r.Project.Modules)
	modules[0].Result = r.Result
	if err := profile.project(compile.ProjectResult{Modules: modules, Violations: r.Project.Violations}); err != nil {
		return err
	}
	profile.finish()
	checks := make([]bodyCheck, 0, len(r.Checks))
	for _, item := range r.Checks {
		check := bodyCheck{ID: item.ID, Complete: item.Complete, Locations: []*location{}, Reasons: []string{}}
		for _, site := range item.Locations {
			if !site.HasLocation() {
				check.Locations = append(check.Locations, nil)
				continue
			}
			start, end := site.Bounds()
			check.Locations = append(check.Locations, &location{e.Sources[0].ID, start, end, display{bytePoint(site.Source().Text(), start), bytePoint(site.Source().Text(), end)}})
		}
		if !item.Complete {
			check.Reasons = slices.Clone(profile.Coverage.Reasons)
			if len(check.Reasons) == 0 {
				check.Reasons = []string{"unverified"}
			}
		}
		checks = append(checks, check)
	}
	if !r.Complete() && *profile.Verdict == "valid" {
		profile.Verdict = new("indeterminate")
		profile.Coverage = &coverage{Complete: false, Reasons: []string{"unverified"}}
	}
	loweringSupport, runtimeSupport := compile.LongFunctionExecutionSupport(r)
	e.Scope = new(r.Scope)
	e.Verdict, e.Coverage, e.Diagnostics = profile.Verdict, profile.Coverage, profile.Diagnostics
	e.ProfileResult = &staticProfileResult{
		Scope: r.Scope, Verdict: profile.Verdict, Coverage: profile.Coverage,
		Checks: checks, Diagnostics: profile.Diagnostics,
		LoweringSupport: loweringSupport, RuntimeSupport: runtimeSupport, MicrosoftObservation: "not_observed",
	}
	return nil
}
