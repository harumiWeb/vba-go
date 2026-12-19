package compile

import (
	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type checkedExit struct {
	span      source.Span
	procedure syntax.Atom
	kind      syntax.Kind
	loop      source.Span
	doLoop    source.Span
}

// Procedure mismatches need known procedure and containing statement boundaries.
// Successful targets and Exit For absence proofs still need the complete scope.
// Expression conversion and reachability are independent of these facts.
func checkExits(r *Result, proc syntax.Item, known bool) {
	procedureKnown := known
	for _, item := range proc.Body {
		// An opaque procedure item can hide a boundary. An unsupported body
		// inside a known If/For does not change a sibling's procedure kind.
		if item.Kind == syntax.Unknown {
			procedureKnown = false
		}
		if syntax.UnverifiedScope(item) {
			known = false
		}
	}
	var check func([]syntax.Item, syntax.Kind, source.Span, source.Span, bool)
	check = func(items []syntax.Item, parent syntax.Kind, loop, doLoop source.Span, contextKnown bool) {
		for _, item := range items {
			if parent != syntax.Unknown && !syntax.StructuredBodyStatement(item, parent) {
				continue
			}
			switch item.Kind {
			case syntax.BlockIf, syntax.SingleCase:
				bodyKnown := contextKnown && !syntax.UnverifiedScope(item)
				check(item.Body, item.Kind, loop, doLoop, bodyKnown)
				check(item.Alternative, item.Kind, loop, doLoop, bodyKnown)
			case syntax.ForNext:
				check(item.Body, syntax.ForNext, item.Span, doLoop, contextKnown && !syntax.UnverifiedScope(item))
			case syntax.DoWhile:
				check(item.Body, syntax.DoWhile, loop, item.Span, contextKnown && !syntax.UnverifiedScope(item))
			case syntax.DoUntil:
				check(item.Body, syntax.DoUntil, loop, item.Span, contextKnown && !syntax.UnverifiedScope(item))
			}
			if item.Kind != syntax.ExitSub && item.Kind != syntax.ExitFunction && item.Kind != syntax.ExitFor && item.Kind != syntax.ExitDo {
				continue
			}
			if contextKnown && (item.Kind == syntax.ExitSub && proc.Kind != syntax.Sub || item.Kind == syntax.ExitFunction && proc.Kind != syntax.Function) {
				r.Violations = append(r.Violations, Violation{"compile.exit-procedure-mismatch", item.Span, proc.Name.Span})
				continue
			}
			if !known {
				r.gapWithReason(diagnostic.Unverified, "compile.exit-context-unverified", item.Span, "Exit requires complete enclosing procedure and supported body boundaries")
				continue
			}
			if item.Kind == syntax.ExitFor {
				if !loop.HasLocation() {
					r.Violations = append(r.Violations, Violation{"compile.exit-for-without-loop", item.Span, proc.Name.Span})
				} else {
					r.exits = append(r.exits, checkedExit{span: item.Span, kind: item.Kind, loop: loop})
				}
				continue
			}
			if item.Kind == syntax.ExitDo {
				if !doLoop.HasLocation() {
					r.Violations = append(r.Violations, Violation{"compile.exit-do-without-loop", item.Span, proc.Name.Span})
				} else {
					r.exits = append(r.exits, checkedExit{span: item.Span, kind: item.Kind, doLoop: doLoop})
				}
				continue
			}
			r.exits = append(r.exits, checkedExit{span: item.Span, procedure: proc.Name, kind: item.Kind})
		}
	}
	// For bodies may nest For or block If; each For replaces the nearest loop
	// target, while If retains it. Procedure exits use the enclosing procedure.
	check(proc.Body, syntax.Unknown, source.Span{}, source.Span{}, procedureKnown)
}

// A static termination fact, not an executable return or a result assignment.
// Exactly one target is present: procedure identity or containing For span.
// The loop target includes snapshot identity, never just counter spelling.
type boundExit struct {
	procedure boundID
	kind      syntax.Kind
	loop      source.Span
	doLoop    source.Span
}
