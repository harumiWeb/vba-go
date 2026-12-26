package compile

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

func publicStringCopyText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/public-string-copy.bas")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPublicStringCopyOriginalStructureAndValues(t *testing.T) {
	text := publicStringCopyText(t)
	for _, mode := range issue72Modes {
		r := issue72Checked(t, mode.check, text)
		if !r.ir.coverage.complete() || len(r.ir.original.publicCopies) != 1 {
			t.Fatalf("copy source: %+v %+v", r.Gaps, r.Violations)
		}
		p := &r.ir.procedures[0]
		module, err := parseSource(r.ir.source)
		if err != nil {
			t.Fatal(err)
		}
		raw := module.Items[1]
		proof, ok := publicStringCopySource(raw, raw.Body[1])
		if !ok || proof != r.ir.original.publicCopies[raw.Body[1].Span] || proof.parameter != p.parameters[0] ||
			proof.parameter.role != boundParameterRole || proof.destination.role != boundLocalRole || proof.parameter == proof.destination ||
			proof.formalIndex != 0 || proof.sourceIndex != 1 || proof.operationIndex != 0 || proof.passing.Text != "ByVal" {
			t.Fatalf("original header and distinct identities: %+v", proof)
		}
		for _, atom := range []syntax.Atom{proof.header, proof.resultType, proof.formalName, proof.formalType, proof.passing, proof.localName, proof.localType, proof.target, proof.value} {
			lo, hi := atom.Span.Bounds()
			if atom.Span.Source() != r.ir.source || text[lo:hi] != atom.Text {
				t.Fatalf("original token: %+v", atom)
			}
		}
		a := p.operations[0].assignment
		if a == nil || a.value.declaration != proof.parameter || a.target.id != proof.destination || a.target.typ != "String" ||
			a.value.typ != "String" || a.value.site != proof.value || a.target.site != proof.target ||
			!reflect.DeepEqual(*a.association, proof.assignment()) || a.value.group != nil || a.value.binary != nil || a.value.call != nil {
			t.Fatalf("source -> checked -> Bound: %+v", a)
		}
		var checked, retained *ValueAssignment
		for i := range r.ValueAssignments {
			fact := &r.ValueAssignments[i]
			if fact.Span == proof.statement {
				checked = fact
			}
		}
		for i := range r.ir.original.checks.ValueAssignments {
			fact := &r.ir.original.checks.ValueAssignments[i]
			if fact.Span == proof.statement {
				retained = fact
			}
		}
		if checked == nil || checked != a.association || retained == nil || retained == checked || *retained != *checked {
			t.Fatal("Bound must reference the actual checked row and retain an independent value")
		}
		other := issue72Checked(t, mode.check, text)
		if other.ir.source == r.ir.source || other.ir.procedures[0].parameters[0] == proof.parameter {
			t.Fatal("distinct snapshots merged")
		}
		otherProc := &other.ir.procedures[0]
		otherCopy := otherProc.operations[0].assignment
		if otherCopy == nil || !proof.matchesSymbols(r.ir.symbols, boundSymbols(r.ir.original.module)) {
			t.Fatal("normal source did not preserve its four symbols")
		}
		ids := [...]boundID{p.id, p.result, proof.parameter, proof.destination}
		otherIDs := [...]boundID{otherProc.id, otherProc.result, otherProc.parameters[0], otherCopy.target.id}
		for i, id := range ids {
			actual, ok := r.ir.symbols[id]
			independent, found := other.ir.symbols[otherIDs[i]]
			if !ok || !found || actual.name.Text != independent.name.Text || actual.typ.Text != independent.typ.Text ||
				samePublicStringCopySymbol(actual, independent) {
				t.Fatalf("symbol role %v must distinguish independent snapshots of the same source", id.role)
			}
		}
		programs, entry, err := prepareCallableModule(r.ir, "Main")
		if err != nil {
			t.Fatal(err)
		}
		copy := programs[entry].Code[0]
		if copy.Op != vm.AssignString || copy.Span != proof.statement || copy.ValueSpan != proof.value.Span || len(copy.Value) != 1 ||
			copy.Value[0].Op != vm.LoadString || copy.Value[0].Span != proof.value.Span || copy.Value[0].Location != programs[entry].Parameters[0] ||
			copy.Location == copy.Value[0].Location {
			t.Fatalf("one parameter load and separate local store: %+v", copy)
		}
		t.Logf("mode=%s parameter=%+v local=%+v headerByVal=%v statement=%v load=%+v store=%+v", mode.name, proof.parameter, proof.destination, proof.passing.Span, proof.statement, copy.Value[0], copy)
		for _, tc := range []struct {
			row  string
			want int32
		}{{" A ", 3}, {"", 0}, {"猫😀", 3}, {"  ", 2}} {
			got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(tc.row), 100000, mode.mode)
			if err != nil || got.Value != (ExecutionValue{Type: "Long", Long: tc.want}) {
				t.Fatalf("raw %q: %+v %v", tc.row, got, err)
			}
		}
	}
}

func TestPublicStringCopyCallabilityAndIsolation(t *testing.T) {
	base := publicStringCopyText(t)
	caller := "Option Explicit\nPublic Function Entry(ByVal row As String) As Long\nEntry = Main(row)\nEnd Function\n"
	local := strings.Replace(base, "Main = Len(part)", "part = \"changed\"\nMain = Len(row) * 100 + Len(part)", 1)
	helper := strings.Replace(base, "Main = Len(part)", "Dim count As Long\ncount = Rewrite(part, 0)\nMain = Len(row) * 100 + Len(part) * 10 + count", 1) +
		"Private Function Rewrite(ByVal token As String, ByVal number As Long) As Long\ntoken = \"changed\"\nRewrite = Len(token) + number\nEnd Function\n"
	for _, mode := range issue72Modes {
		for _, tc := range []struct {
			text, entry, row string
			want             int32
		}{
			{caller + strings.TrimPrefix(local, "Option Explicit\n"), "Entry", " A ", 307},
			{caller + strings.TrimPrefix(local, "Option Explicit\n"), "Entry", "", 7},
			{helper, "Main", " A ", 337}, {helper, "Main", "", 7},
		} {
			got, err := ExecuteFunction(t.Context(), issue72Input(tc.text), tc.entry, issue72Args(tc.row), 100000, mode.mode)
			if err != nil || got.Value.Type != "Long" || got.Value.Long != tc.want {
				t.Fatalf("call/local/frame: %+v %v want %d", got, err, tc.want)
			}
		}
		for _, rhs := range []string{"(row)", `row & ""`} {
			text := strings.Replace(base, "part = row", "part = "+rhs, 1)
			r := issue72Checked(t, mode.check, text)
			if len(r.ir.original.publicCopies) != 0 || !r.ir.coverage.complete() {
				t.Fatal("existing control acquired copy proof")
			}
			got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), 100000, mode.mode)
			if err != nil || got.Value.Long != 3 {
				t.Fatalf("control: %+v %v", got, err)
			}
		}
	}
}

func TestPublicStringCopyCollisionAndSourceBoundaries(t *testing.T) {
	base := publicStringCopyText(t)
	for _, decl := range []string{"Dim RoW As String", "Dim RoW() As String", "Dim RoW(0 To 1) As Long"} {
		text := strings.Replace(base, "End Function", decl+"\nEnd Function", 1)
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, text)
			if len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-local" || len(r.Gaps) == 0 || len(r.ir.original.publicCopies) != 0 {
				t.Fatalf("duplicate and independent gap: %+v %+v", r.Violations, r.Gaps)
			}
			issue70Site(t, r.Violations[0].Span, text, "RoW", strings.Index(text, "RoW"))
			issue70Site(t, r.Violations[0].Previous, text, "row", strings.Index(text, "ByVal row")+6)
			found := false
			for _, g := range r.Gaps {
				if g.Code == "compile.value-assignment-unverified" {
					issue70Site(t, g.Span, text, "part = row", strings.Index(text, "part = row"))
					found = true
				}
			}
			if !found {
				t.Fatal("duplicate hid copy gap")
			}
			got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("abc"), 100000, mode.mode)
			ee := issue70Failure(t, got, err, vm.ErrorClassInvalidInput, ExecutionInvalidInput, 0)
			if ee.Span.HasLocation() {
				t.Fatal("violation priority acquired execution span")
			}
		}
	}
	for name, text := range map[string]string{
		"private-new-copy":     strings.Replace(base, "Public Function", "Private Function", 1),
		"late-local":           strings.Replace(base, "Dim part As String\npart = row", "part = row\nDim part As String", 1),
		"late-local-array":     strings.Replace(base, "End Function", "Dim PART() As String\nEnd Function", 1),
		"formal-write":         strings.Replace(base, "part = row", "row = \"changed\"", 1),
		"other-type":           strings.Replace(base, "Dim part As String", "Dim part As Boolean", 1),
		"unknown-scope":        strings.Replace(base, "Dim part As String", "Dim part As String\nDim unknown", 1),
		"structured-child":     strings.Replace(base, "part = row", "If Len(row) > 0 Then\npart = row\nEnd If", 1),
		"two-string-signature": strings.Replace(base, "ByVal row As String)", "ByVal row As String, ByVal other As String)", 1),
	} {
		t.Run(name, func(t *testing.T) {
			for _, mode := range issue72Modes {
				r := issue72Checked(t, mode.check, text)
				if len(r.ir.original.publicCopies) != 0 {
					t.Fatalf("out-of-slice proof: %+v", r.ir.original.publicCopies)
				}
				got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("A"), 100000, mode.mode)
				if err == nil || got.Value.Type != "" {
					t.Fatalf("out-of-slice execution: %+v %v", got, err)
				}
			}
		})
	}
}

func TestPublicStringCopyNormalizedHeaderBoundaries(t *testing.T) {
	base := publicStringCopyText(t)
	for _, header := range []string{"row As String", "ByRef row As String", "Optional ByVal row As String", "Optional ByVal row As String = \"A\"", "ByRef row() As String", "ParamArray row() As Variant"} {
		text := strings.Replace(base, "ByVal row As String", header, 1)
		for _, mode := range issue72Modes {
			r := issue72Checked(t, mode.check, text)
			module, err := parseSource(r.ir.source)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.ir.original.publicCopies) != 0 || r.ir.coverage.complete() {
				t.Fatalf("header accepted: %s", header)
			}
			t.Logf("mode=%s header=%s normalized=%+v gaps=%+v", mode.name, header, module.Items[1], r.Gaps)
		}
	}
}

func TestPublicStringCopyExistingProfiles(t *testing.T) {
	base := publicStringCopyText(t)
	text := strings.Replace(base, "As Long\nDim part", "As String\nDim part", 1)
	text = strings.Replace(text, "Main = Len(part)", "Main = part", 1)
	for _, mode := range issue72Modes {
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args(" 猫😀 "), 100000, mode.mode)
		if err != nil || got.Value.Type != "String" || got.Value.String != " 猫😀 " {
			t.Fatalf("existing String result profile: %+v %v", got, err)
		}
		mixed := strings.Replace(base, "ByVal row As String)", "ByVal row As String, ByVal n As Long)", 1)
		got, err = ExecuteFunction(t.Context(), issue72Input(mixed), "Main", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "abc"}, {Kind: ExecutionArgumentLong, Long: 0}}, 100000, mode.mode)
		if err != nil || got.Value.Long != 3 {
			t.Fatalf("existing mixed entry: %+v %v", got, err)
		}
	}
}

func TestPublicStringCopyUTF16BudgetAndCancellation(t *testing.T) {
	text := publicStringCopyText(t)
	// Derived from the prepared copy: 3 entry units + (statement,load,3
	// store-copy units) + (result assignment,load,Len) = 11 charges.
	for _, mode := range issue72Modes {
		got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), 11, mode.mode)
		if err != nil || got.Value.Long != 3 || got.Instructions != 11 {
			t.Fatalf("candidate copy accounting: %+v %v", got, err)
		}
		for _, budget := range []uint64{5, 6, 7} {
			got, err = ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), budget, mode.mode)
			ee := issue70Failure(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget, 0)
			issue70Site(t, ee.Span, text, "part = row", 85)
			ctx, cancel := context.WithCancel(t.Context())
			hook := &issue70CancelAtCheck{Context: ctx, cancel: cancel, remaining: int(budget) + 3}
			got, err = ExecuteFunction(hook, issue72Input(text), "Main", issue72Args("猫😀"), 100000, mode.mode)
			cancel()
			ee = issue70Failure(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled, 0)
			if !errors.Is(err, context.Canceled) {
				t.Fatal("lost cancellation cause")
			}
			issue70Site(t, ee.Span, text, "part = row", 85)
			t.Logf("mode=%s budget=%d cancel-check=%d copy-site=%v", mode.name, budget, budget+3, ee.Span)
		}
	}
}

func TestPublicStringCopyWithResultReadback(t *testing.T) {
	const text = `Option Explicit
Public Function Main(ByVal row As String) As String
Dim part As String
Dim oldCopy As String
Dim resultCopy As String
part = "old"
oldCopy = part
part = row
Main = "before|"
resultCopy = Main
Main = "after|"
Main = Main & resultCopy
Main = Main & oldCopy
Main = Main & "|"
Main = Main & part
End Function
`
	for _, mode := range issue72Modes {
		t.Run(mode.name, func(t *testing.T) {
			r := issue72Checked(t, mode.check, text)
			proc := &r.ir.procedures[0]
			if !r.ir.coverage.complete() || len(proc.operations) < 5 || len(r.ir.original.publicCopies) != 1 ||
				len(r.ir.original.stringResultCopies) != 1 || proc.operations[2].assignment == nil || proc.operations[4].assignment == nil ||
				proc.operations[2].assignment.value.declaration != proc.parameters[0] ||
				proc.operations[4].assignment.value.declaration != proc.result {
				t.Fatal("parameter and result copies must read their own declarations")
			}
			got, err := ExecuteFunction(t.Context(), issue72Input(text), "Main", issue72Args("猫😀"), 100000, mode.mode)
			if err != nil || got.Value != (ExecutionValue{Type: "String", String: "after|before|old|猫😀"}) {
				t.Fatalf("readback of prior result, prior local and formal: %+v %v", got, err)
			}
		})
	}
}
