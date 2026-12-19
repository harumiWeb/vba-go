package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Labels form a procedure-local namespace, independent of expression lookup.
// Do not use source text or project/reference member lookup to resolve them.
func checkLabels(r *Result, proc syntax.Item, known bool) {
	hasLabels := false
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) || item.Kind == syntax.BlockIf || item.Kind == syntax.ForNext {
			known = false
		}
		if item.Kind == syntax.Label || item.Kind == syntax.GoTo {
			hasLabels = true
		}
	}
	if !hasLabels {
		return
	}
	if !known {
		r.gap("compile.label-scope-unverified", proc.Span, "Procedure label namespace or enclosing boundaries are incomplete")
		return
	}
	labels := map[string][]syntax.Atom{}
	for _, item := range proc.Body {
		if item.Kind != syntax.Label {
			continue
		}
		key := strings.ToLower(item.Name.Text)
		if prior := labels[key]; len(prior) > 0 {
			r.Violations = append(r.Violations, Violation{"compile.duplicate-label", item.Name.Span, prior[0].Span})
		}
		labels[key] = append(labels[key], item.Name)
	}
	for _, item := range proc.Body {
		if item.Kind == syntax.Label && len(labels[strings.ToLower(item.Name.Text)]) == 1 {
			r.labels = append(r.labels, item.Name)
		}
	}
	for _, item := range proc.Body {
		if item.Kind != syntax.GoTo {
			continue
		}
		targets := labels[strings.ToLower(item.Name.Text)]
		switch len(targets) {
		case 0:
			r.Violations = append(r.Violations, Violation{"compile.undefined-label", item.Name.Span, proc.Name.Span})
		case 1:
			r.Jumps = append(r.Jumps, Jump{Span: item.Span, Reference: item.Name, Declaration: targets[0]})
			// Duplicate definitions are already a violation; never choose one.
		}
	}
}
