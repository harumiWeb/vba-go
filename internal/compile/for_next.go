package compile

import (
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type checkedFor struct {
	span               source.Span
	counter, next      syntax.Atom // Resolved declarations, independently of references.
	start, limit, step *checkedExpression
	defaultStep        bool
}

func checkFor(r *Result, proc, item syntax.Item) {
	c := checkedFor{span: item.Span, defaultStep: item.For.Step == nil}
	defer func() { r.loops = append(r.loops, c) }()
	// Jumps into/out of a For need separate control-flow evidence. Never infer
	// initialization or a complete loop contract through those constructs.
	for _, sibling := range proc.Body {
		if sibling.Kind == syntax.Label || sibling.Kind == syntax.GoTo {
			r.gap("compile.for-control-unverified", item.Span, "Labels and jumps in a procedure containing For remain unchecked")
			return
		}
	}
	local, ok := precedingLong(proc, item, item.Name.Text)
	if !ok || local.Kind != syntax.Local || local.PassingMode != syntax.UnknownPassingMode {
		r.gap("compile.for-counter-unverified", item.Name.Span, "Counter requires a unique preceding Dim Long and complete procedure scope")
	} else {
		c.counter = local.Name
	}
	// 5.4.2.3 requires static Let-coercibility to Double, not to counter type.
	// checkArithmetic returns Integer/Long only; 5.5.1.1 permits both edges.
	c.start = checkArithmetic(r, proc, item, item.For.Start)
	c.limit = checkArithmetic(r, proc, item, item.For.Limit)
	if !c.defaultStep {
		c.step = checkArithmetic(r, proc, item, item.For.Step)
	}
	if name := item.For.NextName; name.Span.HasLocation() {
		nextItem := syntax.Item{Span: item.For.NextSite.Span}
		next, found := precedingLong(proc, nextItem, name.Text)
		if !found || next.Kind != syntax.Local || next.PassingMode != syntax.UnknownPassingMode || !c.counter.Span.HasLocation() {
			r.gap("compile.for-next-name-unverified", name.Span, "Next variable identity is not completely resolved")
		} else {
			c.next = next.Name
			if c.counter.Span != c.next.Span {
				r.Violations = append(r.Violations, Violation{"compile.for-next-mismatch", name.Span, item.Name.Span})
			}
		}
	}
}

// Each expression carries its source type and an independent Double-context
// conversion. A nil conversion is explicitly incomplete, never identity.
type boundForExpression struct {
	value      boundValue
	conversion *letConversion
}

type boundFor struct {
	counter            boundLocation
	start, limit, step boundForExpression
	defaultStep        bool // Specified Integer 1; no source span or evaluated value.
	nextName, nextSite syntax.Atom
	next               boundID
	body               []boundOperation
}

func makeBoundFor(item syntax.Item, c checkedFor, symbols map[boundID]boundSymbol, coverage *boundCoverage) *boundFor {
	b := &boundFor{counter: boundLocation{id: boundStorage(symbols, c.counter), site: item.Name}, defaultStep: c.defaultStep, nextName: item.For.NextName, nextSite: item.For.NextSite, next: boundStorage(symbols, c.next)}
	if b.counter.id == (boundID{}) {
		coverage.holes = append(coverage.holes, item.Name.Span)
	} else {
		b.counter.typ = "Long"
	}
	convert := func(expr *syntax.Expression, checked *checkedExpression) boundForExpression {
		e := boundForExpression{value: boundValue{site: expr.Site}}
		if checked != nil {
			if value, ok := makeBoundExpression(checked, symbols); ok {
				e.value = value
				e.conversion = &letConversion{value.typ, "Double"}
			}
		}
		if e.conversion == nil {
			coverage.holes = append(coverage.holes, expr.Site.Span)
		}
		return e
	}
	b.start, b.limit = convert(item.For.Start, c.start), convert(item.For.Limit, c.limit)
	if c.defaultStep {
		b.step = boundForExpression{value: boundValue{typ: "Integer"}, conversion: &letConversion{"Integer", "Double"}}
	} else {
		b.step = convert(item.For.Step, c.step)
	}
	if item.For.NextName.Span.HasLocation() && b.next == (boundID{}) {
		coverage.holes = append(coverage.holes, item.For.NextName.Span)
	}
	return b
}
