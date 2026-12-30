package compile

import (
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func checkObligationDecision(t *testing.T, module syntax.Module, r *Result, basis doubleIfSourceBasis,
	obligation, combined doubleIfObligation, route doubleIfAssemblyRoute) doubleIfAssemblyDecision {
	t.Helper()
	d := decideDoubleIfAssembly(module.Source, r.sourceModule.Source, r.runtimeVariantSlice, r.doubleEntrySnapshot, r.doubleIfSite)
	if d.sources.module.snapshot != module.Source || d.sources.checked.snapshot != r.sourceModule.Source ||
		d.sources.module.basis != basis || d.sources.module.obligation != obligation ||
		d.sources.obligation() != combined || d.route != route {
		t.Fatalf("source basis=%d obligation=%d combined=%d route=%d",
			d.sources.module.basis, d.sources.module.obligation, d.sources.obligation(), d.route)
	}
	if module.Source == r.sourceModule.Source &&
		(d.sources.module.procedure != d.sources.checked.procedure || d.sources.module.branch != d.sources.checked.branch) {
		t.Fatal("the same snapshot did not share the decision projection")
	}
	t.Logf("source basis=%d obligation=%d combined=%d guard route=G%d", basis, obligation, combined, route)
	return d
}

func obligationBuilds(raw syntax.Module, r *Result, symbols map[boundID]boundSymbol, subtotal *syntax.Item) [2]*boundModule {
	return [2]*boundModule{
		buildBoundModule(raw, r, symbols),
		assembleBoundModule(raw, r, symbols, subtotal),
	}
}

func checkObligationReject(t *testing.T, raw syntax.Module, r *Result, symbols map[boundID]boundSymbol, span source.Span) {
	t.Helper()
	guarded := guardDoubleIfAssembly(raw, r, symbols)
	if guarded == nil {
		t.Fatal("the guard delegated a required rejection")
	}
	requirePreassemblyHole(t, guarded, span)
	for _, built := range obligationBuilds(raw, r, symbols, nil) {
		requirePreassemblyHole(t, built, span)
	}
}

func checkObligationLegacy(t *testing.T, raw syntax.Module, r *Result, symbols map[boundID]boundSymbol, subtotal *syntax.Item) {
	t.Helper()
	if guardDoubleIfAssembly(raw, r, symbols) != nil {
		t.Fatal("expected delegation to legacy construction")
	}
	for _, built := range obligationBuilds(raw, r, symbols, subtotal) {
		if !built.coverage.complete() || built.original == nil || len(built.procedures) != 1 || built.doubleIfSnapshot.IsValid() {
			t.Fatal("expected completed legacy construction")
		}
	}
}

func checkObligationDedicated(t *testing.T, raw syntax.Module, r *Result, symbols map[boundID]boundSymbol) {
	t.Helper()
	guarded := guardDoubleIfAssembly(raw, r, symbols)
	built := obligationBuilds(raw, r, symbols, nil)
	for _, m := range [3]*boundModule{guarded, built[0], built[1]} {
		if m == nil || !m.coverage.complete() || m.original == nil || m.doubleIfSnapshot != raw.Source ||
			len(m.procedures) != 1 || len(m.procedures[0].operations) != 1 {
			t.Fatal("expected a complete dedicated procedure")
		}
		branch := m.procedures[0].operations[0].branch
		if branch == nil || len(branch.then) != 1 || len(branch.otherwise) != 1 {
			t.Fatal("expected one dedicated branch with one operation per arm")
		}
	}
}

func TestDoubleIfObligationLegacySources(t *testing.T) {
	t.Run("AC01", func(t *testing.T) {
		empty, err := source.NewSnapshot("")
		if err != nil {
			t.Fatal(err)
		}
		decision := inspectDoubleIfSource(empty)
		if decision.snapshot != empty || decision.basis != doubleIfSourceExcluded || decision.obligation != doubleIfNotRequired {
			t.Fatal("valid empty input was not excluded by its text")
		}
		text := "Option Explicit\nPublic Function Identity(ByVal n As Long) As Long\n    Identity = n\nEnd Function\n"
		r, err := Check(doubleInput(text))
		if err != nil {
			t.Fatal(err)
		}
		raw := r.sourceModule
		checkObligationDecision(t, raw, &r, doubleIfSourceExcluded, doubleIfNotRequired, doubleIfNotRequired, doubleIfDelegate)
		checkObligationLegacy(t, raw, &r, boundSymbols(raw), nil)
	})
	t.Run("AC02", func(t *testing.T) {
		r := subtotalChecked(t, totalSource)
		raw := r.sourceModule
		d := checkObligationDecision(t, raw, &r, doubleIfSourceProjected, doubleIfNotRequired, doubleIfNotRequired, doubleIfDelegate)
		if d.sources.module.procedure != nil {
			t.Fatal("mixed subtotal was mistaken for a two-Double declaration")
		}
		// The subtotal inventory requires preassembly facts. Its retained
		// checks deliberately omit the assembled ir on the outer Result.
		facts := &r.ir.original.checks
		checkObligationLegacy(t, raw, facts, r.ir.symbols, &raw.Items[1])
		requirePreassemblyHole(t, assembleBoundModule(raw, facts, r.ir.symbols, nil), raw.Items[1].Span)
	})
	for _, retained := range []bool{false, true} {
		name := "AC03"
		if retained {
			name = "AC04"
		}
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				name, text string
			}{
				{"straight", grossDoubleSource}, {"local", invoiceNetSource},
				{"true", pickDoubleHeader + "#If True Then\n    Pick = a\n#End If\nEnd Function\n"},
				{"false-else", pickDoubleHeader + "#If False Then\n    Pick = a\n#Else\n    Pick = b\n#End If\nEnd Function\n"},
				{"plain", pickDoubleHeader + "    Pick = a\nEnd Function\n"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r, err := checkRuntime(doubleInput(tc.text))
					if err != nil || r.ir == nil || !r.ir.coverage.complete() {
						t.Fatalf("legacy runtime check: %v, gaps %v", err, r.Gaps)
					}
					raw, facts := r.sourceModule, &r
					if retained {
						raw, facts = r.ir.original.module, &r.ir.original.checks
					}
					if facts.doubleEntrySnapshot.IsValid() == retained || facts.doubleIfSite.HasLocation() {
						t.Fatal("unexpected legacy provenance")
					}
					d := checkObligationDecision(t, raw, facts, doubleIfSourceProjected, doubleIfNotRequired, doubleIfNotRequired, doubleIfDelegate)
					if d.sources.module.procedure == nil || d.sources.module.branch != nil {
						t.Fatal("expected the legacy declaration without a dedicated branch")
					}
					checkObligationLegacy(t, raw, facts, r.ir.symbols, nil)
				})
			}
		})
	}
}

func TestDoubleIfObligationAdmission(t *testing.T) {
	t.Run("AC05", func(t *testing.T) {
		r := checkedCappedFee(t)
		live, err := parseSourceInContext(r.sourceModule.Source, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		if live.Items[1].Body[0].Condition == r.sourceModule.Items[1].Body[0].Condition {
			t.Fatal("control did not independently normalize the same snapshot")
		}
		for _, raw := range []syntax.Module{r.sourceModule, live} {
			checkObligationDecision(t, raw, &r, doubleIfSourceProjected, doubleIfRequired, doubleIfRequired, doubleIfAssemble)
			checkObligationDedicated(t, raw, &r, r.ir.symbols)
		}
	})
	t.Run("AC06", func(t *testing.T) {
		r := checkedCappedFee(t)
		raw, site := r.sourceModule, r.doubleIfSite
		r.runtimeVariantSlice, r.doubleEntrySnapshot, r.doubleIfSite = false, source.Snapshot{}, source.Span{}
		d := checkObligationDecision(t, raw, &r, doubleIfSourceProjected, doubleIfRequired, doubleIfRequired, doubleIfRejectAdmission)
		if d.sources.module.branch == nil || d.sources.module.branch.Span != site || len(r.conditions) != 1 || len(r.ValueAssignments) != 2 {
			t.Fatal("the fixed If obligation or the original finite facts were lost")
		}
		checkObligationReject(t, raw, &r, r.ir.symbols, site)
	})
	t.Run("AC07", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			edit func(*Result)
		}{
			{"mode", func(r *Result) { r.runtimeVariantSlice = false }},
			{"pin", func(r *Result) { r.doubleEntrySnapshot = source.Snapshot{} }},
			{"site", func(r *Result) { r.doubleIfSite = source.Span{} }},
			{"incorrect-site", func(r *Result) { r.doubleIfSite = r.sourceModule.Items[1].Span }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := checkedCappedFee(t)
				site := r.doubleIfSite
				tc.edit(&r)
				checkObligationDecision(t, r.sourceModule, &r, doubleIfSourceProjected, doubleIfRequired, doubleIfRequired, doubleIfRejectAdmission)
				checkObligationReject(t, r.sourceModule, &r, r.ir.symbols, site)
			})
		}
	})
	t.Run("AC08", func(t *testing.T) {
		r := checkedCappedFee(t)
		r.doubleEntrySnapshot = sameTextDoubleIfSource(t, r.sourceModule.Source).Source
		checkObligationDecision(t, r.sourceModule, &r, doubleIfSourceProjected, doubleIfRequired, doubleIfRequired, doubleIfRejectPin)
		checkObligationReject(t, r.sourceModule, &r, r.ir.symbols, r.doubleIfSite)
	})
	t.Run("AC09", func(t *testing.T) {
		for _, name := range []string{"raw", "checked", "symbol"} {
			t.Run(name, func(t *testing.T) {
				r := checkedCappedFee(t)
				raw := r.sourceModule
				switch name {
				case "raw":
					raw.Items[1].Body[0].Condition.Operator.Text = "<"
				case "checked":
					r.conditions[0].value.left.typ = "Long"
				case "symbol":
					delete(r.ir.symbols, r.ir.procedures[0].parameters[0])
				}
				checkObligationDecision(t, raw, &r, doubleIfSourceProjected, doubleIfRequired, doubleIfRequired, doubleIfAssemble)
				checkObligationReject(t, raw, &r, r.ir.symbols, r.doubleIfSite)
			})
		}
	})
}

func TestDoubleIfObligationStaticAndUnsupported(t *testing.T) {
	t.Run("AC10", func(t *testing.T) {
		input := doubleInput(cappedFeeFixture(t))
		single, err := Check(input)
		if err != nil {
			t.Fatal(err)
		}
		project, err := NewProjectWithReferenceNames("Capped", []ModuleInput{
			{Name: "Fees", Text: input.Text, AttributesKnownEmpty: true},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		multi, err := CheckProject(project)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []Result{single, multi.Modules[0].Result} {
			if r.moduleNames.complete || len(r.moduleNames.procedures["cappedfee"]) != 0 ||
				len(r.Gaps) == 0 || len(r.conditions) != 0 || len(r.ValueAssignments) != 0 {
				t.Fatal("static facts or catalog changed")
			}
			raw := r.sourceModule
			d := checkObligationDecision(t, raw, &r, doubleIfSourceProjected, doubleIfRequired, doubleIfRequired, doubleIfRejectAdmission)
			site := d.sources.module.branch.Span
			requirePreassemblyHole(t, r.ir, site)
			checkObligationReject(t, raw, &r, boundSymbols(raw), site)
		}
		got, err := ExecuteFunction(t.Context(), input, "CappedFee", doubleArguments(9, 0.125), 8, ExecutionCheckBasic)
		requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
	})
	t.Run("AC11", func(t *testing.T) {
		for _, tc := range []struct {
			name, old, replacement string
			end                    int
		}{
			{"then-product", "CappedFee = rate", "CappedFee = rate * rate", 118},
			{"else-product", "CappedFee = amount", "CappedFee = amount * amount", 118},
			{"same-formal", "amount > rate", "amount > amount", 120},
		} {
			t.Run(tc.name, func(t *testing.T) {
				text := strings.Replace(cappedFeeFixture(t), tc.old, tc.replacement, 1)
				input := doubleInput(text)
				r, err := checkRuntime(input)
				if err != nil || len(r.Gaps) == 0 {
					t.Fatalf("unsupported source: %v, gaps %v", err, r.Gaps)
				}
				raw, symbols := r.sourceModule, boundSymbols(r.sourceModule)
				d := checkObligationDecision(t, raw, &r, doubleIfSourceProjected, doubleIfNotRequired, doubleIfNotRequired, doubleIfDelegate)
				if d.sources.module.procedure == nil || d.sources.module.branch != nil || guardDoubleIfAssembly(raw, &r, symbols) != nil {
					t.Fatal("unsupported shape did not delegate")
				}
				for _, built := range obligationBuilds(raw, &r, symbols, nil) {
					if built.coverage.complete() || built.original == nil || built.doubleIfSnapshot.IsValid() {
						t.Fatal("expected the ordinary unsupported construction")
					}
				}
				got, err := ExecuteFunction(t.Context(), input, "CappedFee", doubleArguments(9, 0.125), 8, ExecutionCheckRuntime)
				failure := requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
				if lo, hi := failure.Span.Bounds(); lo != 105 || hi != tc.end {
					t.Fatalf("unsupported span=[%d,%d)", lo, hi)
				}
			})
		}
	})
	t.Run("AC12", func(t *testing.T) {
		for _, name := range []string{"site-on-legacy", "pin-on-static", "pin-on-nondouble"} {
			t.Run(name, func(t *testing.T) {
				text := grossDoubleSource
				if name == "pin-on-nondouble" {
					text = "Option Explicit\nPublic Function Identity(ByVal n As Long) As Long\n    Identity = n\nEnd Function\n"
				}
				r, err := checkRuntime(doubleInput(text))
				if err != nil {
					t.Fatal(err)
				}
				basis := doubleIfSourceProjected
				switch name {
				case "site-on-legacy":
					r.doubleEntrySnapshot = source.Snapshot{}
					r.doubleIfSite = r.sourceModule.Items[1].Span
				case "pin-on-static":
					r.runtimeVariantSlice = false
				case "pin-on-nondouble":
					basis = doubleIfSourceExcluded
					r.doubleEntrySnapshot = r.sourceModule.Source
				}
				raw := r.sourceModule
				checkObligationDecision(t, raw, &r, basis, doubleIfNotRequired, doubleIfNotRequired, doubleIfRejectConflict)
				checkObligationReject(t, raw, &r, boundSymbols(raw), r.doubleIfSite)
			})
		}
	})
}

func TestDoubleIfObligationUnavailableSources(t *testing.T) {
	t.Run("AC13", func(t *testing.T) {
		for _, missing := range []string{"module", "checked"} {
			t.Run(missing, func(t *testing.T) {
				r := checkedCappedFee(t)
				raw, ifSite := r.sourceModule, r.doubleIfSite
				r.runtimeVariantSlice, r.doubleEntrySnapshot, r.doubleIfSite = false, source.Snapshot{}, source.Span{}
				if missing == "module" {
					raw.Source = source.Snapshot{}
					d := checkObligationDecision(t, raw, &r, doubleIfSourceMissing, doubleIfUndetermined, doubleIfUndetermined, doubleIfRejectSource)
					if d.sources.checked.basis != doubleIfSourceProjected || d.sources.checked.obligation != doubleIfRequired {
						t.Fatal("remaining checked source was not confirmed")
					}
					checkObligationReject(t, raw, &r, r.ir.symbols, source.Span{})
				} else {
					r.sourceModule.Source = source.Snapshot{}
					d := checkObligationDecision(t, raw, &r, doubleIfSourceProjected, doubleIfRequired, doubleIfUndetermined, doubleIfRejectSource)
					if d.sources.checked.basis != doubleIfSourceMissing {
						t.Fatal("missing checked source was treated as valid")
					}
					checkObligationReject(t, raw, &r, r.ir.symbols, ifSite)
				}
			})
		}
	})
	t.Run("AC14", func(t *testing.T) {
		for _, hasPin := range []bool{false, true} {
			r := checkedCappedFee(t)
			if !hasPin {
				r.doubleEntrySnapshot = source.Snapshot{}
			}
			r.runtimeVariantSlice, r.doubleIfSite = false, source.Span{}
			r.sourceModule.Source = source.Snapshot{}
			d := checkObligationDecision(t, r.sourceModule, &r, doubleIfSourceMissing, doubleIfUndetermined, doubleIfUndetermined, doubleIfRejectSource)
			if hasPin && (d.pinOnly.snapshot != r.doubleEntrySnapshot || d.pinOnly.basis != doubleIfSourceProjected ||
				d.pinOnly.obligation != doubleIfRequired) || !hasPin && d.pinOnly.basis != doubleIfSourceMissing {
				t.Fatal("reference-only pin decision is inconsistent")
			}
			checkObligationReject(t, r.sourceModule, &r, r.ir.symbols, source.Span{})
		}
	})
	t.Run("AC15", func(t *testing.T) {
		for _, name := range []string{"capped", "subtotal"} {
			t.Run(name, func(t *testing.T) {
				var r Result
				obligation := doubleIfRequired
				if name == "capped" {
					r = checkedCappedFee(t)
				} else {
					r = subtotalChecked(t, totalSource)
					obligation = doubleIfNotRequired
				}
				r.doubleEntrySnapshot, r.doubleIfSite = source.Snapshot{}, source.Span{}
				raw := sameTextDoubleIfSource(t, r.sourceModule.Source)
				d := checkObligationDecision(t, raw, &r, doubleIfSourceProjected, obligation, doubleIfUndetermined, doubleIfRejectSource)
				if d.sources.checked.basis != doubleIfSourceProjected || d.sources.checked.obligation != obligation ||
					d.sources.module.projection.Source == d.sources.checked.projection.Source {
					t.Fatal("the two different source handles did not get separate decisions")
				}
				site := raw.Items[1].Span
				if name == "capped" {
					site = raw.Items[1].Body[0].Span
				}
				checkObligationReject(t, raw, &r, boundSymbols(raw), site)
			})
		}
	})
	t.Run("AC16", func(t *testing.T) {
		r := checkedCappedFee(t)
		src := r.sourceModule.Source
		for _, module := range []syntax.Module{{}, sameTextDoubleIfSource(t, src)} {
			failed := inspectDoubleIfProjection(src, module, nil, nil)
			pair := doubleIfSourcePair{failed, failed}
			if failed.snapshot != src || failed.basis != doubleIfProjectionFailed || pair.obligation() != doubleIfUndetermined ||
				pair.route(true, src, r.doubleIfSite) != doubleIfRejectSource {
				t.Fatal("failed projection was mistaken for proven absence")
			}
		}
		failed := doubleIfSourceCheck{snapshot: src, obligation: doubleIfObligation(255)}
		if (doubleIfSourcePair{failed, failed}).route(true, src, r.doubleIfSite) != doubleIfRejectSource {
			t.Fatal("an unknown obligation delegated")
		}
		t.Log("invalid and foreign projections independently yielded undetermined and G0")
	})
}
