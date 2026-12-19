package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
)

// BRL01..BRL07 are specified expectations, not Microsoft observations.
func TestByRefDirectLocalType(t *testing.T) {
	for _, mode := range []string{"", "ByRef "} {
		for _, typ := range []string{"Long", "String", "Boolean"} {
			t.Run(mode+typ, func(t *testing.T) {
				for _, eol := range []string{"\n", "\r\n"} {
					consumer := strings.ReplaceAll(body("' 日本語😀\nDim value As "+typ+"\nCall Provider.Work(vAlUe)\n"), "\n", eol)
					provider := strings.ReplaceAll("Option Explicit\nSub Work("+mode+"amount As Long)\nEnd Sub\n", "\n", eol)
					project, err := NewProjectWithReferenceNames("Experiment", []ModuleInput{{"Consumer", consumer, true}, {"Provider", provider, true}}, nil)
					if err != nil {
						t.Fatal(err)
					}
					for range 2 {
						p, err := CheckProject(project)
						if err != nil {
							t.Fatal(err)
						}
						r := p.Modules[0].Result
						want := []diagnostic.Code(nil)
						if typ != "Long" {
							want = []diagnostic.Code{"compile.argument-type"}
						}
						if !slices.Equal(codes(r), want) {
							t.Fatalf("BRL01/02 independent type expectation: got %v, want %v", codes(r), want)
						}
						wantOperations := 0
						if typ == "Long" {
							wantOperations = 1
						}
						if len(r.Calls) != 1 || !r.Calls[0].argumentsAssociated || r.Calls[0].ArgumentsChecked || len(r.Calls[0].Arguments) != 0 || len(r.ir.procedures[0].operations) != wantOperations || wantOperations == 1 && r.ir.procedures[0].operations[0].call == nil || len(r.ir.coverage.holes) != 0 || slices.Contains(gapCodes(r), "compile.call-arguments-unverified") || r.ir.coverage.complete() != (typ == "Long") {
							t.Fatalf("BRL01 type proof became value/Location IR: %+v", r)
						}
						c := r.Calls[0]
						if len(c.byrefLocals) != 1 {
							t.Fatalf("BRL01/02 missing static type evidence: %+v", c)
						}
						evidence := c.byrefLocals[0]
						if evidence.sourceType != typ || evidence.compatible != (typ == "Long") || evidence.association.parameter.Name.Text != "amount" || evidence.association.actual.Value.Text != "vAlUe" {
							t.Fatalf("BRL01/02 incorrect type evidence: %+v", evidence)
						}
						assertFunctionSite(t, evidence.declaration.Span, p.Modules[0].Source, "value", strings.Index(consumer, "value"))
						if typ != "Long" {
							v := r.Violations[0]
							assertFunctionSite(t, v.Span, p.Modules[0].Source, "vAlUe", strings.Index(consumer, "vAlUe"))
							assertFunctionSite(t, v.Previous, p.Modules[1].Source, "Long", strings.Index(provider, "Long"))
						}
					}
				}
			})
		}
	}
}

func TestByRefSimpleFunctionLocals(t *testing.T) {
	for _, mode := range []string{"", "ByRef "} {
		for _, typ := range []string{"Long", "String", "Boolean"} {
			text := simpleText(mode+"a As Long", "a:=value", "Dim value As "+typ+"\n")
			for _, r := range simpleResults(t, text, true) {
				want := []diagnostic.Code(nil)
				if typ != "Long" {
					want = []diagnostic.Code{"compile.argument-type"}
				}
				if !slices.Equal(codes(r), want) || len(r.Calls) != 1 || len(r.Calls[0].byrefLocals) != 1 || r.Calls[0].ArgumentsChecked || len(r.ValueAssignments) != 1 || len(r.ir.procedures[0].operations) != 0 || r.ir.coverage.complete() {
					t.Fatalf("BRL01/02/07 Check/project function evidence: %+v", r)
				}
			}
		}
	}
}

func TestByRefLocalPendingBoundaries(t *testing.T) {
	// Call's argument-list parentheses must not erase extra grouping around an
	// individual argument, including the named-argument form.
	for _, args := range []string{"(value)", "((value))", "amount:=(value)"} {
		r := byvalProject(t, body("Dim value As String\nCall Provider.Work("+args+")\n"), "ByRef amount As Long").Modules[0].Result
		if len(r.Violations) != 0 || len(r.Calls) != 1 || len(r.Calls[0].byrefLocals) != 0 || r.Calls[0].ArgumentsChecked || len(r.Gaps) == 0 || len(r.ir.procedures[0].operations) != 0 {
			t.Fatalf("BRL03 Call list/group distinction lost: %+v", r)
		}
	}
	for _, args := range []string{"(value)", "((value))", "a:=(value)", "1", "32768", "1&", "value + 0", "CLng(value)", "GetValue()", "\"1\"", "True", "Nothing", "Other.Value", "ByVal value"} {
		t.Run(args, func(t *testing.T) {
			for _, r := range simpleResults(t, simpleText("ByRef a As Long", args, "Dim value As String\n"), true) {
				if len(r.Violations) != 0 || len(r.Calls) != 1 || len(r.Calls[0].byrefLocals) != 0 || r.Calls[0].ArgumentsChecked || len(r.Calls[0].Arguments) != 0 || len(r.Gaps) == 0 || len(r.ir.procedures[0].operations) != 0 {
					t.Fatalf("BRL03/06 value expression became direct Location type proof: gaps=%v calls=%+v", gapCodes(r), r.Calls)
				}
			}
		})
	}
	for _, statements := range []string{
		"Call Provider.Work(value)\n", "Call Provider.Work(value)\nDim value As String\n",
		"Dim value As String\nCall Provider.Work(value)\nDim VALUE As String\n",
		"Dim value As Long\nDim VALUE As String\nCall Provider.Work(value)\n",
		"Dim value As Variant\nCall Provider.Work(value)\n", "Dim value As UnknownType\nCall Provider.Work(value)\n",
		"Dim value As String * 3\nCall Provider.Work(value)\n", "Dim value(1) As String\nCall Provider.Work(value)\n",
		"Dim value As String\nConst hidden = 1\nCall Provider.Work(value)\n",
	} {
		r := byvalProject(t, body(statements), "ByRef amount As Long").Modules[0].Result
		if slices.Contains(codes(r), "compile.argument-type") || len(r.Gaps) == 0 {
			t.Fatalf("BRL05 incomplete local became mismatch: %+v", r)
		}
		for _, c := range r.Calls {
			if len(c.byrefLocals) != 0 || c.ArgumentsChecked {
				t.Fatalf("BRL05 incomplete local became checked: %+v", c)
			}
		}
	}
	for _, caller := range []string{
		"Sub Entry(ByRef value As Long)\n", "Sub Entry(ByVal value As Long)\n",
		"Function value() As Long\n", "Function value() As Long\nDim value As String\n",
	} {
		end := "End Sub\n"
		if strings.HasPrefix(caller, "Function") {
			end = "End Function\n"
		}
		r := byvalProject(t, "Option Explicit\n"+caller+"Call Provider.Work(value)\n"+end, "ByRef amount As Long").Modules[0].Result
		if len(r.Calls) != 1 || len(r.Calls[0].byrefLocals) != 0 || r.Calls[0].ArgumentsChecked || slices.Contains(codes(r), "compile.argument-type") || len(r.Gaps) == 0 {
			t.Fatalf("BRL05 parameter/result became explicit local proof: %+v", r)
		}
	}
}

func TestByRefLocalUnknownSignatureAndLookup(t *testing.T) {
	for _, params := range []string{"ByRef amount As UnknownType", "ByRef amount As String", "Optional amount As Long", "amount() As Long"} {
		r := byvalProject(t, body("Dim value As String\nCall Provider.Work(value)\n"), params).Modules[0].Result
		if len(r.Calls) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
			t.Fatalf("BRL05 unknown signature became mismatch: %+v", r)
		}
	}
	p := projectChecked(t, ModuleInput{"Consumer", body("Dim value As String\nCall Provider.Work(value)\n"), true}, ModuleInput{"Provider", "Option Explicit\nSub Work(ByRef amount As Long)\nEnd Sub\n", true})
	if r := p.Modules[0].Result; len(r.Calls) != 0 || len(r.Violations) != 0 || !slices.Contains(gapCodes(r), "compile.call-lookup-unverified") {
		t.Fatalf("BRL05 unknown references became mismatch: %+v", r)
	}
}

func TestByRefLocalNamedMixedAndArity(t *testing.T) {
	for _, tc := range []struct {
		params, args string
		formals      []string
		mismatches   int
	}{
		{"ByRef a As Long, b As Long", "b:=s, a:=x", []string{"b", "a"}, 1},
		{"a As Long, ByRef b As Long", "s, b:=s", []string{"a", "b"}, 2},
		{"ByVal a As Long, ByRef b As Long", "1, b:=s", []string{"b"}, 1},
		{"ByRef a As Long, ByVal b As Long", "b:=1, a:=x", []string{"a"}, 0},
		{"ByRef a As Long, ByRef b As Long", "1, b:=s", []string{"b"}, 1},
	} {
		for _, r := range simpleResults(t, simpleText(tc.params, tc.args, "Dim s As String\ns = \"1\"\n"), true) {
			c := r.Calls[0]
			if len(c.byrefLocals) != len(tc.formals) || !c.argumentsAssociated || c.ArgumentsChecked || len(c.Arguments) != 0 || len(r.Violations) != tc.mismatches {
				t.Fatalf("BRL04 mixed/partial type proofs: %+v", r)
			}
			for i, proof := range c.byrefLocals {
				if proof.association.parameter.Name.Text != tc.formals[i] {
					t.Fatal("BRL04 proofs reordered to formal order")
				}
			}
			for _, code := range codes(r) {
				if code != "compile.argument-type" {
					t.Fatalf("BRL04 unexpected violation %s", code)
				}
			}
		}
	}
	for _, tc := range []struct{ args, code string }{
		{"", "compile.argument-count"}, {"s, s", "compile.argument-count"},
		{"wrong:=s", "compile.argument-name"}, {"s, a:=s", "compile.argument-duplicate"},
		{"a:=s, s", "compile.argument-order"},
	} {
		for _, r := range simpleResults(t, simpleText("ByRef a As Long", tc.args, "Dim s As String\n"), true) {
			if !slices.Equal(codes(r), []diagnostic.Code{diagnostic.Code(tc.code)}) || len(r.Calls[0].byrefLocals) != 0 || r.Calls[0].argumentsAssociated {
				t.Fatalf("BRL04/06 association failure became type proof: %+v", r)
			}
		}
	}
}
