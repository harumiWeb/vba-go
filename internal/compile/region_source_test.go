package compile

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestRegionCodeSourceObligation(t *testing.T) {
	const explicit = "Option Explicit\n"
	incomplete := func(raw *syntax.Module, _ *Result) { raw.TokenInventoryComplete = false }
	for _, tc := range []struct {
		name, prefix           string
		edit                   func(*syntax.Module, *Result)
		keepChecked, keepBound bool
	}{
		{"inventory missing", "", incomplete, false, false},
		{"explicit inventory missing", explicit, incomplete, false, false},
		{"checked proof only", "", incomplete, true, false},
		{"Bound proof only", "", incomplete, false, true},
		{"both inventories missing", "", func(raw *syntax.Module, r *Result) {
			raw.TokenInventoryComplete = false
			r.sourceModule.TokenInventoryComplete = false
		}, false, false},
		{"checked inventory incomplete", "", func(_ *syntax.Module, r *Result) {
			r.sourceModule.TokenInventoryComplete = false
		}, true, true},
		{"parser recovery", explicit, func(raw *syntax.Module, _ *Result) {
			raw.Recovery = []diagnostic.Diagnostic{{Span: raw.Items[1].Span}}
		}, false, false},
		{"missing expression", "", func(raw *syntax.Module, _ *Result) {
			raw.MissingLetExpressions = []source.Span{raw.Items[0].Body[0].Span}
		}, false, false},
		{"duplicate procedure", "", func(raw *syntax.Module, _ *Result) {
			raw.Items = append(raw.Items, raw.Items[0])
		}, false, false},
		{"explicit call missing", explicit, func(raw *syntax.Module, _ *Result) {
			raw.Items[1].Body[0].Expression = nil
		}, false, false},
		{"foreign checked snapshot", "", func(_ *syntax.Module, r *Result) {
			r.sourceModule.Source, _ = source.NewSnapshot(r.sourceModule.Source.Text())
		}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The Bound marker does not exist before assembly.
			if !tc.keepBound || tc.keepChecked {
				r := checkRegionCodeForReview(t, tc.prefix+regionCode)
				raw := r.sourceModule
				symbols := boundSymbols(raw)
				tc.edit(&raw, &r)
				if !tc.keepChecked {
					r.declaredString = nil
				}
				if m := buildBoundModule(raw, &r, symbols); m.coverage.complete() || m.original != nil {
					t.Error("source not rejected before assembly")
				}
			}
			r := checkRegionCodeForReview(t, tc.prefix+regionCode)
			m := r.ir
			tc.edit(&m.original.module, &m.original.checks)
			if !tc.keepChecked {
				m.original.checks.declaredString = nil
			}
			if !tc.keepBound {
				m.declaredString = boundID{}
			}
			requireRegionCodePreparationRejection(t, m)
		})
	}
	t.Run("legacy explicit Left", func(t *testing.T) {
		text := explicit + strings.Replace(regionCode, "UCase$(Left$(Trim$(raw), 2))", "Left$(Trim$(raw), 2)", 1)
		r, err := checkRuntime(declaredStringInput(text))
		if err != nil || r.ir == nil || !r.ir.coverage.complete() || r.declaredString != nil {
			t.Fatalf("legacy check: %v, gaps=%v", err, r.Gaps)
		}
		if _, _, err := prepareCallableModule(r.ir, "RegionCode"); err != nil {
			t.Error(err)
		}
		if _, _, _, err := prepareLongFunction(r.ir, "RegionCode"); err != nil {
			t.Error(err)
		}
	})
}

func TestDeclaredStringObligationRespectsDirectiveSection(t *testing.T) {
	const (
		dim      = "Dim spare As Long\n"
		explicit = "Option Explicit\n"
		sum      = "Public Function Sum2(ByVal a As Long, ByVal b As Long) As Long\n    Sum2 = a + b\nEnd Function\n"
	)
	legacy := strings.Replace(regionCode, "UCase$(Left$(Trim$(raw), 2))", "Left$(Trim$(raw), 2)", 1)
	for _, tc := range []struct{ name, text, entry string }{
		{"declaration first", dim + explicit + sum, "Sum2"},
		{"interleaved", "' leading\n" + dim + "Dim hold As Long\n" + explicit + "Dim later As Long\n" + sum, "Sum2"},
		{"option first", explicit + dim + sum, "Sum2"},
		{"no variable", explicit + sum, "Sum2"},
		{"legacy string", dim + explicit + legacy, "RegionCode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, checkInput := range []func(Input) (Result, error){Check, checkRuntime} {
				r, err := checkInput(declaredStringInput(tc.text))
				if err != nil || r.ir == nil || !r.moduleNames.explicit || r.declaredString != nil || !r.ir.coverage.complete() {
					t.Fatalf("expected complete explicit module without closure: %v, gaps=%v", err, r.Gaps)
				}
				if _, _, err := prepareCallableModule(r.ir, tc.entry); err != nil {
					t.Error(err)
				}
				if _, _, _, err := prepareLongFunction(r.ir, tc.entry); err != nil {
					t.Error(err)
				}
			}
		})
	}
	for _, tc := range []struct{ name, text string }{
		{"after procedure", dim + sum + explicit},
		{"duplicate", explicit + dim + explicit + sum},
		{"malformed", dim + explicit + strings.Replace(sum, "a + b", "", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := checkRuntime(declaredStringInput(tc.text))
			if err != nil || r.ir == nil || r.ir.coverage.complete() || len(r.Gaps)+len(r.Violations) == 0 {
				t.Fatalf("expected source rejection: %v, gaps=%v, violations=%v", err, r.Gaps, r.Violations)
			}
			if _, _, err := prepareCallableModule(r.ir, "Sum2"); err == nil {
				t.Error("prepared an incomplete module")
			}
		})
	}
}
