package compile

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// finiteApplicability is the reviewed, specification-derived denominator for
// the closed Caller/Provider shapes. A row can close only with its same-run
// checker record and source-backed execution evidence.
//
//go:embed finite_applicability.json
var finiteApplicabilityJSON []byte

type finiteApplicabilityRow struct {
	ID, Section, Rule, AppliesWhen, Rationale, EvidenceID, TestID string
}

func finiteApplicabilityRows() ([]finiteApplicabilityRow, error) {
	var rows []finiteApplicabilityRow
	if err := json.Unmarshal(finiteApplicabilityJSON, &rows); err != nil {
		return nil, fmt.Errorf("compile: decode finite applicability matrix: %w", err)
	}
	return rows, nil
}

// LimitedAssumptions is an invocation-local supplier declaration. Its fields
// are never evidence that the described workbook or host was acquired.
type LimitedAssumptions struct {
	Version             int
	Supplier            string
	Basis               string
	TargetProject       string
	TargetModules       []LimitedModuleAssumption
	SourceProject       bool
	SourceSetComplete   bool
	ReferenceNamesBasis string
	LibraryPresent      bool
	LibraryName         string
	LibraryBasis        string
	HostNoninterfering  bool
	HostScope           string
	HostMechanisms      map[string]string
	HostBasis           string
}

type LimitedModuleAssumption struct {
	Name, SHA256, Kind, LogicalNameBasis, AttributeBasis string
	ByteLength                                           int
}

type LimitedCheckResult struct {
	Project             ProjectResult
	Result              string
	Reasons             []LimitedReason
	Inspection          twoModuleObservations
	Groups              []LimitedGroupSummary
	Obligations         []LimitedObligation
	AssumptionsPath     string
	AssumptionsSHA256   string
	AssumptionsOriginal []byte
}

type LimitedObligation struct {
	Group, ID, Section, State, Basis string
	Span                             source.Span
	Bindings                         []source.Span
	BindingRoles                     []string
}

type LimitedGroupSummary struct {
	Name, State string
	Count       int
}

type LimitedReason struct {
	Code  string
	Span  source.Span
	Basis string
}

var limitedHostMechanisms = [...]string{
	"direct-publication", "external-library", "predefined-project", "global-default-instance",
}

// CheckTwoModuleLimited runs the ordinary project inspection and all captured
// finite proofs exactly once, then evaluates only the ADR's opt-in conditional.
func CheckTwoModuleLimited(p *Project, a LimitedAssumptions) (LimitedCheckResult, error) {
	r, o, err := inspectTwoModuleObservations(p, nil)
	if err != nil {
		return LimitedCheckResult{}, err
	}
	result := LimitedCheckResult{Project: r, Inspection: o, Result: "insufficient", Obligations: flattenLimitedObligations(o)}
	add := func(code string, span source.Span, basis string) {
		result.Reasons = append(result.Reasons, LimitedReason{code, span, basis})
	}
	gate := func(group, id, section, state string, span source.Span, basis string) {
		result.Obligations = append(result.Obligations, LimitedObligation{Group: group, ID: id, Section: section, State: state, Basis: basis, Span: span})
	}
	gateOperand := func(id, mechanism string, operand operandObservation, text string) {
		obligation := LimitedObligation{
			Group: "dependencies-attribution", ID: "host/" + mechanism + "/" + id,
			Section: "2.7.2/2.7.3/5.6.10", State: string(observationPending),
			Basis: fmt.Sprintf("supplier text=%q; selected-tier=%s; same/earlier-tier candidates, uniqueness, and claim truth remain unverified", text, operand.tier),
			Span:  operand.use,
		}
		if operand.declaration != (boundID{}) {
			obligation.Bindings = append(obligation.Bindings, operand.declaration.declaration)
			obligation.BindingRoles = append(obligation.BindingRoles, boundRoleName(operand.declaration.role))
		}
		result.Obligations = append(result.Obligations, obligation)
	}
	whole := func(i int) source.Span {
		m := p.modules[i]
		sp, _ := m.source.Span(0, len(m.source.Text()))
		return sp
	}
	if a.Version != 1 || strings.TrimSpace(a.Supplier) == "" || strings.TrimSpace(a.Basis) == "" {
		add("source-context-unverified", source.Span{}, "assumption version, supplier, and basis must be present")
	}
	sourceClaim := a.SourceProject && a.SourceSetComplete && strings.TrimSpace(a.TargetProject) != ""
	if sourceClaim {
		gate("input-structure", "source-set-complete", "4.1", string(observationClaimed), source.Span{}, "supplier declares the submitted pair is the complete source project")
	} else {
		gate("input-structure", "source-set-complete", "4.1", string(observationPending), source.Span{}, "complete source-project declaration is absent")
	}
	if len(a.TargetModules) != len(p.modules) || a.TargetProject != p.name {
		add("attribution-mismatch", source.Span{}, "assumption target must match the project and submitted module count")
		gate("input-structure", "target-snapshot-identity", "4.1/4.2", string(observationPending), source.Span{}, "ordered target modules do not match this inspection")
	} else {
		for i, m := range p.modules {
			x := a.TargetModules[i]
			sum := sha256.Sum256([]byte(m.source.Text()))
			if x.Name != m.name || x.ByteLength != len(m.source.Text()) || !strings.EqualFold(x.SHA256, hex.EncodeToString(sum[:])) || x.Kind != "standard-body" || strings.TrimSpace(x.LogicalNameBasis) == "" || strings.TrimSpace(x.AttributeBasis) == "" {
				add("attribution-mismatch", whole(i), fmt.Sprintf("submitted module %d does not match its ordered name, original bytes, kind, or provenance", i+1))
				gate("input-structure", fmt.Sprintf("module-%d-target-snapshot", i), "4.1/4.2", string(observationPending), whole(i), "ordered logical name, original bytes, kind, or provenance differs")
			} else {
				gate("input-structure", fmt.Sprintf("module-%d-target-snapshot", i), "4.1/4.2", string(observationChecked), whole(i), "ordered name, byte length, SHA-256 and standard-body declaration match this exact snapshot")
			}
			if !m.attributesKnownEmpty || m.standardExport {
				add("attributes-unverified", whole(i), "the required explicit attributes-known-empty assertion is absent or the input is an export")
				gate("input-structure", fmt.Sprintf("module-%d-attributes", i), "4.2", string(observationPending), whole(i), "required attributes-known-empty assertion is absent")
			} else {
				gate("input-structure", fmt.Sprintf("module-%d-attributes", i), "4.2", string(observationClaimed), whole(i), "caller assertion plus supplier attribute provenance; no header acquisition")
			}
		}
	}
	if !a.SourceProject || !a.SourceSetComplete || strings.TrimSpace(a.TargetProject) == "" {
		add("source-context-unverified", source.Span{}, "the submitted pair must be declared the complete source project")
	}
	if !p.referenceNamesKnown || strings.TrimSpace(a.ReferenceNamesBasis) == "" {
		add("reference-names-unverified", source.Span{}, "complete reference-name input and its basis are required")
		gate("input-structure", "reference-name-set-complete", "4.1", string(observationPending), source.Span{}, "complete reference-name flag and supplier basis are required")
	} else {
		gate("input-structure", "reference-name-set-complete", "4.1", string(observationClaimed), source.Span{}, "caller and supplier declare all reference names, including implicit names")
	}
	hasVBA := false
	for _, name := range p.referenceNames {
		if strings.EqualFold(name, "VBA") {
			hasVBA = true
		}
	}
	if !a.LibraryPresent || !strings.EqualFold(a.LibraryName, "VBA") || strings.TrimSpace(a.LibraryBasis) == "" || !hasVBA {
		add("standard-library-unverified", source.Span{}, "the required VBA standard library must be separately declared present and included in the complete reference names")
		gate("input-structure", "standard-library-presence", "2.7.1/6.1", string(observationPending), source.Span{}, "required library declaration or matching VBA reference name is missing")
	} else {
		gate("input-structure", "standard-library-presence", "2.7.1/6.1", string(observationClaimed), source.Span{}, "supplier separately declares the VBA library present; name alone is not presence evidence")
	}
	mechanismSetOK := len(a.HostMechanisms) == len(limitedHostMechanisms)
	for _, mechanism := range limitedHostMechanisms {
		text, present := a.HostMechanisms[mechanism]
		mechanismSetOK = mechanismSetOK && present && strings.TrimSpace(text) != ""
	}
	if !mechanismSetOK {
		add("host-noninterference-unverified", source.Span{}, "all four version-1 mechanism declarations must be present and nonempty")
	}
	if len(a.HostMechanisms) != len(limitedHostMechanisms) {
		add("assumptions-inconsistent", source.Span{}, "host mechanism declarations must contain exactly the four version-1 mechanisms")
	}
	if !a.HostNoninterfering || a.HostScope != "all-bindings-in-target" || strings.TrimSpace(a.HostBasis) == "" {
		add("host-noninterference-unverified", source.Span{}, "version-1 host declarations do not establish per-operand noninterference")
	}
	for operandIndex, operand := range o.operands {
		for _, mechanism := range limitedHostMechanisms {
			text := a.HostMechanisms[mechanism]
			gateOperand(fmt.Sprintf("operand-%d-tier-%s", operandIndex, operand.tier), mechanism, operand, text)
		}
	}
	gate("dependencies-attribution", "host-noninterference", "2.7.2/2.7.3/5.6.10", string(observationPending), source.Span{}, "version-1 prose is retained per operand and mechanism; no host candidate inventory or semantic claim validation is available")
	add("host-noninterference-unverified", source.Span{}, "per-operand, per-mechanism same/earlier-tier candidate and unique-selection checks are unavailable")
	structureComplete := syntax.IsPlainIdentifier(p.name) && !strings.EqualFold(p.name, "VBA")
	for i, module := range o.structure.modules {
		structureComplete = structureComplete && syntax.IsPlainIdentifier(module.name) && len(module.name) <= 31 && module.nameOrigin == "caller-logical-name" && module.kindOrigin == "caller-standard-module-body"
		if i > 0 {
			structureComplete = structureComplete && !strings.EqualFold(module.name, o.structure.modules[i-1].name)
		}
	}
	for _, rule := range o.structure.rules {
		structureComplete = structureComplete && rule.checked > 0 && rule.pending == 0
	}
	if !structureComplete {
		add("source-context-unverified", source.Span{}, "finite project/module identifier and five structure gates are not fully established")
		gate("input-structure", "five-project-structure-gates", "4.1/4.2", string(observationPending), source.Span{}, "at least one gate is unvisited or incomplete")
	} else {
		gate("input-structure", "five-project-structure-gates", "4.1/4.2", string(observationChecked), source.Span{}, "all five existing project structure gates were visited without pending work")
	}
	identityOK := len(o.checks.modules) == 2 && o.context.projectIdentity == p.identity && o.context.specification == BodySpecification && o.structure.projectIdentity == p.identity && o.checks.projectIdentity == p.identity && o.structure.specification == o.checks.specification && o.structure.modules[0].snapshot == p.modules[0].source && o.structure.modules[1].snapshot == p.modules[1].source
	if !identityOK {
		add("attribution-mismatch", source.Span{}, "finite proofs do not share this invocation, source identity, order, and specification pin")
		gate("dependencies-attribution", "same-invocation-identity-order-specification", "4.1/4.2", string(observationPending), source.Span{}, "proof identity, specification pin, or input order differs")
	} else {
		gate("dependencies-attribution", "same-invocation-identity-order-specification", "4.1/4.2", string(observationChecked), source.Span{}, "all proofs share one checker invocation, project identity, specification pin, snapshots, and input order")
	}
	for _, record := range append(append([]finiteObservation(nil), o.records...), o.claims...) {
		if record.context != o.context || record.section == "" || record.basis == "" {
			add("attribution-mismatch", source.Span{}, "an obligation record is detached from the current inspection")
		}
	}
	// Audit each specification-derived row independently. A record name or
	// count alone is insufficient: require nonempty clause rationale, a named
	// independent contrast, a same-run result, and source evidence.
	applicabilityRows, err := finiteApplicabilityRows()
	if err != nil {
		return LimitedCheckResult{}, err
	}
	for _, row := range applicabilityRows {
		matched, found := applicabilityEvidence(o, row.EvidenceID)
		state := observationPending
		span := whole(0)
		basis := "specification row lacks same-invocation checked evidence; checker=" + row.EvidenceID + "; independent contrast=" + row.TestID + "; rationale=" + row.Rationale
		if found {
			allLocated := true
			for _, record := range matched {
				allLocated = allLocated && record.context == o.context && record.section != "" && record.basis != "" && record.state == observationChecked && len(record.sites) > 0
				for _, site := range record.sites {
					allLocated = allLocated && site.HasLocation() && (site.Source() == p.modules[0].source || site.Source() == p.modules[1].source)
				}
			}
			if row.ID == "date-string-tokens-absent" && allLocated {
				allLocated = len(matched) == 1 && len(matched[0].sites) == 2
				for i, site := range matched[0].sites {
					start, end := site.Bounds()
					allLocated = allLocated && site.Source() == p.modules[i].source && start == 0 && end == len(p.modules[i].source.Text())
				}
			}
			if allLocated {
				state, span = observationChecked, matched[0].sites[0]
				basis = "MS-VBAL row " + row.Section + " (" + row.Rule + "): " + row.Rationale + "; same-run checker=" + row.EvidenceID + "; independent contrast=" + row.TestID
			}
		}
		gate("applicability-audit", row.ID, row.Section, string(state), span, basis)
		if state != observationChecked {
			add("finite-obligations-unverified", span, "specification applicability row unresolved: "+row.ID+" (checker="+row.EvidenceID+", contrast="+row.TestID+")")
		}
	}
	operandGateOK := true
	for _, operand := range o.operands {
		validTier := false
		switch operand.tier {
		case "procedure":
			validTier = operand.use.HasLocation() && operand.declaration != (boundID{}) && operand.use.Source() == operand.declaration.declaration.Source()
		case "bound-call-result", "literal-no-namespace", "builtin-type-no-namespace":
			validTier = operand.use.HasLocation() && (operand.use.Source() == p.modules[0].source || operand.use.Source() == p.modules[1].source)
			if operand.declaration != (boundID{}) {
				validTier = validTier && (operand.declaration.declaration.Source() == p.modules[0].source || operand.declaration.declaration.Source() == p.modules[1].source)
			}
		case "project":
			validTier = operand.use.HasLocation() && (operand.targetModule == p.modules[0].source || operand.targetModule == p.modules[1].source)
		case "selected-module":
			validTier = operand.use.HasLocation() && operand.declaration != (boundID{}) && (operand.declaration.declaration.Source() == p.modules[0].source || operand.declaration.declaration.Source() == p.modules[1].source)
		}
		if operand.context != o.context || !validTier {
			operandGateOK = false
			add("dependencies-unverified", operand.use, "operand tier or original declaration identity is incomplete")
		}
	}
	if operandGateOK {
		gate("dependencies-attribution", "all-operands-selected-tier-inventory", "5.6.10/5.6.16.7", string(observationChecked), source.Span{}, fmt.Sprintf("all %d bound operands map to original declaration identities or explicit no-namespace/project/module tiers", len(o.operands)))
	} else {
		gate("dependencies-attribution", "all-operands-selected-tier-inventory", "5.6.10/5.6.16.7", string(observationPending), source.Span{}, "at least one operand lacks a source-backed selected tier")
	}
	for _, record := range o.records {
		if record.state == observationPending {
			if record.id == "standard-library-presence" && a.LibraryPresent && strings.EqualFold(a.LibraryName, "VBA") && strings.TrimSpace(a.LibraryBasis) != "" && hasVBA {
				// The ADR permits this premise as a supplier declaration. Keep the
				// original unacquired observation visible as pending.
				continue
			}
			code := "finite-obligations-unverified"
			if strings.Contains(record.id, "call") || strings.Contains(record.id, "callee") {
				code = "callee-unverified"
			}
			add(code, firstSpan(record.sites), "applicable finite obligation is pending: "+record.id)
		}
	}
	gate("dependencies-attribution", "applicable-static-rule-inventory", "3.1/3.2/3.3/4.1/4.2/5.1/5.2/5.3/5.4/5.5/5.6", string(observationPending), whole(0), "the row audit covers the documented closed-form obligations; unresolved structural, static, host, and environment rows remain explicitly pending")
	add("finite-obligations-unverified", whole(0), "specification matrix intentionally leaves rules without proven source mapping unresolved")
	if len(o.checks.dependencies.unused) == 5 && len(o.checks.dependencies.pending) == 0 {
		gate("dependencies-attribution", "lower-reference-tiers-and-relative-order", "5.6.10", string(observationUnused), source.Span{}, "the accepted bound forms use no lower-tier member lookup or relative reference ordering")
	} else {
		add("dependencies-unverified", source.Span{}, "dependency closure or lower-reference-tier inventory remains pending")
		gate("dependencies-attribution", "lower-reference-tiers-and-relative-order", "5.6.10", string(observationPending), source.Span{}, "dependency closure or unused-category proof is incomplete")
	}
	result.Groups = summarizeLimitedObligations(result.Obligations)
	if len(result.Reasons) == 0 && limitedProjectViolations(r) == 0 {
		result.Result = "conditional-pass"
	}
	if limitedProjectViolations(r) > 0 {
		result.Result = "violation"
	}
	return result, nil
}

func applicabilityEvidence(o twoModuleObservations, id string) ([]finiteObservation, bool) {
	if strings.Contains(id, ",") {
		out := make([]finiteObservation, 0, strings.Count(id, ",")+1)
		for _, part := range strings.Split(id, ",") {
			matched, ok := applicabilityEvidence(o, part)
			if !ok {
				return nil, false
			}
			out = append(out, matched...)
		}
		return out, len(out) > 0
	}
	if suffix, ok := strings.CutPrefix(id, "both/"); ok {
		out := make([]finiteObservation, 0, 2)
		for i := range o.checks.modules {
			want := fmt.Sprintf("module-%d/%s", i, suffix)
			found := false
			for _, record := range o.records {
				if record.id == want {
					out = append(out, record)
					found = true
					break
				}
			}
			if !found {
				return nil, false
			}
		}
		return out, len(out) == 2
	}
	for _, role := range []string{"caller", "provider"} {
		if suffix, ok := strings.CutPrefix(id, "role:"+role+"/"); ok {
			for i, module := range o.checks.modules {
				if (role == "caller" && module.callerForm) || (role == "provider" && module.providerForm) {
					want := fmt.Sprintf("module-%d/%s", i, suffix)
					for _, record := range o.records {
						if record.id == want {
							return []finiteObservation{record}, true
						}
					}
				}
			}
			return nil, false
		}
	}
	for _, record := range o.records {
		if record.id == id {
			return []finiteObservation{record}, true
		}
	}
	return nil, false
}

func summarizeLimitedObligations(obligations []LimitedObligation) []LimitedGroupSummary {
	groups := []string{"input-structure", "physical-shape", "declarations-signatures", "binding-types-assignment", "call-callee", "dependencies-attribution"}
	out := make([]LimitedGroupSummary, 0, len(groups)*4)
	groups = append(groups, "applicability-audit")
	for _, group := range groups {
		counts := map[observationState]int{}
		for _, obligation := range obligations {
			if obligation.Group == group {
				counts[observationState(obligation.State)]++
			}
		}
		states := []observationState{observationChecked, observationUnused, observationClaimed, observationPending}
		if group == "applicability-audit" {
			states = []observationState{observationChecked, observationPending}
		}
		for _, state := range states {
			out = append(out, LimitedGroupSummary{Name: group, State: string(state), Count: counts[state]})
		}
	}
	return out
}

func flattenLimitedObligations(o twoModuleObservations) []LimitedObligation {
	out := make([]LimitedObligation, 0, len(o.records)+len(o.claims))
	for _, record := range o.records {
		out = append(out, limitedObligation(record))
	}
	for _, record := range o.claims {
		out = append(out, limitedObligation(record))
	}
	return out
}

func limitedObligation(record finiteObservation) LimitedObligation {
	o := LimitedObligation{Group: record.group, ID: record.id, Section: record.section, State: string(record.state), Basis: record.basis, Span: firstSpan(record.sites)}
	for _, binding := range record.bindings {
		o.Bindings = append(o.Bindings, binding.declaration)
		o.BindingRoles = append(o.BindingRoles, boundRoleName(binding.role))
	}
	return o
}

func boundRoleName(role boundRole) string {
	switch role {
	case boundProcedureRole:
		return "procedure"
	case boundLocalRole:
		return "local"
	case boundParameterRole:
		return "parameter"
	case boundResultRole:
		return "function-result"
	case boundLabelRole:
		return "label"
	case boundModuleVariableRole:
		return "module-variable"
	default:
		return "unknown"
	}
}

func limitedProjectViolations(r ProjectResult) int {
	n := len(r.Violations)
	for _, m := range r.Modules {
		n += len(m.Result.Violations)
	}
	return n
}

func firstSpan(spans []source.Span) source.Span {
	if len(spans) == 0 {
		return source.Span{}
	}
	return spans[0]
}
