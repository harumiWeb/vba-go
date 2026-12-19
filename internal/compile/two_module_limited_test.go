package compile

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
)

func TestFiniteApplicabilityCounterexamples(t *testing.T) {
	inspect := func(t *testing.T, caller string) twoModuleObservations {
		t.Helper()
		p, err := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Caller", caller, true}, {"Provider", proofProvider, true}}, []string{"VBA"})
		if err != nil {
			t.Fatal(err)
		}
		_, observations, err := inspectTwoModuleObservations(p, nil)
		if err != nil {
			t.Fatal(err)
		}
		return observations
	}
	state := func(t *testing.T, observations twoModuleObservations, id string, want observationState) {
		t.Helper()
		for _, module := range observations.checks.modules {
			for _, rule := range module.rules {
				if rule.id == id {
					got := observationPending
					if rule.checked {
						got = observationChecked
					}
					if got != want {
						t.Fatalf("%s state=%s want=%s", id, got, want)
					}
					return
				}
			}
		}
		for _, record := range observations.records {
			if record.id == id {
				if record.state != want {
					t.Fatalf("%s state=%s want=%s", id, record.state, want)
				}
				return
			}
		}
		t.Fatalf("missing independent evidence %q", id)
	}
	t.Run("date-string-tokens-absent", func(t *testing.T) {
		comment := "' quote \" and date #1/2/2000# are comment text\n" + proofCaller
		clean := inspect(t, comment)
		state(t, clean, "date-string-tokens-absent", observationChecked)
		for i, module := range clean.checks.modules {
			if !module.syntax.TokenInventoryComplete || len(module.syntax.StringDateTokens) != 0 || module.syntax.Source != clean.context.modules[i].snapshot {
				t.Fatalf("comment text entered or detached from CST token inventory: module=%d syntax=%+v", i, module.syntax)
			}
		}
		locale := strings.Replace(proofCaller, "x = 1", "x = CLng(\"1,5\")", 1)
		withString := inspect(t, locale)
		// The reported original-input premise does not reproduce: this concrete
		// caller no longer matches the normalized subset either. The new token
		// evidence independently keeps the row pending as required.
		state(t, withString, "module-0/normalized-subset", observationPending)
		state(t, withString, "date-string-tokens-absent", observationPending)
		legacy, ok := applicabilityEvidence(withString, "both/normalized-subset")
		if !ok || len(legacy) != 2 || legacy[0].state != observationPending || legacy[1].state != observationChecked {
			t.Fatalf("Pass 1's concrete legacy evidence did not reproduce: found=%t records=%+v", ok, legacy)
		}
		if len(withString.checks.modules[0].syntax.StringDateTokens) != 1 {
			t.Fatalf("O03-locale original CST string leaf not found: %+v", withString.checks.modules[0].syntax.StringDateTokens)
		}
		date := strings.Replace(proofCaller, "x = 1", "x = #1/2/2000#", 1)
		withDate := inspect(t, date)
		state(t, withDate, "date-string-tokens-absent", observationPending)
		if len(withDate.checks.modules[0].syntax.StringDateTokens) != 1 || withDate.checks.modules[0].syntax.StringDateTokens[0].Span.Source() != withDate.checks.modules[0].input.source {
			t.Fatalf("date literal token lacks original source identity: %+v", withDate.checks.modules[0].syntax.StringDateTokens)
		}
		recovery := strings.Replace(proofCaller, "Calculate(x)", "Calculate(x", 1)
		withRecovery := inspect(t, recovery)
		state(t, withRecovery, "date-string-tokens-absent", observationPending)
		if withRecovery.checks.modules[0].syntax.TokenInventoryComplete {
			t.Fatal("parser recovery incorrectly certified token absence")
		}
		p, err := NewProjectWithReferenceNames("Demo", []ModuleInput{{"Caller", proofCaller, true}, {"Provider", proofCaller, true}}, []string{"VBA"})
		if err != nil {
			t.Fatal(err)
		}
		_, duplicateRoles, err := inspectTwoModuleObservations(p, nil)
		if err != nil {
			t.Fatal(err)
		}
		state(t, duplicateRoles, "date-string-tokens-absent", observationPending)
	})
	t.Run("let-coercion-static", func(t *testing.T) {
		positive := inspect(t, proofCaller)
		state(t, positive, "function-value-to-long-local", observationChecked)
		state(t, positive, "function-value-let", observationChecked)
		locale := strings.Replace(proofCaller, "x = Provider.Calculate(x)", "x = CLng(\"1,5\")", 1)
		negative := inspect(t, locale)
		state(t, negative, "function-value-to-long-local", observationPending)
		state(t, negative, "function-value-let", observationPending)
		state(t, negative, "date-string-tokens-absent", observationPending)
	})
	t.Run("simple-value-evaluation", func(t *testing.T) {
		positive := inspect(t, proofCaller)
		state(t, positive, "integer-to-long-local", observationChecked)
		state(t, positive, "function-value-to-long-local", observationChecked)
		state(t, positive, "function-value-let", observationChecked)
		locale := strings.Replace(proofCaller, "x = Provider.Calculate(x)", "x = CLng(\"1,5\")", 1)
		negative := inspect(t, locale)
		state(t, negative, "function-value-to-long-local", observationPending)
		state(t, negative, "function-value-let", observationPending)
		state(t, negative, "date-string-tokens-absent", observationPending)
	})
}

func TestFiniteApplicabilityMatrixHasIndependentEvidence(t *testing.T) {
	rows, err := finiteApplicabilityRows()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 20 {
		t.Fatalf("specification-derived applicability rows=%d", len(rows))
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
		if row.Section == "" || row.Rule == "" || row.AppliesWhen == "" || row.Rationale == "" || row.EvidenceID == "" || row.TestID == "" {
			t.Fatalf("incomplete applicability row: %+v", row)
		}
		if row.ID == "date-string-tokens-absent" && row.EvidenceID != "both/date-string-tokens-absent" {
			t.Fatalf("date/string absence row is not tied to token inventory: %+v", row)
		}
		focusedCases := map[string]string{
			"date-string-tokens-absent": "TestFiniteApplicabilityCounterexamples/date-string-tokens-absent",
			"let-coercion-static":       "TestFiniteApplicabilityCounterexamples/let-coercion-static",
			"simple-value-evaluation":   "TestFiniteApplicabilityCounterexamples/simple-value-evaluation",
		}
		if want, focused := focusedCases[row.ID]; focused && row.TestID != want {
			t.Fatalf("row %s names expectation %q; focused semantic case is %q", row.ID, row.TestID, want)
		}
	}
	for _, id := range ids {
		if slices.Contains(ids[:slices.Index(ids, id)], id) {
			t.Fatalf("duplicate applicability row id %q", id)
		}
	}
}

func TestTwoModuleLimitedSafeHoldAndHeldGates(t *testing.T) {
	inputs := []ModuleInput{{Name: "Caller", Text: proofCaller, AttributesKnownEmpty: true}, {Name: "Provider", Text: proofProvider, AttributesKnownEmpty: true}}
	assumptions := func(modules []ModuleInput) LimitedAssumptions {
		a := LimitedAssumptions{
			Version: 1, Supplier: "fixture supplier", Basis: "fixture source record", TargetProject: "Demo",
			SourceProject: true, SourceSetComplete: true, ReferenceNamesBasis: "complete project reference list",
			LibraryPresent: true, LibraryName: "VBA", LibraryBasis: "VBA standard library is included",
			HostNoninterfering: true, HostScope: "all-bindings-in-target", HostBasis: "all operand bindings were considered",
			HostMechanisms: map[string]string{},
		}
		for _, mechanism := range limitedHostMechanisms {
			a.HostMechanisms[mechanism] = mechanism + ": all operands across tiers; no same-tier or earlier-tier candidate changes the unique binding"
		}
		for _, input := range modules {
			sum := sha256.Sum256([]byte(input.Text))
			a.TargetModules = append(a.TargetModules, LimitedModuleAssumption{
				Name: input.Name, ByteLength: len(input.Text), SHA256: hex.EncodeToString(sum[:]), Kind: "standard-body",
				LogicalNameBasis: "module logical name from source project inventory", AttributeBasis: "source export confirms no additional attributes",
			})
		}
		return a
	}
	newProject := func(t *testing.T, modules []ModuleInput, names []string) *Project {
		t.Helper()
		p, err := NewProjectWithReferenceNames("Demo", modules, names)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Run("version-one prose cannot discharge unresolved gates", func(t *testing.T) {
		p := newProject(t, inputs, []string{"VBA"})
		got, err := CheckTwoModuleLimited(p, assumptions(inputs))
		if err != nil || got.Result != "insufficient" || !limitedReason(got, "finite-obligations-unverified") || !limitedReason(got, "host-noninterference-unverified") {
			t.Fatalf("result=%s reasons=%+v err=%v", got.Result, got.Reasons, err)
		}
		if len(got.Project.Gaps) == 0 || got.Inspection.context.projectIdentity != p.identity || got.Inspection.checks.projectIdentity != p.identity || got.Inspection.structure.projectIdentity != p.identity {
			t.Fatal("insufficient result erased ordinary gaps or mixed invocation identity")
		}
		rows, err := finiteApplicabilityRows()
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			var audit *LimitedObligation
			for i := range got.Obligations {
				if got.Obligations[i].Group == "applicability-audit" && got.Obligations[i].ID == row.ID {
					audit = &got.Obligations[i]
					break
				}
			}
			if audit == nil || (audit.State != string(observationChecked) && audit.State != string(observationPending)) || !strings.Contains(audit.Basis, row.EvidenceID) {
				t.Fatalf("spec row %s lost same-run evidence/source mapping: row=%+v audit=%+v", row.ID, row, audit)
			}
			if audit.State == string(observationChecked) && !audit.Span.HasLocation() {
				t.Fatalf("checked spec row %s has no original source span", row.ID)
			}
		}
		var hostObligations []LimitedObligation
		for _, obligation := range got.Obligations {
			if strings.HasPrefix(obligation.ID, "host/") && strings.Contains(obligation.ID, "/operand-") {
				hostObligations = append(hostObligations, obligation)
			}
		}
		if len(hostObligations) != len(got.Inspection.operands)*len(limitedHostMechanisms) {
			t.Fatalf("host mapping count=%d operands=%d mechanisms=%d", len(hostObligations), len(got.Inspection.operands), len(limitedHostMechanisms))
		}
		for i, operand := range got.Inspection.operands {
			for j, mechanism := range limitedHostMechanisms {
				obligation := hostObligations[i*len(limitedHostMechanisms)+j]
				start, end := obligation.Span.Bounds()
				wantStart, wantEnd := operand.use.Bounds()
				if !strings.Contains(obligation.ID, "host/"+mechanism+"/operand-") || obligation.State != string(observationPending) || obligation.Span.Source() != operand.use.Source() || start != wantStart || end != wantEnd || !strings.Contains(obligation.Basis, "selected-tier="+operand.tier) {
					t.Fatalf("host operand mapping lost mechanism/tier/source evidence: %+v operand=%+v", obligation, operand)
				}
				if operand.declaration != (boundID{}) {
					if len(obligation.Bindings) != 1 || obligation.Bindings[0].Source() != operand.declaration.declaration.Source() {
						t.Fatalf("host operand mapping lost original declaration ID: %+v operand=%+v", obligation, operand)
					}
					gotStart, gotEnd := obligation.Bindings[0].Bounds()
					wantStart, wantEnd := operand.declaration.declaration.Bounds()
					if gotStart != wantStart || gotEnd != wantEnd {
						t.Fatalf("host operand mapping changed declaration span: %+v operand=%+v", obligation, operand)
					}
				}
			}
		}
	})
	t.Run("one-sided target and reference discrepancies stay held", func(t *testing.T) {
		cases := []struct {
			name string
			edit func(*LimitedAssumptions)
		}{
			{name: "project identity", edit: func(a *LimitedAssumptions) { a.TargetProject = "Other" }},
			{name: "target order", edit: func(a *LimitedAssumptions) {
				a.TargetModules[0], a.TargetModules[1] = a.TargetModules[1], a.TargetModules[0]
			}},
			{name: "single source hash", edit: func(a *LimitedAssumptions) { a.TargetModules[0].SHA256 = strings.Repeat("0", sha256.Size*2) }},
			{name: "declaration kind", edit: func(a *LimitedAssumptions) { a.TargetModules[0].Kind = "class" }},
			{name: "missing host mechanism declaration", edit: func(a *LimitedAssumptions) { a.HostMechanisms["external-library"] = "" }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				a := assumptions(inputs)
				tc.edit(&a)
				p := newProject(t, inputs, []string{"VBA"})
				got, err := CheckTwoModuleLimited(p, a)
				if err != nil || got.Result != "insufficient" {
					t.Fatalf("result=%s reasons=%+v err=%v", got.Result, got.Reasons, err)
				}
			})
		}
	})
	for _, tc := range []struct {
		name    string
		literal string
		prefix  string
		newline string
		swap    bool
		rename  bool
	}{
		{name: "zero", literal: "0", newline: "\n"},
		{name: "upper boundary", literal: "32767", newline: "\n"},
		{name: "renamed roles", literal: "1", newline: "\n", rename: true},
		{name: "swapped and source layout", literal: "1", prefix: "\ufeff' 注釈😀\n", newline: "\r\n", swap: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			variant := append([]ModuleInput(nil), inputs...)
			variant[0].Text = strings.Replace(variant[0].Text, "x = 1", "x = "+tc.literal, 1)
			if tc.rename {
				rename := strings.NewReplacer("Provider", "Supplier", "Calculate", "EchoLong", " x", " localValue", "(x)", "(localValue)", "Probe", "Entry", "ByVal n As", "ByVal value As", " = n", " = value")
				variant[0].Text, variant[1].Text, variant[1].Name = rename.Replace(variant[0].Text), rename.Replace(variant[1].Text), "Supplier"
			}
			for i := range variant {
				variant[i].Text = strings.ReplaceAll(tc.prefix+variant[i].Text, "\n", tc.newline)
			}
			if tc.swap {
				variant[0], variant[1] = variant[1], variant[0]
			}
			p := newProject(t, variant, []string{"VBA"})
			got, err := CheckTwoModuleLimited(p, assumptions(variant))
			if err != nil || got.Result != "insufficient" || !limitedReason(got, "finite-obligations-unverified") || !limitedReason(got, "host-noninterference-unverified") {
				t.Fatalf("result=%s reasons=%+v err=%v", got.Result, got.Reasons, err)
			}
		})
	}
	t.Run("unverified environment stays insufficient", func(t *testing.T) {
		p := newProject(t, inputs, nil)
		a := assumptions(inputs)
		a.LibraryPresent = false
		a.HostMechanisms["external-library"] = "Excel is not installed"
		got, err := CheckTwoModuleLimited(p, a)
		if err != nil || got.Result != "insufficient" || !limitedReason(got, "standard-library-unverified") || !limitedReason(got, "host-noninterference-unverified") {
			t.Fatalf("result=%s reasons=%+v err=%v", got.Result, got.Reasons, err)
		}
	})
	t.Run("callee addition is outside finite form", func(t *testing.T) {
		outside := append([]ModuleInput(nil), inputs...)
		outside[1].Text = strings.Replace(outside[1].Text, "Public Function", "Public Const Extra As Long = 1\nPublic Function", 1)
		outside[1].Name = "Provider"
		p := newProject(t, outside, []string{"VBA"})
		got, err := CheckTwoModuleLimited(p, assumptions(outside))
		if err != nil || got.Result != "insufficient" || !limitedReason(got, "finite-obligations-unverified") {
			t.Fatalf("result=%s reasons=%+v err=%v", got.Result, got.Reasons, err)
		}
	})
	t.Run("independent project violation wins", func(t *testing.T) {
		p := newProject(t, inputs, []string{"VBA", "Provider"})
		got, err := CheckTwoModuleLimited(p, assumptions(inputs))
		if err != nil || got.Result != "violation" || len(got.Project.Violations) == 0 {
			t.Fatalf("result=%s reasons=%+v violations=%+v err=%v", got.Result, got.Reasons, got.Project.Violations, err)
		}
	})
}

func limitedReason(result LimitedCheckResult, code string) bool {
	for _, reason := range result.Reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}
