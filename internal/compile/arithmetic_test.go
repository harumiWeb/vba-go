package compile

import (
	"strings"
	"testing"
)

// AR01..AR08: independently specified in m1-arithmetic-expectations.md.
// These assertions concern static facts, not Microsoft VBA or execution results.
func TestArithmeticAssignments(t *testing.T) {
	for _, operator := range []string{"+", "-", "*"} {
		for _, operands := range []struct{ left, right, typ string }{
			{"1", "2", "Integer"}, {"1", "a", "Long"}, {"a", "2", "Long"}, {"a", "b", "Long"},
		} {
			for _, target := range []string{"Calculate", "a", "b"} {
				expression := operands.left + " " + operator + " " + operands.right
				t.Run(target+"="+expression, func(t *testing.T) {
					p := projectChecked(t, functionModule("ByVal a As Long", "Dim b As Long\n"+target+" = "+expression+"\n"))
					r := p.Modules[0].Result
					if len(r.Gaps) != 0 || len(r.Violations) != 0 || len(r.ValueAssignments) != 1 || !r.ir.coverage.complete() {
						t.Fatalf("AR01 missing typed assignment: %+v", r)
					}
					a := r.ir.procedures[0].operations[0].assignment
					if a == nil || a.value.typ != operands.typ || a.value.site.Text != expression || a.value.binary == nil || a.value.binary.operator.Text != operator || a.conversion != (letConversion{operands.typ, "Long"}) {
						t.Fatalf("AR01 type/operator/conversion: %+v", a)
					}
					binary := a.value.binary
					for i, value := range []boundValue{binary.left, binary.right} {
						text := []string{operands.left, operands.right}[i]
						typ := "Integer"
						if text == "a" || text == "b" {
							typ = "Long"
							role := boundParameterRole
							if text == "b" {
								role = boundLocalRole
							}
							requireBoundSymbol(t, r.ir, value.declaration, role, text)
						} else if value.declaration != (boundID{}) {
							t.Fatal("literal acquired a declaration")
						}
						if value.site.Text != text || value.typ != typ || []letConversion{binary.leftConversion, binary.rightConversion}[i] != (letConversion{typ, operands.typ}) {
							t.Fatalf("AR02 operand order/type: %+v", binary)
						}
					}
					if (a.target.id.role == boundResultRole) != (target == "Calculate") {
						t.Fatal("target role")
					}
				})
			}
		}
	}
}

func arithmeticShape(v boundValue) string {
	if v.binary != nil {
		return "(" + arithmeticShape(v.binary.left) + v.binary.operator.Text + arithmeticShape(v.binary.right) + ")"
	}
	if v.group != nil {
		return "[" + arithmeticShape(*v.group) + "]"
	}
	return v.site.Text
}

func TestArithmeticStructureAndOverflow(t *testing.T) {
	for _, tc := range []struct{ expression, shape, typ string }{
		{"a * 10", "(a*10)", "Long"}, {"10 * a", "(10*a)", "Long"},
		{"a + 2 * 3", "(a+(2*3))", "Long"}, {"a - 2 - 3", "((a-2)-3)", "Long"},
		{"(a + 2) * 3", "([(a+2)]*3)", "Long"}, {"a - (2 - 3)", "(a-[(2-3)])", "Long"},
		{"((a * 10))", "[[(a*10)]]", "Long"},
		{"32767 + 1", "(32767+1)", "Integer"}, {"32767 * 32767", "(32767*32767)", "Integer"},
		{"0 - 32767 - 2", "((0-32767)-2)", "Integer"},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			for _, newline := range []string{"\n", "\r\n"} {
				m := functionModule("ByVal a As Long", "' 日本語😀\nCalculate = "+tc.expression+"\n")
				m.Text = strings.ReplaceAll(m.Text, "\n", newline)
				p, err := NewProject("ExperimentProject", []ModuleInput{m})
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					r, err := CheckProject(p)
					if err != nil || len(r.Modules[0].Result.ValueAssignments) != 1 || len(r.Modules[0].Result.Violations) != 0 || !r.Modules[0].Result.ir.coverage.complete() {
						t.Fatalf("AR03/04: %+v %v", r, err)
					}
					value := r.Modules[0].Result.ir.procedures[0].operations[0].assignment.value
					if arithmeticShape(value) != tc.shape || value.typ != tc.typ {
						t.Fatalf("shape/type: %s %s", arithmeticShape(value), value.typ)
					}
					var positions func(boundValue)
					positions = func(v boundValue) {
						if mustSpanText(t, v.site.Span) != v.site.Text || v.site.Span.Source() != r.Modules[0].Source {
							t.Fatal("AR07 value ownership")
						}
						if v.binary != nil {
							if mustSpanText(t, v.binary.operator.Span) != v.binary.operator.Text {
								t.Fatal("operator span")
							}
							positions(v.binary.left)
							positions(v.binary.right)
						}
						if v.group != nil {
							positions(*v.group)
						}
					}
					positions(value)
				}
			}
		})
	}
}

func TestArithmeticPending(t *testing.T) {
	for _, statements := range []string{
		"Calculate = absent * 10\n", "Calculate = a * absent\n", "Calculate = a * 32768\n",
		"Calculate = b * 10\nDim b As Long\n", "Dim b As Long\nDim B As Long\nCalculate = b * 10\n",
		"Dim a As Long\nCalculate = a * 10\n", // parameter/local conflict
		"Dim b As String\nCalculate = b * 10\n", "Const b = 1\nCalculate = a * 10\n",
		"Dim Calculate As Long\nCalculate = a * 10\n",
		"Calculate = a / 10\n", "Calculate = a > 10\n", "Calculate = a And 10\n", "Calculate = -32768\n", "Calculate = +a * 10\n", "Calculate = -\"x\"\n",
		"Calculate = a * Provider.Value()\n", "Calculate = a * \"x\"\n", "Calculate = a *\n", "Calculate = a * _\n10\n",
		"absent = a * 10\n", "Dim b As String\nb = a * 10\n",
	} {
		t.Run(statements, func(t *testing.T) {
			p := projectChecked(t, functionModule("ByVal a As Long", statements))
			r := p.Modules[0].Result
			if len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 || r.ir.coverage.complete() || len(r.ir.procedures) > 0 && len(r.ir.procedures[0].operations) != 0 {
				t.Fatalf("AR05/06 partial expression became success: %+v", r)
			}
			for _, v := range r.Violations {
				if v.Code != "compile.duplicate-local" {
					t.Fatalf("false violation: %+v", v)
				}
			}
		})
	}
	// A local in another procedure does not supply an operand declaration.
	r := checked(t, functionModule("", "Calculate = a * 10\n").Text+"Sub Other()\nDim a As Long\nEnd Sub\n")
	if len(r.ValueAssignments) != 0 || len(r.Gaps) == 0 || len(r.Violations) != 0 {
		t.Fatal("cross-procedure operand binding")
	}
}

func TestArithmeticOperandGapPositions(t *testing.T) {
	for _, expression := range []string{"absent * a", "a * absent", "32768 + a", "a - 32768"} {
		t.Run(expression, func(t *testing.T) {
			text := functionModule("ByVal a As Long", "' 日本語😀\nCalculate = "+expression+"\n").Text
			r := checked(t, text)
			if len(r.ValueAssignments) != 0 || len(r.Violations) != 0 || len(r.Gaps) != 1 || len(r.ir.coverage.holes) != 1 {
				t.Fatalf("AR05 incomplete operand lost: %+v", r)
			}
			want, code := "absent", "compile.name-lookup-unverified"
			if strings.Contains(expression, "32768") {
				want, code = "32768", "compile.unsupported-literal"
			}
			gap := r.Gaps[0]
			if string(gap.Code) != code {
				t.Fatalf("wrong uncertainty: %+v", gap)
			}
			assertFunctionSite(t, gap.Span, r.ir.source, want, strings.Index(text, want))
		})
	}
}
