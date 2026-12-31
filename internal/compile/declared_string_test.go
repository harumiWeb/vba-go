package compile

import (
	"errors"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/intrinsic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

const declaredFormatter = `Public Function FormatName(ByVal name As String) As String
    Dim result As String
    result = "[" & Trim$(name) & "]"
    result = result & " - " & UCase$(name)
    FormatName = result
End Function
`

func declaredStringInput(text string) Input {
	return Input{ProjectName: "ExecutionExperiment", ModuleName: "ExecutionModule", Text: text, AttributesKnownEmpty: true}
}

func TestDeclaredStringFormatter(t *testing.T) {
	for _, prefix := range []string{"", "Option Explicit\n"} {
		for _, tc := range []struct{ input, want string }{
			{"", "[] - "}, {"   ", "[] -    "}, {"Alice", "[Alice] - ALICE"},
			{"  Ada Lovelace  ", "[Ada Lovelace] -   ADA LOVELACE  "}, {"aB-09", "[aB-09] - AB-09"},
		} {
			got, err := ExecuteFunction(t.Context(), declaredStringInput(prefix+declaredFormatter), "FormatName",
				[]ExecutionArgument{{Kind: ExecutionArgumentString, String: tc.input}}, 1000000, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "String" || got.Value.String != tc.want {
				t.Fatalf("prefix %q, input %q: value=%+v err=%v, want %q", prefix, tc.input, got, err, tc.want)
			}
		}
	}
}

func TestDeclaredStringProjectAndStaticProfile(t *testing.T) {
	input := declaredStringInput(declaredFormatter)
	p, err := NewProject(input.ProjectName, []ModuleInput{
		{Name: input.ModuleName, Text: input.Text, AttributesKnownEmpty: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Modules[0].Result.ir.coverage.complete() || result.ir.complete() {
		t.Fatalf("unexpected module/project coverage: %+v", result.Gaps)
	}
	codes := make(map[string]bool)
	for _, gap := range result.Gaps {
		codes[string(gap.Code)] = true
	}
	if !codes["compile.project-checks-unverified"] || !codes["compile.references-unverified"] {
		t.Fatalf("missing project-level uncertainty: %+v", result.Gaps)
	}
	profile, err := CheckLongFunctionFeaturesProfile(p)
	if err != nil || profile.Verdict() != "indeterminate" || profile.Complete() {
		t.Fatalf("profile verdict=%q err=%v", profile.Verdict(), err)
	}
}

func TestDeclaredStringComposed(t *testing.T) {
	const text = `Public Function RenderLabel(ByVal entryValue As String) As String
    Dim joiner As String
    Dim buffer As String
    Let buffer = ((" á "))
    joiner = entryValue
    buffer = "(" & Trim$((buffer & Trim$((" ")))) & "#" & UCase$(Trim$((" a ") & joiner & " b ")) & ")"
    Let RenderLabel = (buffer & buffer) & ("!")
End Function
`
	for _, prefix := range []string{"", "Option Explicit\n"} {
		got, err := ExecuteFunction(t.Context(), declaredStringInput(prefix+text), "RenderLabel",
			[]ExecutionArgument{{Kind: ExecutionArgumentString, String: "z"}}, 1000000, ExecutionCheckRuntime)
		if err != nil || got.Value.Type != "String" || got.Value.String != "(á#A Z B)(á#A Z B)!" {
			t.Fatalf("prefix=%q value=%+v err=%v", prefix, got, err)
		}
	}
}

func TestDeclaredStringPrivateHelperArgumentBoundary(t *testing.T) {
	const text = `Option Explicit
Public Function Entry(ByVal row As String) As String
    Entry = RenderPart("a")
End Function
Private Function RenderPart(ByVal part As String) As String
    RenderPart = part
End Function
`
	arg := []ExecutionArgument{{Kind: ExecutionArgumentString, String: "x"}}
	got, err := ExecuteFunction(t.Context(), declaredStringInput(text), "Entry", arg, 1000000, ExecutionCheckRuntime)
	if err != nil || got.Value.Type != "String" || got.Value.String != "a" {
		t.Fatalf("bare literal control: value=%+v err=%v", got, err)
	}
	for _, actual := range []string{`("a")`, `Trim$(("a"))`, `UCase$(row)`} {
		t.Run(actual, func(t *testing.T) {
			program := strings.Replace(text, `RenderPart("a")`, "RenderPart("+actual+")", 1)
			_, err := ExecuteFunction(t.Context(), declaredStringInput(program), "Entry", arg, 1000000, ExecutionCheckRuntime)
			var ee *ExecutionError
			if !errors.As(err, &ee) || ee.Code != ExecutionUnsupported {
				t.Fatalf("error=%v, want unsupported helper argument", err)
			}
		})
	}
}

func TestDeclaredStringClosureBoundaries(t *testing.T) {
	cases := []struct{ name, from, to string }{
		{"implicit read", "Trim$(name)", "Trim$(missing)"},
		{"implicit write", "    result = \"[\"", "    missing = \"[\""},
		{"duplicate", "    Dim result As String", "    Dim result As String\n    Dim RESULT As String"},
		{"formal collision", "    Dim result As String", "    Dim result As String\n    Dim Name As String"},
		{"result collision", "    Dim result As String", "    Dim result As String\n    Dim FormatName As String"},
		{"early shadow", "    Dim result As String", "    Dim result As String\n    Dim UCase As String"},
		{"trim shadow", "    Dim result As String", "    Dim result As String\n    Dim Trim As String"},
		{"late shadow", "    FormatName = result", "    Dim UCase As String\n    FormatName = result"},
		{"other procedure", "End Function", "End Function\nPrivate Function UCase(ByVal s As String) As String\nUCase = s\nEnd Function"},
		{"unknown scope", "    FormatName = result", "    Static count As Long\n    FormatName = result"},
		{"parameter write", "    FormatName = result", "    name = result\n    FormatName = result"},
		{"result read", "Trim$(name)", "Trim$(FormatName)"},
		{"other intrinsic", "Trim$(name)", "LTrim$(name)"},
		{"named", "UCase$(name)", "UCase$(Text:=name)"},
		{"omitted", "UCase$(name)", "UCase$(,)"},
		{"empty args", "UCase$(name)", "UCase$()"},
		{"multiple", "UCase$(name)", "UCase$(name, name)"},
		{"qualified", "UCase$(name)", "VBA.UCase$(name)"},
		{"base call", "UCase$(name)", "UCase(name)"},
		{"argument type", "UCase$(name)", "UCase$(1)"},
		{"unknown call", "UCase$(name)", "Mystery$(name)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(declaredFormatter, tc.from, tc.to, 1)
			if text == declaredFormatter {
				t.Fatal("test edit did not match")
			}
			input := declaredStringInput(text)
			r, err := Check(input)
			if err != nil {
				t.Fatal(err)
			}
			hasImplicit := false
			for _, gap := range r.Gaps {
				hasImplicit = hasImplicit || gap.Code == "compile.implicit-mode"
			}
			if !hasImplicit || r.ir.coverage.complete() {
				t.Fatalf("scope unexpectedly closed: %+v", r.Gaps)
			}
			_, err = ExecuteFunction(t.Context(), input, "FormatName", []ExecutionArgument{{Kind: ExecutionArgumentString, String: "x"}}, 1000000, ExecutionCheckRuntime)
			var ee *ExecutionError
			want := ExecutionUnsupported
			if tc.name == "duplicate" || tc.name == "formal collision" {
				want = ExecutionInvalidInput
			}
			if !errors.As(err, &ee) || ee.Code != want {
				t.Fatalf("error=%v, want %s", err, want)
			}
		})
	}
	t.Run("attributes unknown", func(t *testing.T) {
		input := declaredStringInput(declaredFormatter)
		input.AttributesKnownEmpty = false
		r, err := Check(input)
		if err != nil || r.declaredString != nil || r.ir.coverage.complete() {
			t.Fatalf("unknown attributes gained closure: %v", err)
		}
	})
}

func TestDeclaredStringCyclicBoundRejectedBeforeCallWalk(t *testing.T) {
	r, err := checkRuntime(declaredStringInput(declaredFormatter))
	if err != nil || !r.ir.coverage.complete() {
		t.Fatalf("cannot check formatter: %v, gaps=%+v", err, r.Gaps)
	}
	op := &r.ir.procedures[0].operations[0]
	value := &op.assignment.value
	value.group = value
	_, _, err = prepareCallableModule(r.ir, "FormatName")
	var failure *ExecutionError
	if !errors.As(err, &failure) || failure.Code != ExecutionUnsupported || failure.Span != op.span {
		t.Fatalf("prepare returned %v, want unsupported at first assignment", err)
	}
}

func TestDeclaredStringIndependentBoundOperations(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*boundModule, *boundProcedure)
	}{
		{"wrong destination role", func(_ *boundModule, p *boundProcedure) { p.operations[0].assignment.target.id = p.parameters[0] }},
		{"lost original source", func(m *boundModule, _ *boundProcedure) { m.original = nil }},
		{"wrong owner", func(m *boundModule, p *boundProcedure) {
			symbol := m.symbols[p.parameters[0]]
			symbol.owner = boundID{}
			m.symbols[p.parameters[0]] = symbol
		}},
		{"wrong checked declaration", func(_ *boundModule, p *boundProcedure) {
			p.operations[1].assignment.association.expression.right.arguments[0].declaration = syntax.Atom{}
		}},
		{"wrong bound declaration", func(_ *boundModule, p *boundProcedure) {
			p.operations[1].assignment.value.binary.right.arguments[0].declaration = p.result
		}},
		{"wrong checked argument type", func(_ *boundModule, p *boundProcedure) {
			p.operations[1].assignment.association.expression.right.arguments[0].typ = "Long"
		}},
		{"swapped children", func(_ *boundModule, p *boundProcedure) {
			b := p.operations[1].assignment.value.binary
			b.left, b.right = b.right, b.left
		}},
		{"missing conversion", func(_ *boundModule, p *boundProcedure) {
			p.operations[1].assignment.value.binary.rightConversion = letConversion{}
		}},
		{"stale span snapshot", func(_ *boundModule, p *boundProcedure) {
			v := &p.operations[1].assignment.value.binary.right
			old := v.site.Span
			foreign, _ := source.NewSnapshot(old.Source().Text())
			start, end := old.Bounds()
			v.site.Span, _ = foreign.Span(start, end)
		}},
		{"altered intrinsic", func(_ *boundModule, p *boundProcedure) {
			p.operations[1].assignment.value.binary.right.intrinsic = intrinsic.TrimString
		}},
		{"operation reordered", func(_ *boundModule, p *boundProcedure) {
			p.operations[0], p.operations[1] = p.operations[1], p.operations[0]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := checkRuntime(declaredStringInput(declaredFormatter))
			if err != nil || !r.ir.coverage.complete() {
				t.Fatalf("cannot check test source: %v %+v", err, r.Gaps)
			}
			if _, _, err = prepareCallableModule(r.ir, "FormatName"); err != nil {
				t.Fatalf("cannot prepare unmodified source: %v", err)
			}
			tc.edit(r.ir, &r.ir.procedures[0])
			if _, _, err = prepareCallableModule(r.ir, "FormatName"); err == nil {
				t.Fatal("changed evidence reached lowering")
			}
		})
	}
}
