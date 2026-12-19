package compile

import (
	"strings"
	"testing"
)

// CP01..08 are derived from the pinned specification in
// docs/design/m1-comparison-expectations.md, not from engine/oracle outputs.
func TestComparisonOperatorsAndTypes(t *testing.T) {
	for _, operator := range []string{"=", "<>", "<", ">", "<=", ">="} {
		for _, pair := range []struct{ left, right, lt, rt, numeric string }{
			{"1", "2", "Integer", "Integer", "Integer"},
			{"1", "a", "Integer", "Long", "Long"},
			{"a", "2", "Long", "Integer", "Long"},
			{"a", "b", "Long", "Long", "Long"},
		} {
			expression := pair.left + " " + operator + " " + pair.right
			t.Run(expression, func(t *testing.T) {
				text := "Option Explicit\nSub Work(ByVal a As Long)\nDim b As Long\nDim flag As Boolean\nflag = " + expression + "\nIf " + expression + " Then\nflag = False\nElse\nflag = True\nEnd If\nEnd Sub\n"
				p := projectChecked(t, ModuleInput{"Sample", text, true}, ModuleInput{"Other", text, true})
				for _, r := range []Result{checked(t, text), p.Modules[0].Result, p.Modules[1].Result} {
					if len(r.Violations) != 0 || len(r.Gaps) != 0 || !r.ir.coverage.complete() || len(r.ValueAssignments) != 3 {
						t.Fatalf("CP01 missing comparison: %+v", r)
					}
					ops := r.ir.procedures[0].operations
					if len(ops) != 2 || ops[0].assignment == nil || ops[1].branch == nil {
						t.Fatalf("CP01/04 structure: %+v", ops)
					}
					a, branch := ops[0].assignment, ops[1].branch
					if a.target.typ != "Boolean" || a.conversion != (letConversion{"Boolean", "Boolean"}) || branch.conversion == nil || *branch.conversion != (letConversion{"Boolean", "Boolean"}) || branch.contextType != "Boolean" || len(branch.then) != 1 || len(branch.otherwise) != 1 {
						t.Fatalf("CP01 numeric/context conversion confused: %+v %+v", a, branch)
					}
					for _, v := range []boundValue{a.value, branch.condition} {
						if v.typ != "Boolean" || v.binary == nil || v.site.Text != expression {
							t.Fatalf("CP01 result: %+v", v)
						}
						b := v.binary
						if b.operator.Text != operator || b.left.site.Text != pair.left || b.right.site.Text != pair.right || b.left.typ != pair.lt || b.right.typ != pair.rt || b.leftConversion != (letConversion{pair.lt, pair.numeric}) || b.rightConversion != (letConversion{pair.rt, pair.numeric}) {
							t.Fatalf("CP01 operand order/type/conversion: %+v", b)
						}
						for _, operand := range []boundValue{b.left, b.right} {
							if operand.typ == "Long" {
								role := boundParameterRole
								if operand.site.Text == "b" {
									role = boundLocalRole
								}
								requireBoundSymbol(t, r.ir, operand.declaration, role, operand.site.Text)
							} else if operand.declaration != (boundID{}) {
								t.Fatal("CP01 literal acquired declaration")
							}
						}
					}
				}
			})
		}
	}
}

func TestComparisonStructurePositionsAndOverflow(t *testing.T) {
	for _, tc := range []struct{ expression, shape, numeric string }{
		{"a + 2 * 3 < b - 1", "((a+(2*3))<(b-1))", "Long"},
		{"(a + 2) * 3 >= (b - 1)", "(([(a+2)]*3)>=[(b-1)])", "Long"},
		{"((a = b))", "[[(a=b)]]", "Long"},
		{"32767 + 1 = 0", "((32767+1)=0)", "Integer"},
		{"0 - 32767 - 2 <> 0", "(((0-32767)-2)<>0)", "Integer"},
		{"32767 * 32767 > a", "((32767*32767)>a)", "Long"},
	} {
		for _, eol := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\ufeff"} {
				text := bom + strings.ReplaceAll(body("' 日本語😀\nDim a As Long\nDim b As Long\nDim flag As Boolean\nflag = "+tc.expression+"\nIf "+tc.expression+" Then\nflag = True\nElse\nflag = False\nEnd If\n"), "\n", eol)
				p, err := NewProject("Experiment", []ModuleInput{{"Sample", text, true}})
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					pr, err := CheckProject(p)
					if err != nil {
						t.Fatal(err)
					}
					for _, r := range []Result{checked(t, text), pr.Modules[0].Result} {
						if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() {
							t.Fatalf("CP02/03: %q %+v", tc.expression, r)
						}
						ops := r.ir.procedures[0].operations
						for i, v := range []boundValue{ops[0].assignment.value, ops[1].branch.condition} {
							start := strings.Index(text, "flag = "+tc.expression) + len("flag = ")
							if i == 1 {
								start = strings.Index(text, "If "+tc.expression) + len("If ")
							}
							if v.typ != "Boolean" || arithmeticShape(v) != tc.shape {
								t.Fatalf("CP02/03 shape: %q %s %+v", tc.expression, arithmeticShape(v), v)
							}
							assertFunctionSite(t, v.site.Span, r.ir.source, tc.expression, start)
							var positions func(boundValue)
							positions = func(value boundValue) {
								if value.site.Span.Source() != r.ir.source || mustSpanText(t, value.site.Span) != value.site.Text {
									t.Fatal("CP07 lost snapshot/byte position")
								}
								if value.group != nil {
									positions(*value.group)
								}
								if b := value.binary; b != nil {
									if b.operator.Span.Source() != r.ir.source || mustSpanText(t, b.operator.Span) != b.operator.Text {
										t.Fatal("CP07 operator site")
									}
									if value.typ == "Boolean" && (b.leftConversion.to != tc.numeric || b.rightConversion.to != tc.numeric) {
										t.Fatalf("CP03 comparison coercions: %+v", b)
									}
									positions(b.left)
									positions(b.right)
								}
								if value.declaration != (boundID{}) && r.ir.symbols[value.declaration].name.Span.Source() != r.ir.source {
									t.Fatal("CP07 declaration snapshot")
								}
							}
							positions(v)
						}
					}
				}
			}
		}
	}
}

func TestComparisonBothBranchesAndPendingCondition(t *testing.T) {
	for _, condition := range []string{"1 = 1", "1 <> 1", "absent < 1", "True = False", `"a" < "b"`, "1 =", "(1 = 2)", "1 / 2 < 3", "1 >< 2"} {
		text := body("Dim n As Long\nIf "+condition+" Then\nn = Calc(1, 2)\nElse\nn = Calc(3, 4)\nEnd If\n") + "Function Calc(ByVal x As Long) As Long\nCalc = x\nEnd Function\n"
		p := projectChecked(t, ModuleInput{"Sample", text, true})
		for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
			// Recovery can invalidate the complete If boundary; use clean,
			// normalized conditions to require both body checks below.
			if condition == "1 =" || condition == "1 >< 2" {
				if len(r.Gaps) == 0 || r.ir.coverage.complete() {
					t.Fatalf("CP05 recovered condition success: %+v", r)
				}
				continue
			}
			if len(r.Violations) != 2 || r.Violations[0].Code != "compile.argument-count" || r.Violations[1].Code != "compile.argument-count" || r.ir.coverage.complete() {
				t.Fatalf("CP04 branch skipped: %q %+v", condition, r)
			}
			for i, needle := range []string{"Calc(1, 2)", "Calc(3, 4)"} {
				assertFunctionSite(t, r.Violations[i].Span, r.ir.source, needle, strings.Index(text, needle))
			}
		}
		// Independent incompleteness in both branches also remains visible.
		r := checked(t, body("Dim b As Boolean\nIf "+condition+" Then\nb = 1\nElse\nb = \"True\"\nEnd If\n"))
		if condition == "1 =" || condition == "1 >< 2" {
			continue
		}
		count := 0
		for _, g := range r.Gaps {
			if g.Code == "compile.value-assignment-unverified" {
				count++
			}
		}
		if count != 2 || len(r.Violations) != 0 || r.ir.coverage.complete() {
			t.Fatalf("CP04 missing branch gaps: %q %+v", condition, r)
		}
	}
}

// Signed decimal operands now flow through the checked unary-minus path.
func TestComparisonPendingOperandsAndTargets(t *testing.T) {
	for _, tc := range []struct{ declarations, expression string }{
		{"", "absent < 1"}, {"", "1 < absent"}, {"", "32768 = 1"}, {"", "1 = 32768"},
		{"Dim x As Boolean\n", "x = x"}, {"Dim x As String\n", "x = 1"},
		{"Dim x As Variant\n", "x < 1"}, {"Dim x As Integer\n", "x = 1"},
		{"", "True = False"}, {"", "Null = 1"},
		{"Dim x As Long\nDim X As Long\n", "x < 1"},
		{"", "(1 = 1) = 1"}, {"", "(1 = 1) + 1"}, {"", "1 < 2 < 3"},
		{"", "1 Is 2"}, {"", "1 Like 2"}, {"", "1 >< 2"}, {"", "1 =< 2"}, {"", "1 => 2"},
		{"", "1 / 2 = 3"}, {"", "Calc() = 1"}, {"", "1& = 2"},
		{"", "1 <"}, {"", "(1 < 2"}, {"", "1 < _\n2"},
	} {
		t.Run(tc.expression+tc.declarations, func(t *testing.T) {
			text := body(tc.declarations + "Dim flag As Boolean\nflag = " + tc.expression + "\n")
			p := projectChecked(t, ModuleInput{"Sample", text, true})
			for _, r := range []Result{checked(t, text), p.Modules[0].Result} {
				if len(r.Gaps) == 0 || len(r.ValueAssignments) != 0 || r.ir.coverage.complete() || len(r.ir.coverage.holes) == 0 {
					t.Fatalf("CP05 partial assignment: %+v", r)
				}
				for _, v := range r.Violations {
					if v.Code != "compile.duplicate-local" {
						t.Fatalf("CP05 false invalidity: %+v", v)
					}
				}
			}
		})
	}
	for _, statements := range []string{
		"Dim flag As Boolean\nflag = later < 1\nDim later As Long\n",
		"Dim flag As Boolean\nflag = outside < 1\n",
		"Dim flag As Boolean\nflag = 1 = 1\nDim FLAG As Boolean\n",
		"Dim n As Long\nn = 1 = 1\n", "Dim s As String\ns = 1 = 1\n",
		"flag = 1 = 1\nDim flag As Boolean\n", "flag = 1 = 1\n",
	} {
		r := checked(t, body(statements)+"Sub Other()\nDim outside As Long\nEnd Sub\n")
		if len(r.Gaps) == 0 || len(r.ValueAssignments) != 0 || r.ir.coverage.complete() {
			t.Fatalf("CP05 target/scope leaked: %+v", r)
		}
		for _, v := range r.Violations {
			if v.Code != "compile.duplicate-local" {
				t.Fatalf("CP05 target false invalidity: %+v", v)
			}
		}
	}
	for _, mode := range []string{"ByRef", ""} {
		r := checked(t, "Option Explicit\nSub Work("+mode+" a As Long)\nDim flag As Boolean\nflag = a = 1\nIf a = 1 Then\nEnd If\nEnd Sub\n")
		if len(r.Gaps) != 0 || len(r.Violations) != 0 || !r.ir.coverage.complete() || len(r.ValueAssignments) != 1 || r.ir.procedures[0].operations[1].branch.conversion == nil || r.ir.procedures[0].operations[0].assignment.value.binary.left.declaration != r.ir.procedures[0].parameters[0] {
			t.Fatalf("BRB01/CP05 ByRef body read lost: %+v", r)
		}
	}
}

func TestComparisonConditionConversionBoundary(t *testing.T) {
	for _, tc := range []struct {
		expr, typ string
		complete  bool
	}{
		{"a", "Long", false}, {"a + 1", "", false}, {"(a)", "", false},
		{"a < 1", "Boolean", true}, {"((a < 1))", "Boolean", true},
		{"absent < a", "", false}, {"a < absent", "", false},
		{"flag = flag", "", false},
		{`"a" = "b"`, "Boolean", true}, {`"a" < "b"`, "", false}, {"True = False", "", false},
	} {
		r := checked(t, body("Dim a As Long\nDim flag As Boolean\nIf "+tc.expr+" Then\nflag = True\nElse\nflag = False\nEnd If\n"))
		if len(r.Violations) != 0 || len(r.ValueAssignments) != 2 {
			t.Fatalf("CP06 invalidity or missing branches: %q %+v", tc.expr, r)
		}
		b := r.ir.procedures[0].operations[0].branch
		if b == nil || b.condition.typ != tc.typ || (b.conversion != nil) != tc.complete || r.ir.coverage.complete() != tc.complete {
			t.Fatalf("CP06 inferred Boolean context: %q %+v", tc.expr, b)
		}
	}
}

func TestComparisonUnresolvedFunctionCallRemainsUnverified(t *testing.T) {
	const text = `Option Explicit
Sub Work()
Dim flag As Boolean
flag = Calc() < 1
End Sub
`
	r := checked(t, text)
	checkedFlagComparison := false
	for _, assignment := range r.ValueAssignments {
		checkedFlagComparison = checkedFlagComparison || assignment.Target.Text == "flag"
	}
	if len(r.Violations) != 0 || checkedFlagComparison || r.ir.coverage.complete() {
		t.Fatalf("Function-call comparison became a checked comparison: %+v", r)
	}
	for _, gap := range r.Gaps {
		if gap.Code == "compile.call-lookup-unverified" {
			return
		}
	}
	t.Fatalf("unresolved Function-call comparison lost its explicit pending diagnostic: %+v", r.Gaps)
}

func TestComparisonOperandGapPositions(t *testing.T) {
	for _, expr := range []string{"absent < a", "a < absent", "32768 = a", "a = 32768"} {
		for _, conditional := range []bool{false, true} {
			statement := "flag = " + expr + "\n"
			if conditional {
				statement = "If " + expr + " Then\nEnd If\n"
			}
			text := body("' 日本語😀\nDim a As Long\nDim flag As Boolean\n" + statement)
			r := checked(t, text)
			if len(r.Violations) != 0 || len(r.ValueAssignments) != 0 || r.ir.coverage.complete() {
				t.Fatalf("CP05/07: %+v", r)
			}
			needle, code := "absent", "compile.name-lookup-unverified"
			if strings.Contains(expr, "32768") {
				needle, code = "32768", "compile.unsupported-literal"
			}
			found := false
			for _, gap := range r.Gaps {
				if string(gap.Code) == code {
					found = true
					assertFunctionSite(t, gap.Span, r.ir.source, needle, strings.Index(text, needle))
				}
			}
			if !found {
				t.Fatalf("CP07 missing operand gap: %+v", r.Gaps)
			}
		}
	}
}

func TestComparisonSyntheticTargetEvidence(t *testing.T) {
	// The ordinary input has no lower-tier absence evidence. Reusing the
	// existing explicitly synthetic workflow must not invent a target binding.
	p := targetProject(t, body("If 1 = 2 Then\ny = 1 = 1\nElse\ny = 1 <> 1\nEnd If\n"))
	assertUndeclared(t, p, 0)
	r := assertUndeclared(t, p.withTargetNameEvidence([]targetNameEvidence{targetEvidence(p, 0, "y")}), 2).Modules[0].Result
	if len(r.ValueAssignments) != 0 || r.ir.coverage.complete() || len(r.ir.coverage.holes) != 2 || r.ir.procedures[0].operations[0].branch == nil {
		t.Fatalf("CP04/05 invented target/flattened branch: %+v", r)
	}
}
