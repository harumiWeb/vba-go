package compile

import (
	"errors"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func sameTextDoubleIfSource(t *testing.T, original source.Snapshot) syntax.Module {
	t.Helper()
	other, err := source.NewSnapshot(original.Text())
	if err != nil || other == original {
		t.Fatalf("new snapshot: %v", err)
	}
	module, err := parseSourceInContext(other, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	return module
}

func TestDoubleIfSourceIdentityBeforeAssembly(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Result, *syntax.Module, syntax.Module)
	}{
		{"foreign-live-module", func(_ *Result, live *syntax.Module, foreign syntax.Module) { *live = foreign }},
		{"foreign-checked-module", func(r *Result, _ *syntax.Module, foreign syntax.Module) { r.sourceModule = foreign }},
		{"foreign-live-condition", func(_ *Result, live *syntax.Module, foreign syntax.Module) {
			live.Items[1].Body[0].Condition.Operator = foreign.Items[1].Body[0].Condition.Operator
		}},
		{"foreign-live-arm", func(_ *Result, live *syntax.Module, foreign syntax.Module) {
			live.Items[1].Body[0].Alternative[0].Value = foreign.Items[1].Body[0].Alternative[0].Value
		}},
		{"foreign-formal-token", func(_ *Result, live *syntax.Module, foreign syntax.Module) {
			live.Items[1].Parameters[0].Passing = foreign.Items[1].Parameters[0].Passing
		}},
		{"foreign-checked-operator", func(r *Result, _ *syntax.Module, foreign syntax.Module) {
			r.conditions[0].value.operator = foreign.Items[1].Body[0].Condition.Operator
		}},
		{"foreign-checked-leaf", func(r *Result, _ *syntax.Module, foreign syntax.Module) {
			r.conditions[0].value.left.site = foreign.Items[1].Body[0].Condition.Left.Site
		}},
		{"foreign-checked-declaration", func(r *Result, _ *syntax.Module, foreign syntax.Module) {
			r.conditions[0].value.right.declaration = foreign.Items[1].Parameters[1].Name
		}},
		{"foreign-symbol-type", func(r *Result, _ *syntax.Module, foreign syntax.Module) {
			id := r.ir.procedures[0].parameters[0]
			symbol := r.ir.symbols[id]
			symbol.typ = foreign.Items[1].Parameters[0].Type
			r.ir.symbols[id] = symbol
		}},
		{"missing-site-and-inconsistent-raw", func(r *Result, live *syntax.Module, _ syntax.Module) {
			r.doubleIfSite = source.Span{}
			live.Items[1].Body[0].Condition.Operator.Text = "<"
			r.conditions[0].value.left.typ = "Long"
		}},
		{"missing-site-pin-and-raw", func(r *Result, live *syntax.Module, _ syntax.Module) {
			r.doubleIfSite, r.doubleEntrySnapshot = source.Span{}, source.Snapshot{}
			live.Items[1].Body = nil
			r.sourceModule = *live
		}},
		{"missing-live-snapshot-and-site", func(r *Result, live *syntax.Module, _ syntax.Module) {
			r.doubleIfSite = source.Span{}
			live.Source = source.Snapshot{}
		}},
		{"disputed-snapshots-without-site", func(r *Result, live *syntax.Module, foreign syntax.Module) {
			r.doubleIfSite = source.Span{}
			*live, r.sourceModule = foreign, foreign
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedCappedFee(t)
			live, err := parseSourceInContext(r.sourceModule.Source, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			tc.edit(&r, &live, sameTextDoubleIfSource(t, live.Source))
			for _, built := range []*boundModule{
				buildBoundModule(live, &r, r.ir.symbols),
				assembleBoundModule(live, &r, r.ir.symbols, nil),
			} {
				if built.coverage.complete() || len(built.coverage.holes) != 1 || built.original != nil || len(built.procedures) != 0 {
					t.Fatal("expected an assembly coverage hole before any retained evidence or procedure")
				}
			}
		})
	}
}

func TestDoubleIfSourceIdentityDuringPrepare(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*boundModule, *boundProcedure, *boundIf, syntax.Module)
	}{
		{"foreign-retained-module", func(m *boundModule, _ *boundProcedure, _ *boundIf, f syntax.Module) { m.original.module = f }},
		{"foreign-retained-checked-module", func(m *boundModule, _ *boundProcedure, _ *boundIf, f syntax.Module) {
			m.original.checks.sourceModule = f
		}},
		{"foreign-retained-raw-leaf", func(m *boundModule, _ *boundProcedure, _ *boundIf, f syntax.Module) {
			m.original.module.Items[1].Body[0].Condition.Right.Site = f.Items[1].Body[0].Condition.Right.Site
		}},
		{"foreign-operator", func(_ *boundModule, _ *boundProcedure, b *boundIf, f syntax.Module) {
			b.condition.binary.operator = f.Items[1].Body[0].Condition.Operator
		}},
		{"foreign-checked-root", func(m *boundModule, _ *boundProcedure, _ *boundIf, f syntax.Module) {
			m.original.checks.conditions[0].value.site = f.Items[1].Body[0].Condition.Site
		}},
		{"foreign-bound-leaf", func(_ *boundModule, _ *boundProcedure, b *boundIf, f syntax.Module) {
			b.condition.binary.left.site = f.Items[1].Body[0].Condition.Left.Site
		}},
		{"foreign-bound-leaf-declaration", func(_ *boundModule, _ *boundProcedure, b *boundIf, f syntax.Module) {
			b.condition.binary.right.declaration.declaration = f.Items[1].Parameters[1].Name.Span
		}},
		{"foreign-target", func(_ *boundModule, _ *boundProcedure, b *boundIf, f syntax.Module) {
			b.then[0].assignment.target.site = f.Items[1].Body[0].Body[0].Name
		}},
		{"foreign-live-association", func(_ *boundModule, _ *boundProcedure, b *boundIf, f syntax.Module) {
			b.then[0].assignment.association.expression.site = f.Items[1].Body[0].Body[0].Value
		}},
		{"foreign-slot-order-id", func(_ *boundModule, p *boundProcedure, _ *boundIf, f syntax.Module) {
			p.parameters[0].declaration = f.Items[1].Parameters[0].Name.Span
		}},
		{"foreign-procedure-execution-site", func(_ *boundModule, p *boundProcedure, _ *boundIf, f syntax.Module) {
			p.execution.span = f.Items[1].Span
		}},
		{"missing-sites-and-raw-branch", func(m *boundModule, _ *boundProcedure, _ *boundIf, _ syntax.Module) {
			m.doubleIfSite, m.original.checks.doubleIfSite = source.Span{}, source.Span{}
			m.original.module.Items[1].Body = nil
		}},
		{"correlated-foreign-operator", func(m *boundModule, _ *boundProcedure, b *boundIf, f syntax.Module) {
			op := f.Items[1].Body[0].Condition.Operator
			m.original.module.Items[1].Body[0].Condition.Operator = op
			m.original.checks.conditions[0].value.operator = op
			b.condition.binary.operator = op
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := checkedCappedFee(t)
			m := r.ir
			p := &m.procedures[0]
			tc.edit(m, p, p.operations[0].branch, sameTextDoubleIfSource(t, m.source))
			programs, entry, err := prepareCallableModule(m, "CappedFee")
			failure, ok := errors.AsType[*ExecutionError](err)
			if programs != nil || entry != 0 || !ok || failure.Code != ExecutionUnsupported {
				t.Fatalf("callable preparation returned entry=%d error=%v", entry, err)
			}
			program, proc, slots, err := prepareFunctionWithTargets(m, "CappedFee", nil, false)
			failure, ok = errors.AsType[*ExecutionError](err)
			if program != nil || proc != nil || slots != nil || !ok || failure.Code != ExecutionUnsupported {
				t.Fatalf("direct preparation returned error=%v", err)
			}
		})
	}
}
