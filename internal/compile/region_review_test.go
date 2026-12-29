package compile

import (
	"errors"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

func checkRegionCodeForReview(t *testing.T, text string) Result {
	t.Helper()
	r, err := checkRuntime(declaredStringInput(text))
	if err != nil || r.ir == nil || !r.ir.coverage.complete() || r.declaredString == nil {
		t.Fatalf("check failed: %v (%+v)", err, r.Gaps)
	}
	return r
}

func requireRegionCodePreparationRejection(t *testing.T, m *boundModule) {
	t.Helper()
	_, _, callable := prepareCallableModule(m, "RegionCode")
	_, _, _, direct := prepareLongFunction(m, "RegionCode")
	for _, result := range []struct {
		name string
		err  error
	}{{"callable", callable}, {"direct", direct}} {
		failure, ok := errors.AsType[*ExecutionError](result.err)
		if !ok || failure.Code != ExecutionUnsupported {
			t.Errorf("%s preparation: expected unsupported, got %v", result.name, result.err)
		}
	}
}

func TestRegionCodeReviewClosureEvidence(t *testing.T) {
	for _, prefix := range []string{"", "Option Explicit\n"} {
		for _, edit := range []struct {
			name   string
			change func(*boundModule)
		}{
			{"checked missing", func(m *boundModule) { m.original.checks.declaredString = nil }},
			{"Bound missing", func(m *boundModule) { m.declaredString = boundID{} }},
			{"both missing", func(m *boundModule) { m.original.checks.declaredString = nil; m.declaredString = boundID{} }},
			{"original and marker missing", func(m *boundModule) { m.original = nil; m.declaredString = boundID{} }},
			{"source procedure missing", func(m *boundModule) {
				m.original.module.Items = nil
				m.original.checks.declaredString = nil
				m.declaredString = boundID{}
			}},
			{"foreign snapshot", func(m *boundModule) {
				m.original.module.Source, _ = source.NewSnapshot(m.source.Text())
			}},
			{"scope contradicts original", func(m *boundModule) {
				m.original.checks.declaredString.extensionSite = source.Span{}
			}},
		} {
			t.Run(prefix+edit.name, func(t *testing.T) {
				r := checkRegionCodeForReview(t, prefix+regionCode)
				edit.change(r.ir)
				requireRegionCodePreparationRejection(t, r.ir)
			})
		}
		t.Run(prefix+"build without checked scope", func(t *testing.T) {
			r := checkRegionCodeForReview(t, prefix+regionCode)
			r.declaredString = nil
			m := buildBoundModule(r.sourceModule, &r, boundSymbols(r.sourceModule))
			if m.coverage.complete() || m.original != nil {
				t.Errorf("assembly did not reject missing evidence before assembling checked operands")
			}
		})
	}
}

func TestRegionCodeReviewTokenBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, operand string }{
		{"group child", "(raw)"},
		{"left operand", "raw & raw"},
		{"right operand", "raw & raw"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(regionCode, "    RegionCode = UCase$(Left$(Trim$(raw), 2))",
				"    Dim ra As String\n    Let ra = \"zz\"\n    RegionCode = UCase$(Left$("+tc.operand+", 2))", 1)
			for _, kind := range []string{"checked", "Bound", "correlated"} {
				t.Run(kind, func(t *testing.T) {
					r := checkRegionCodeForReview(t, text)
					m := r.ir
					a := m.procedures[0].operations[1].assignment
					scope := r.declaredString
					local := scope.names["ra"]
					root := m.original.module.Items[0].Body[2].Expression.Arguments[0].Expression.Call.Arguments[0].Expression
					checked := a.association.expression.arguments[0].arguments[0]
					bound := &a.value.arguments[0].arguments[0]
					var rawName *syntax.Expression
					switch tc.name {
					case "group child":
						rawName, checked, bound = root.Left, checked.left, bound.group
					case "left operand":
						rawName, checked, bound = root.Left, checked.left, &bound.binary.left
					default:
						rawName, checked, bound = root.Right, checked.right, &bound.binary.right
					}
					start, end := rawName.Site.Span.Bounds()
					short, err := m.source.Span(start, end-1)
					if err != nil {
						t.Fatal(err)
					}
					atom := syntax.Atom{Text: "ra", Span: short}
					if kind != "Bound" {
						checked.site, checked.declaration = atom, local.name
					}
					if kind != "checked" {
						bound.site, bound.declaration = atom, local.id
					}
					if kind == "correlated" {
						rawName.Site = atom
					}
					requireRegionCodePreparationRejection(t, m)
				})
			}
		})
	}
}

func TestRegionCodeReviewGroupedPadding(t *testing.T) {
	text := strings.Replace(regionCode, "Trim$(raw)", "( (\t raw \t) )", 1)
	text = strings.ReplaceAll("Option Explicit\n"+text, "\n", "\r\n")
	got, err := ExecuteStringRuntimeFunction(t.Context(), declaredStringInput(text), "RegionCode", "jp-042", 1000)
	if err != nil || got.Value.Type != "String" || got.Value.String != "JP" {
		t.Fatalf("grouped padding value=%+v error=%v", got, err)
	}
}
