package compile

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func TestByRefConceptFileAndOwnedLocations(t *testing.T) {
	data, err := os.ReadFile("../cmd/compilecheck/testdata/byref-concept.bas")
	if err != nil {
		t.Fatal(err)
	}
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("' 日本語😀\n"+strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", nl)
		for _, r := range simpleResults(t, text, true) {
			if len(r.Calls) != 1 || !slices.Equal(codes(r), []diagnostic.Code{"compile.argument-count"}) || len(r.ValueAssignments) != 1 || len(r.ir.coverage.holes) != 2 {
				t.Fatalf("BR07 file lost independent arity/coverage: %+v", r)
			}
			c := r.Calls[0]
			assertFunctionSite(t, c.Span, r.ir.source, "Calculate(10, 20)", strings.Index(text, "Calculate(10, 20)"))
			assertFunctionSite(t, c.Declaration.Span, r.ir.source, "Calculate", strings.Index(text, "Function Calculate")+len("Function "))
			p := c.parameters[0]
			body := r.ir.procedures[1].operations
			if len(body) != 1 || body[0].assignment == nil || body[0].assignment.value.binary.left.declaration != r.ir.procedures[1].parameters[0] || body[0].assignment.target.id != r.ir.procedures[1].result {
				t.Fatal("BRB04 concept body lost independent ByRef declaration association")
			}
			assertFunctionSite(t, p.Name.Span, r.ir.source, "a", strings.Index(text, "(a As Long)")+1)
			if p.PassingMode != syntax.ByRef || p.Passing.Span.HasLocation() || r.ir.symbols[r.ir.procedures[1].parameters[0]].passingMode != syntax.ByRef {
				t.Fatal("BR01/08 implicit mode or inventory lost")
			}
			foundY := false
			for _, g := range r.Gaps {
				if g.Code == "compile.value-assignment-unverified" {
					assertFunctionSite(t, g.Span, r.ir.source, "y", strings.Index(text, "y ="))
					foundY = true
				}
			}
			if !foundY || slices.Contains(gapCodes(r), "compile.byref-parameter-unverified") {
				t.Fatal("BR06/07 undeclared y gap lost or runtime storage leaked into static coverage")
			}
		}
	}
}

// BR01..BR08: independent specified expectations, never reference observations.
func TestByRefSignatureCountAndAssociation(t *testing.T) {
	for _, mode := range []string{"", "ByRef "} {
		for _, tc := range []struct {
			args, code string
			associated bool
		}{
			{"10", "", true}, {"x", "", true}, {"a:=x", "", true},
			{"", "compile.argument-count", false}, {"10, 20", "compile.argument-count", false},
			{"wrong:=10", "compile.argument-name", false},
			{"10, a:=20", "compile.argument-duplicate", false},
			{"a:=10, 20", "compile.argument-order", false},
		} {
			t.Run(mode+tc.args, func(t *testing.T) {
				for _, r := range simpleResults(t, simpleText(mode+"a As Long", tc.args, ""), true) {
					if len(r.Calls) != 1 || slices.Contains(gapCodes(r), "compile.byref-parameter-unverified") || (tc.code == "" && !slices.Contains(gapCodes(r), "compile.call-arguments-unverified")) {
						t.Fatalf("BR01 lost function-call or runtime/static distinction: %+v", r)
					}
					c := r.Calls[0]
					if c.ArgumentsChecked || len(c.Arguments) != 0 || c.argumentsAssociated != tc.associated || len(c.parameters) != 1 || c.parameters[0].PassingMode != syntax.ByRef || len(r.ir.procedures[0].operations) != 0 || r.ir.coverage.complete() {
						t.Fatalf("BR02/03 reference call became checked values/IR: %+v", c)
					}
					want := []diagnostic.Code(nil)
					if tc.code != "" {
						want = []diagnostic.Code{diagnostic.Code(tc.code)}
					}
					if !slices.Equal(codes(r), want) {
						t.Fatalf("BR02/04 missing independent association proof: %+v", r)
					}
					if tc.associated {
						if !slices.Contains(gapCodes(r), "compile.call-arguments-unverified") || len(c.associations) != 1 || c.associations[0].parameter.Name.Text != "a" || c.associations[0].parameter.PassingMode != syntax.ByRef {
							t.Fatalf("BR03 association is not a complete argument check: %+v", c)
						}
					} else if len(c.associations) != 0 {
						t.Fatal("partial association escaped a violation")
					}
					if tc.code == "compile.argument-count" {
						v := r.Violations[0]
						if v.Span != c.Span || v.Previous != c.Declaration.Span {
							t.Fatal("BR02 count lost call/declaration sites")
						}
					}
				}
			})
		}
	}
}

func TestByRefMixedNamedAssociations(t *testing.T) {
	for _, params := range []string{"a As Long, ByRef b As Long", "ByRef a As Long, ByVal b As Long", "ByVal a As Long, b As Long"} {
		for _, args := range []string{"b:=20, A:=x", "x, b:=20"} {
			for _, r := range simpleResults(t, simpleText(params, args, ""), true) {
				c := r.Calls[0]
				if len(r.Violations) != 0 || !c.argumentsAssociated || len(c.associations) != 2 || c.ArgumentsChecked || len(c.Arguments) != 0 || !slices.Contains(gapCodes(r), "compile.call-arguments-unverified") {
					t.Fatalf("BR03 mixed association: %+v", r)
				}
				for _, a := range c.associations {
					if a.parameter.Name.Span.Source() != r.ir.source || a.actual.Value.Span.Source() != r.ir.source || a.actual.Label.Text != "" && !strings.EqualFold(a.actual.Label.Text, a.parameter.Name.Text) {
						t.Fatalf("BR03 source/formal association: %+v", a)
					}
				}
				first := "a"
				if strings.HasPrefix(args, "b:=") {
					first = "b"
				}
				if c.associations[0].parameter.Name.Text != first {
					t.Fatal("source evaluation order changed to formal order")
				}
			}
		}
	}
}

func TestByRefUnsupportedProofGates(t *testing.T) {
	for _, args := range []string{"10 + 20, 30", "(10), 20", ",10,20", "10,", "ByVal 10, 20"} {
		for _, r := range simpleResults(t, simpleText("a As Long", args, ""), true) {
			if len(r.Violations) != 0 || len(r.Gaps) == 0 || len(r.Calls) != 1 || r.Calls[0].argumentsAssociated || r.Calls[0].ArgumentsChecked {
				t.Fatalf("BR04 unknown shape inferred arity: %+v", r)
			}
		}
	}
	// Plain ParamArray moved to PA; a fixed ByRef followed by ParamArray stays pending.
	for _, params := range []string{"Optional a As Long", "ByRef first As Long, ParamArray a() As Variant", "ByRef a As String", "a() As Long", "a As Long, b As Long, c As Long"} {
		for _, r := range simpleResults(t, simpleText(params, "10, 20, 30, 40", ""), true) {
			if len(r.Violations) != 0 || len(r.Calls) != 0 || !slices.Contains(gapCodes(r), "compile.call-lookup-unverified") {
				t.Fatalf("BR05 unsupported signature made arity proof: %+v", r)
			}
		}
	}
	base := simpleText("a As Long", "10, 20", "")
	for _, text := range []string{base + "Public other As Long\n", base + "Function CALCULATE(ByRef other As Long) As Long\nEnd Function\n", simpleText("a As Long", "10, 20", "Dim Calculate As Long\n"), simpleText("a As Long", "10, 20", "Const other = 1\n")} {
		for _, r := range simpleResults(t, text, true) {
			if len(r.Calls) != 0 || slices.Contains(codes(r), "compile.argument-count") || !slices.Contains(gapCodes(r), "compile.call-lookup-unverified") {
				t.Fatalf("BR05 incomplete/ambiguous namespace made arity proof: %+v", r)
			}
		}
	}
	for _, r := range simpleResults(t, base, false) {
		if len(r.Calls) != 0 || len(r.Violations) != 0 {
			t.Fatal("BR05 unknown attributes became signature proof")
		}
	}
	// A qualified call needs the project tier, unlike an earlier same-module match.
	p := projectChecked(t, ModuleInput{"Consumer", body("Call Provider.Work(10, 20)\n"), true}, ModuleInput{"Provider", "Option Explicit\nSub Work(a As Long)\nEnd Sub\n", true})
	if c := p.Modules[0].Result; len(c.Calls) != 0 || len(c.Violations) != 0 || !slices.Contains(gapCodes(c), "compile.call-lookup-unverified") {
		t.Fatalf("BR05 unknown project references became arity proof: %+v", c)
	}
}

func TestByRefForwardingDoesNotBecomeValueIR(t *testing.T) {
	for _, mode := range []string{"", "ByRef "} {
		for _, statement := range []string{"Call Provider.Work(a)"} {
			text := "Option Explicit\nFunction Calculate(" + mode + "a As Long) As Long\n" + statement + "\nEnd Function\n"
			p := withReferenceNames(t, nil, ModuleInput{"Consumer", text, true}, ModuleInput{"Provider", "Option Explicit\nSub Work(ByVal amount As Long)\nEnd Sub\n", true})
			r := p.Modules[0].Result
			if len(r.Assignments) != 0 || len(r.ValueAssignments) != 0 || len(r.Violations) != 0 || len(r.ir.procedures[0].operations) != 0 || len(r.ir.coverage.holes) != 1 || !slices.Contains(gapCodes(r), "compile.call-arguments-unverified") || slices.Contains(gapCodes(r), "compile.byref-parameter-unverified") {
				t.Fatalf("BR06 reference storage was treated as an ordinary value: %+v", r)
			}
			for _, c := range r.Calls {
				if c.ArgumentsChecked || len(c.Arguments) != 0 {
					t.Fatal("BR06 reference parameter forwarded as checked ByVal")
				}
			}
			id := r.ir.procedures[0].parameters[0]
			symbol := r.ir.symbols[id]
			if symbol.passingMode != syntax.ByRef || symbol.passing.Text != strings.TrimSpace(mode) {
				t.Fatalf("BR06 inventory lost mode/token: %+v", symbol)
			}
		}
	}
}

func TestByRefQualifiedKnownSignature(t *testing.T) {
	for _, mode := range []string{"Sub", "Function", "RHS"} {
		for _, params := range []string{"first As Long", "ByRef first As Long"} {
			for _, args := range []string{"first:=1", "", "1, 2", "absent:=1"} {
				r := namedProject(t, mode, params, args).Modules[0].Result
				if len(r.Calls) != 1 || r.Calls[0].ArgumentsChecked || len(r.Calls[0].parameters) != 1 {
					t.Fatalf("BR01 qualified target/signature lost: %+v", r)
				}
				want := []diagnostic.Code{"compile.argument-count"}
				if args == "first:=1" {
					want = nil
					if !r.Calls[0].argumentsAssociated || !slices.Contains(gapCodes(r), "compile.call-arguments-unverified") {
						t.Fatal("BR03 qualified count match became checked")
					}
				} else if args == "absent:=1" {
					want = []diagnostic.Code{"compile.argument-name"}
				}
				if !slices.Equal(codes(r), want) {
					t.Fatalf("BR04 qualified mismatch: %+v", r)
				}
			}
		}
	}
}
