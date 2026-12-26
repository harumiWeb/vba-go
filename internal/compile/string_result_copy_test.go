package compile

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func stringResultCopyFixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/string-result-copy.bas")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != "2d7fe1ba32cedd6f937264ca91bf53358475a7e59d60f3b259db1b3e0fe87c05" {
		t.Fatalf("synthetic source SHA-256 %s", got)
	}
	provenance, err := os.ReadFile("testdata/string-result-copy.provenance.json")
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Origin string `json:"origin"`
		Source string `json:"source"`
		SHA256 string `json:"sha256"`
		Scope  string `json:"scope"`
	}
	if err := json.Unmarshal(provenance, &record); err != nil || record.Source != "string-result-copy.bas" ||
		record.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) || !strings.Contains(record.Origin, "Self-authored") ||
		!strings.Contains(record.Scope, "no Microsoft observation") {
		t.Fatalf("synthetic source provenance %+v %v", record, err)
	}
	return string(data)
}

func TestStringResultCopyOriginalStructureAndLowering(t *testing.T) {
	text := stringResultCopyFixture(t)
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if !r.ir.coverage.complete() || len(r.ir.original.stringResultCopies) != 1 {
			t.Fatalf("source gaps: %+v %+v", r.Gaps, r.Violations)
		}
		p := &r.ir.procedures[0]
		raw := r.ir.original.module.Items[1]
		proof, ok := r.stringResultCopySource(raw, raw.Body[1])
		if !ok || proof != r.ir.original.stringResultCopies[raw.Body[1].Span] || proof.sourceIndex != 1 || proof.operationIndex != 0 ||
			proof.owner != p.id || proof.result != p.result || proof.result == proof.owner || proof.formal != p.parameters[0] ||
			proof.local.role != boundLocalRole || proof.local == proof.result || proof.local == proof.formal {
			t.Fatalf("source and roles: %+v", proof)
		}
		for _, atom := range []syntax.Atom{proof.header, proof.resultType, proof.formalName, proof.formalType, proof.passing,
			proof.localName, proof.localType, proof.target, proof.value} {
			lo, hi := atom.Span.Bounds()
			if atom.Span.Source() != r.ir.source || text[lo:hi] != atom.Text {
				t.Fatalf("original atom: %+v", atom)
			}
		}
		bound := p.operations[0].assignment
		if bound == nil || bound.target.id != proof.local || bound.target.id == p.result || bound.value.declaration != p.result ||
			bound.value.site != proof.value || bound.value.binary != nil || bound.value.call != nil || bound.value.group != nil ||
			bound.value.unary != nil || bound.value.array != nil || bound.value.intrinsic != 0 ||
			!isBoundStringResultCopy(bound, proof.header) || !reflect.DeepEqual(*bound.association, proof.assignment()) {
			t.Fatalf("checked/Bound: %+v", bound)
		}
		for i := range r.ir.original.checks.ValueAssignments {
			checked := &r.ir.original.checks.ValueAssignments[i]
			if checked.Span != proof.statement {
				continue
			}
			if checked == bound.association || checked.expression == bound.association.expression {
				t.Fatal("independent checked snapshot aliases association")
			}
			if checked.FunctionResult || checked.SourceDeclaration != proof.header || checked.Declaration != proof.localName ||
				checked.expression.result != proof.result || checked.expression.declaration != proof.header || checked.expression.site != proof.value {
				t.Fatalf("source/checked role split: %+v", checked)
			}
		}
		programs, entry, err := prepareCallableModule(r.ir, "Main")
		if err != nil {
			t.Fatal(err)
		}
		ins := programs[entry].Code[0]
		if ins.Op != vm.AssignString || ins.Span != proof.statement || ins.ValueSpan != proof.value.Span || len(ins.Value) != 1 ||
			ins.Value[0].Op != vm.LoadString || ins.Value[0].Location != programs[entry].Result || ins.Location == ins.Value[0].Location ||
			ins.Value[0].Span != proof.value.Span {
			t.Fatalf("one result load/local store: %+v", ins)
		}
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("unused"), 100000, mode.mode)
		if err != nil || got.Value != (ExecutionValue{Type: "String"}) || got.Instructions == 0 {
			t.Fatalf("initial result must be empty: %+v %v", got, err)
		}
		t.Logf("mode=%s owner=%+v result=%+v formal=%+v local=%+v bodyIndex=%d ordinal=%d ticks=%d", mode.name,
			proof.owner, proof.result, proof.formal, proof.local, proof.sourceIndex, proof.operationIndex, got.Instructions)
	}
}

func TestStringResultCopyValuesFramesAndBoundaries(t *testing.T) {
	header := "Option Explicit\nPublic Function Main(ByVal row As String) As String\n"
	for _, tc := range []struct {
		name, text, row, want string
	}{
		{"initial-empty", header + "Dim part As String\npart = Main\nMain = part\nEnd Function\n", " A ", ""},
		{"old-local-becomes-empty", header + "Dim part As String\npart = \"old\"\npart = Main\nMain = part\nEnd Function\n", " A ", ""},
		{"mixed-case-unicode", header + "Dim part As String\nMain = \"猫😀\"\npart = mAiN\nMain = part\nEnd Function\n", " A ", "猫😀"},
		{"explicit-let", header + "Dim part As String\nLet part = Main\nMain = part\nEnd Function\n", " A ", ""},
		{"repeated-other-local", header + "Dim part As String\nDim peer As String\npart = Main\npart = Main\npeer = mAiN\nMain = peer\nEnd Function\n", " A ", ""},
		{"private-caller-independent-byval", header + "Dim part As String\npart = Helper(row)\nMain = part\nEnd Function\n" +
			"Private Function Helper(ByVal token As String) As String\nDim saved As String\nsaved = Helper\nHelper = Trim$(token)\nsaved = Helper\nHelper = saved\nEnd Function\n", " A ", "A"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range issue72Modes {
				r := issue72Checked(t, mode.check, tc.text)
				if !r.ir.coverage.complete() {
					t.Fatalf("static coverage: %+v %+v", r.Gaps, r.Violations)
				}
				count := 0
				for _, p := range r.ir.original.stringResultCopies {
					if p.statement.HasLocation() {
						count++
					}
				}
				if count == 0 {
					t.Fatal("source witness absent")
				}
				got, err := ExecuteFunction(t.Context(), issue72Input(tc.text), "Main", issue72Args(tc.row), 100000, mode.mode)
				if err != nil || got.Value != (ExecutionValue{Type: "String", String: tc.want}) {
					t.Fatalf("%s %q: %+v %v want %q\n%s", mode.name, tc.row, got, err, tc.want, tc.text)
				}
			}
		})
	}

	for name, text := range map[string]string{
		"group":          header + "Dim part As String\npart = (Main)\nMain = part\nEnd Function\n",
		"other-function": header + "Dim part As String\npart = Peer\nMain = part\nEnd Function\nPrivate Function Peer(ByVal token As String) As String\nPeer = token\nEnd Function\n",
		"late-local":     header + "part = Main\nDim part As String\nMain = part\nEnd Function\n",
		"late-array":     header + "Dim part As String\npart = Main\nDim part() As String\nMain = part\nEnd Function\n",
		"child-body":     header + "Dim part As String\nIf Len(row) > 0 Then\npart = Main\nEnd If\nMain = part\nEnd Function\n",
		"group-boundary": "Option Explicit\nPublic Function Main(ByVal row As String) As String\nDim part As String\nIf Len(row) > 0 Then\npart = Main\nEnd If\nMain = part\nEnd Function\n",
	} {
		t.Run(name, func(t *testing.T) {
			for _, mode := range issue72Modes {
				r := issue72Checked(t, mode.check, text)
				if len(r.ir.original.stringResultCopies) != 0 {
					t.Fatalf("out-of-slice source witness: %+v", r.ir.original.stringResultCopies)
				}
				got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("A"), 100000, mode.mode)
				if err == nil || got.Value.Type != "" {
					t.Fatalf("out-of-slice accepted: %+v %v", got, err)
				}
			}
		})
	}
}

func TestStringResultCopyRejectsFormalCollision(t *testing.T) {
	text := "Option Explicit\nPublic Function Main(ByVal row As String) As String\nDim part As String\npart = Main\nDim ROW As String\nMain = part\nEnd Function\n"
	copyStart := strings.Index(text, "part = Main")
	formalStart := strings.Index(text, "row As String")
	collisionStart := strings.Index(text, "ROW As String")
	if copyStart < 0 || formalStart < 0 || collisionStart < 0 {
		t.Fatal("formal collision fixture is malformed")
	}
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if r.ir.coverage.complete() || len(r.Gaps) == 0 || len(r.ir.original.stringResultCopies) != 0 {
			t.Fatalf("%s collision coverage/witnesses: complete=%v gaps=%+v K=%+v",
				mode.name, r.ir.coverage.complete(), r.Gaps, r.ir.original.stringResultCopies)
		}
		var collision *Violation
		for i := range r.Violations {
			v := &r.Violations[i]
			if v.Code == "compile.duplicate-local" {
				collision = v
			}
		}
		if collision == nil {
			t.Fatalf("%s lost duplicate-local: %+v", mode.name, r.Violations)
		}
		collisionLo, collisionHi := collision.Span.Bounds()
		formalLo, formalHi := collision.Previous.Bounds()
		if collision.Span.Source() != r.ir.source || collisionLo != collisionStart || collisionHi != collisionStart+len("ROW") ||
			collision.Previous.Source() != r.ir.source || formalLo != formalStart || formalHi != formalStart+len("row") {
			t.Fatalf("%s lost duplicate/Previous sites: %+v", mode.name, collision)
		}
		for _, checked := range r.ValueAssignments {
			checkedLo, checkedHi := checked.Span.Bounds()
			if checked.Span.Source() == r.ir.source && checkedLo == copyStart &&
				checkedHi == copyStart+len("part = Main") &&
				checked.SourceDeclaration.Text == "Main" && !checked.FunctionResult {
				t.Fatalf("%s retained K checked fact despite formal collision: %+v", mode.name, checked)
			}
		}
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(" A "), 1000, mode.mode)
		apiErr, ok := errors.AsType[*ExecutionError](err)
		if !ok || apiErr.Code != ExecutionInvalidInput || got.Value.Type != "" {
			t.Fatalf("%s collision API status: %+v %v", mode.name, got, err)
		}
	}
}

func TestStringResultCopyAndConcatProofsAreBijection(t *testing.T) {
	text := "Option Explicit\nPublic Function Main(ByVal row As String) As String\nDim part As String\nDim peer As String\nMain = \"tag\"\npart = Main\npeer = Main & \"!\"\nMain = part & peer\nEnd Function\n"
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if !r.ir.coverage.complete() || len(r.ir.original.stringResultCopies) != 1 || len(r.ir.original.stringLocals) != 1 {
			t.Fatalf("%s K/concat retained evidence: gaps=%+v violations=%+v K=%+v concat=%+v",
				mode.name, r.Gaps, r.Violations, r.ir.original.stringResultCopies, r.ir.original.stringLocals)
		}
		var copyProof stringResultCopyEvidence
		for _, copyProof = range r.ir.original.stringResultCopies {
		}
		var localProof stringLocalEvidence
		for _, localProof = range r.ir.original.stringLocals {
		}
		if copyProof.statement == localProof.statement || copyProof.sourceIndex == localProof.sourceIndex ||
			copyProof.operationIndex == localProof.index {
			t.Fatalf("%s K/concat source roles or ordinals overlap: K=%+v concat=%+v", mode.name, copyProof, localProof)
		}
		procedure := &r.ir.procedures[0]
		if err := r.ir.validateStringLocalPreparation(procedure); err != nil {
			t.Fatalf("%s lower-boundary K/concat bijection: %v", mode.name, err)
		}
		if err := r.ir.validateStringResultPreparation(procedure); err != nil {
			t.Fatalf("%s pre-seen K/concat bijection: %v", mode.name, err)
		}
		programs, entry, err := prepareCallableModule(r.ir, "Main")
		if err != nil {
			t.Fatal(err)
		}
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("unused"), 100000, mode.mode)
		if err != nil || got.Value != (ExecutionValue{Type: "String", String: "tagtag!"}) {
			t.Fatalf("%s separate K and concat execution: %+v %v", mode.name, got, err)
		}
		if programs[entry].Code[1].Span != copyProof.statement || programs[entry].Code[2].Span != localProof.statement {
			t.Fatalf("%s lowering spans do not match source witnesses: code=%+v K=%+v concat=%+v",
				mode.name, programs[entry].Code, copyProof, localProof)
		}
	}
}

func TestStringResultCopyAndConcatWithOtherOwners(t *testing.T) {
	text := `Option Explicit
Public Function Main(ByVal row As String) As String
    Dim part As String
    Main = row
    part = Main
    Main = WithConcat(part)
End Function
Private Function WithConcat(ByVal row As String) As String
    Dim part As String
    WithConcat = row
    part = WithConcat & "!"
    WithConcat = part
End Function
Public Function Unrelated(ByVal row As String) As String
    Dim part As String
    Dim peer As String
    Unrelated = row
    part = Unrelated
    peer = Unrelated & "?"
    Unrelated = part & peer
End Function
`
	for _, mode := range issue72Modes {
		t.Run(mode.name, func(t *testing.T) {
			r := issue72Checked(t, mode.check, text)
			if !r.ir.coverage.complete() || len(r.ir.original.stringResultCopies) != 2 || len(r.ir.original.stringLocals) != 2 {
				t.Fatalf("expected witnesses for all three Functions: gaps=%+v violations=%+v K=%+v concat=%+v",
					r.Gaps, r.Violations, r.ir.original.stringResultCopies, r.ir.original.stringLocals)
			}
			for _, tc := range []struct{ entry, want string }{
				{"Main", "tag!"},
				{"Unrelated", "tagtag?"},
			} {
				got, err := ExecuteFunction(t.Context(), issue72Input(text), tc.entry, issue72Args("tag"), 100000, mode.mode)
				if err != nil || got.Value != (ExecutionValue{Type: "String", String: tc.want}) {
					t.Fatalf("%s with other retained owners: %+v %v", tc.entry, got, err)
				}
			}
		})
	}
}

func TestStringResultCopySourceOrdinalAndTypedBudget(t *testing.T) {
	text := "Option Explicit\nPublic Function Main(ByVal row As String) As String\nDim part As String\npart = \"old\"\npart = Main\nMain = part\nEnd Function\n"
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if !r.ir.coverage.complete() || len(r.ir.original.stringResultCopies) != 1 {
			t.Fatalf("coverage: %+v %+v", r.Gaps, r.Violations)
		}
		var proof stringResultCopyEvidence
		for _, proof = range r.ir.original.stringResultCopies {
		}
		if proof.sourceIndex != 2 || proof.operationIndex != 1 {
			t.Fatalf("source body/operation ordinals: %+v", proof)
		}
		full, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), 100000, mode.mode)
		if err != nil || full.Value != (ExecutionValue{Type: "String"}) || full.Instructions == 0 {
			t.Fatalf("full execution: %+v %v", full, err)
		}
		if full.Instructions != 0 {
			t.Logf("mode=%s measured normal-source ticks=%d; no planner estimate promoted", mode.name, full.Instructions)
		}
		partial, runErr := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), full.Instructions-1, mode.mode)
		budgetErr, ok := errors.AsType[*ExecutionError](runErr)
		if !ok || budgetErr.Code != ExecutionBudget || partial.Value.Type != "" {
			t.Fatalf("typed VM budget boundary: %+v %v", partial, runErr)
		}
	}
}

func TestStringResultCopyTypedVMStoreAndResultSpan(t *testing.T) {
	text := "Option Explicit\nPublic Function Main(ByVal row As String) As String\nDim part As String\nMain = \"猫😀\"\npart = \"old\"\npart = Main\nMain = part\nEnd Function\n"
	r := issue72Checked(t, Check, text)
	programs, entry, err := prepareCallableModule(r.ir, "Main")
	if err != nil {
		t.Fatal(err)
	}
	procedure := &r.ir.procedures[0]
	var proof stringResultCopyEvidence
	for _, proof = range r.ir.original.stringResultCopies {
	}
	locations, err := procedureLocations(r.ir, procedure)
	if err != nil {
		t.Fatal(err)
	}
	program := programs[entry]
	local := locations[proof.local]
	if local == program.Result || local == 0 || len(program.Code) < 4 || program.Code[2].Op != vm.AssignString {
		t.Fatalf("generated result/local storage: %+v %+v", program, locations)
	}
	input := []uint16{'猫', 0xd83d, 0xde00}
	sentinel := []uint16{'o', 'l', 'd'}
	caller := []uint16{'c', 'a', 'l', 'l', 'e', 'r'}
	newSlots := func() vm.Storage {
		slots := make(vm.Storage, len(program.Slots))
		for location, value := range program.Slots {
			value.String = slices.Clone(value.String)
			slots[location] = value
		}
		slots[program.Parameters[0]] = vm.Value{Kind: vm.ValueKindString, String: slices.Clone(caller)}
		return slots
	}
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		current := context.Context(ctx)
		budget := uint64(4)
		if cancelled {
			current = &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: 5}
			budget = 100
		}
		slots := newSlots()
		if _, err := vm.Execute(t.Context(), program.Code[:2], slots, 100); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(slots[program.Result].String, input) || !slices.Equal(slots[local].String, sentinel) {
			t.Fatalf("source prefix did not establish expected String slots: result=%v local=%v", slots[program.Result], slots[local])
		}
		_, runErr := vm.Execute(current, []vm.Instruction{program.Code[2]}, slots, budget)
		cancel()
		failure, ok := errors.AsType[*vm.ExecutionError](runErr)
		wantCode := vm.ErrorBudget
		if cancelled {
			wantCode = vm.ErrorCancelled
		}
		if !ok || failure.Code != wantCode || failure.Span != proof.statement {
			t.Fatalf("K copy failure cancelled=%v: %v", cancelled, runErr)
		}
		if cancelled && !errors.Is(runErr, context.Canceled) {
			t.Fatalf("K cancellation cause was not retained: %v", runErr)
		}
		if !slices.Equal(slots[program.Result].String, input) || !slices.Equal(slots[local].String, sentinel) ||
			!slices.Equal(slots[program.Parameters[0]].String, caller) {
			t.Fatalf("failed K copy changed result/caller/local cancelled=%v: result=%v caller=%v local=%v", cancelled,
				slots[program.Result], slots[program.Parameters[0]], slots[local])
		}
		lo, hi := failure.Span.Bounds()
		rhsLo, rhsHi := program.Code[2].ValueSpan.Bounds()
		t.Logf("cancelled=%t code=%v budget=%d statement=[%d,%d) rhs=[%d,%d) local/result/ByVal unchanged",
			cancelled, failure.Code, budget, lo, hi, rhsLo, rhsHi)
	}
	slots := newSlots()
	if _, err := vm.Execute(t.Context(), program.Code[:2], slots, 100); err != nil {
		t.Fatal(err)
	}
	result, err := vm.Execute(t.Context(), []vm.Instruction{program.Code[2]}, slots, 5)
	if err != nil || result.Used != 5 || !slices.Equal(result.Slots[program.Result].String, input) ||
		!slices.Equal(result.Slots[local].String, input) || !slices.Equal(result.Slots[program.Parameters[0]].String, caller) ||
		&result.Slots[program.Result].String[0] == &result.Slots[local].String[0] {
		t.Fatalf("normal K copy after full UTF-16 charge: %+v %v", result, err)
	}
	t.Logf("standalone copy charged %d ticks and cloned its UTF-16 value", result.Used)
	full, err := vm.ExecuteFunctionValues(t.Context(), programs, entry, []vm.Value{{Kind: vm.ValueKindString, String: input}}, 100000, 32)
	if err != nil || full.Value.Kind != vm.ValueKindString || !slices.Equal(full.Value.String, input) || full.ResultSpan != program.Code[3].ValueSpan {
		t.Fatalf("K local assignment must not move the Function result span: %+v %v", full, err)
	}
	api, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("unused"), 0, ExecutionCheckBasic)
	apiErr, ok := errors.AsType[*ExecutionError](err)
	if !ok || apiErr.Code != ExecutionInvalidInput || api.Value.Type != "" {
		t.Fatalf("API budget zero input validation: %+v %v", api, err)
	}
}
