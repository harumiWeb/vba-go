package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

func (r *Result) assignmentLongBinding(proc, use syntax.Item) (syntax.Item, bool) {
	if use.Qualifier.Span.HasLocation() {
		return r.qualifiedLongBinding(proc, use, use.Qualifier, use.Member)
	}
	return r.bodyLongBinding(proc, use, use.Name.Text)
}

// This proves only the declaration referenced within the current procedure.
// It adds no argument forwarding, storage allocation or lifetime evidence.
func (r *Result) bodyLongBinding(proc, use syntax.Item, name string) (syntax.Item, bool) {
	if local, ok := precedingLongBinding(proc, use, name, true); ok {
		return local, true
	}
	// An ordinary search cannot succeed after the body search fails.
	return r.moduleLongBinding(proc, use, name)
}

func (r *Result) qualifiedLongBinding(proc, use syntax.Item, qualifier, member syntax.Atom) (syntax.Item, bool) {
	if r.qualifiedLong == nil {
		return syntax.Item{}, false
	}
	return r.qualifiedLong(proc, use, qualifier, member)
}

// longBinding extends the existing procedure-only proof by exactly one tier.
// Failure in an earlier tier is not absence: ByRef, unknown types, duplicates,
// implicit results and unknown scopes must never fall through to a module name.
func (r *Result) longBinding(proc, use syntax.Item, name string) (syntax.Item, bool) {
	if local, ok := precedingLong(proc, use, name); ok {
		return local, true
	}
	return r.moduleLongBinding(proc, use, name)
}

func (r *Result) moduleLongBinding(proc, use syntax.Item, name string) (syntax.Item, bool) {
	if !syntax.IsPlainIdentifier(name) || proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, name) {
		return syntax.Item{}, false
	}
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			return syntax.Item{}, false
		}
	}
	start, _ := use.Span.Bounds()
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) {
			return syntax.Item{}, false
		}
		localStart, _ := item.Span.Bounds()
		if item.Kind == syntax.Local && localStart < start && strings.EqualFold(item.Name.Text, name) {
			return syntax.Item{}, false
		}
	}
	d := r.moduleNames
	key := strings.ToLower(name)
	if !d.complete || !d.explicit || len(d.variables[key]) != 1 || len(d.procedures[key]) != 0 {
		return syntax.Item{}, false
	}
	return d.variables[key][0], true
}

// Known pairs prove a declaration conflict even when unrelated declarations are
// incomplete. They do not establish the rest of the module namespace as valid.
func checkModuleVariableCollisions(r *Result, module syntax.Module) {
	seen := map[string]syntax.Item{}
	for _, item := range module.Items {
		if item.Kind != syntax.ModuleVariable && item.Kind != syntax.Sub && item.Kind != syntax.Function {
			continue
		}
		key := strings.ToLower(item.Name.Text)
		if prior, ok := seen[key]; ok {
			if prior.Kind == syntax.ModuleVariable || item.Kind == syntax.ModuleVariable {
				r.Violations = append(r.Violations, Violation{"compile.duplicate-module-member", item.Name.Span, prior.Name.Span})
			}
		} else {
			seen[key] = item
		}
	}
}
