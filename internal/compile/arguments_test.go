package compile

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// BL01..BL14: docs/design/m1-byval-long-expectations.md, specified, not observed.
func byvalProject(t *testing.T, consumer, parameters string) ProjectResult {
	t.Helper()
	return withReferenceNames(t, []string{"VBA"}, ModuleInput{"Consumer", consumer, true}, ModuleInput{"Provider", "Option Explicit\nPublic Sub Work(" + parameters + ")\nEnd Sub\n", true})
}

func TestByValLongPositionalAssociations(t *testing.T) {
	for _, tc := range []struct {
		id, parameters, statements                string
		types, expressions, formals, declarations []string
	}{
		{"BL01-zero", "ByVal amount As Long", "Call Provider.Work(0)\n", []string{"Integer"}, []string{"0"}, []string{"amount"}, []string{""}},
		{"BL01-one", "ByVal amount As Long", "Call Provider.Work(1)\n", []string{"Integer"}, []string{"1"}, []string{"amount"}, []string{""}},
		{"BL01-max", "ByVal amount As Long", "Call Provider.Work(32767)\n", []string{"Integer"}, []string{"32767"}, []string{"amount"}, []string{""}},
		{"BL02-literals", "ByVal left As Long, ByVal right As Long", "Call pRoViDeR.wOrK(17, 29)\n", []string{"Integer", "Integer"}, []string{"17", "29"}, []string{"left", "right"}, []string{"", ""}},
		{"BL02-local", "ByVal left As Long, ByVal right As Long", "Dim value As Long\nCall Provider.Work(vAlUe, 2)\n", []string{"Long", "Integer"}, []string{"vAlUe", "2"}, []string{"left", "right"}, []string{"value", ""}},
		{"BL05-empty", "", "Call Provider.Work()\n", nil, nil, nil, nil},
		{"BL05-old", "", "Call Provider.Work\n", nil, nil, nil, nil},
	} {
		t.Run(tc.id, func(t *testing.T) {
			r := byvalProject(t, body(tc.statements), tc.parameters)
			c := r.Modules[0].Result
			if len(c.Calls) != 1 || len(c.Gaps) != 0 || len(c.Violations) != 0 || len(r.Modules[1].Result.Gaps) != 0 {
				t.Fatalf("expected checked call: %+v", r)
			}
			call := c.Calls[0]
			if !call.ArgumentsChecked || !call.argumentsAssociated || len(call.associations) != len(tc.types) || len(call.parameters) != len(tc.types) || len(call.Arguments) != len(tc.types) {
				t.Fatalf("target resolution substituted for argument checks: %+v", call)
			}
			for i, a := range call.Arguments {
				if a.SourceType != tc.types[i] || a.Expression.Text != tc.expressions[i] || a.Parameter.Text != tc.formals[i] || a.Declaration.Text != tc.declarations[i] {
					t.Fatalf("association %d: %+v", i, a)
				}
				if a.Expression.Span.Source() != r.Modules[0].Source || a.Parameter.Span.Source() != r.Modules[1].Source || a.Declaration.Text != "" && a.Declaration.Span.Source() != r.Modules[0].Source {
					t.Fatalf("association ownership %d: %+v", i, a)
				}
			}
		})
	}
}

func TestByValLongCountRequiresKnownAssociation(t *testing.T) {
	for _, tc := range []struct{ id, parameters, call string }{
		{"BL04-missing", "ByVal value As Long", "Call Provider.Work"},
		{"BL04-empty", "ByVal value As Long", "Call Provider.Work()"},
		{"BL04-second-missing", "ByVal left As Long, ByVal right As Long", "Call Provider.Work(1)"},
		{"BL04-extra", "ByVal value As Long", "Call Provider.Work(1, 2)"},
		{"BL04-extra-third", "ByVal left As Long, ByVal right As Long", "Call Provider.Work(1, 2, 3)"},
		{"BL04-no-parameters", "", "Call Provider.Work(1)"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			r := byvalProject(t, body(tc.call+"\n"), tc.parameters)
			c := r.Modules[0].Result
			if len(c.Calls) != 1 || c.Calls[0].ArgumentsChecked || len(c.Gaps) != 0 || !slices.Equal(codes(c), []diagnostic.Code{"compile.argument-count"}) {
				t.Fatalf("missing independently proved count violation: %+v", c)
			}
			v := c.Violations[0]
			start, end := v.Span.Bounds()
			if v.Span.Source() != r.Modules[0].Source || v.Previous.Source() != r.Modules[1].Source || v.Span.Source().Text()[start:end] != tc.call {
				t.Fatalf("count violation lost call/target positions: %+v", v)
			}
		})
	}
}

func TestByValLongUnsupportedSignatures(t *testing.T) {
	for _, parameters := range []string{
		// Required ByRef signatures moved to BR01..BR05; simple Optional to OL01..OL08.
		// Explicit trailing ParamArray moved to PA01..PA07; type-after-name bounds remain unsupported.
		"Optional ByRef value As Long", "Optional value As Long", "Optional ByVal value As Long = 1 + 2", "ParamArray values As Variant()",
		"ByVal value As String", "ByVal value As ExternalType", "ByVal value() As Long", "ByVal value As Long()", "ByVal value As New Long",
		"ByVal value As Long, Optional ByVal other As Long", "ByVal a As Long, ByVal b As Long, ByVal c As Long",
		"ByVal [value] As Long", "ByVal value%", "ByVal Next As Long", "ByVal value As Long _\n",
	} {
		t.Run("BL06-"+parameters, func(t *testing.T) {
			r := byvalProject(t, body("Call Provider.Work(1, 2, 3, 4)\n"), parameters)
			c := r.Modules[0].Result
			if len(c.Calls) != 0 || len(c.Violations) != 0 || len(c.Gaps) == 0 || len(r.Modules[1].Result.Gaps) == 0 {
				t.Fatalf("unknown signature became a wrong-count proof: %+v", r)
			}
		})
	}
}

func TestByValLongPendingArguments(t *testing.T) {
	for _, expression := range []string{
		",1", "1,", "1,,2", "ByVal 1", "1 + 2", "(1)", "Other.Value", "GetValue()", "Next", "[value]",
		"32768", "-1", "1&", "&H1", "1.0", "\"12\"", "\"text\"", "Nothing", "1 _\n",
	} {
		t.Run("BL07/08-"+expression, func(t *testing.T) {
			r := byvalProject(t, body("Call Provider.Work("+expression+")\n"), "ByVal value As Long")
			c := r.Modules[0].Result
			if len(c.Violations) != 0 || len(c.Gaps) == 0 {
				t.Fatalf("unsupported argument became type/count violation or success: %+v", c)
			}
			for _, call := range c.Calls {
				if call.ArgumentsChecked || len(call.Arguments) != 0 {
					t.Fatalf("resolved name implies argument success: %+v", call)
				}
			}
		})
	}
}

func TestByValLongParameterBindingsAndDuplicates(t *testing.T) {
	consumer := "Option Explicit\nSub Entry(ByVal incoming As Long)\nincoming = 17\nCall Provider.Work(INCOMING)\nEnd Sub\n"
	r := byvalProject(t, consumer, "ByVal value As Long")
	c := r.Modules[0].Result
	if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked || len(c.Assignments) != 1 || len(c.Gaps) != 0 || len(c.Violations) != 0 || c.Calls[0].Arguments[0].Declaration.Text != "incoming" {
		t.Fatalf("BL03 parameter is not a procedure Long: %+v", c)
	}
	single := checked(t, consumer)
	if len(single.Assignments) != 1 || len(single.Calls) != 0 || !slices.Contains(gapCodes(single), "compile.call-project-unverified") {
		t.Fatalf("BL14 single entry changed contract: %+v", single)
	}
	for _, statements := range []string{
		"Call Provider.Work(value)\n", "Call Provider.Work(value)\nDim value As Long\n",
		"Dim value As String\nCall Provider.Work(value)\n", "Dim value As Long\nDim VALUE As Long\nCall Provider.Work(value)\n",
		"Const other = 1\nDim value As Long\nCall Provider.Work(value)\n",
	} {
		t.Run("BL09-"+statements, func(t *testing.T) {
			r := byvalProject(t, body(statements), "ByVal value As Long")
			c := r.Modules[0].Result
			if len(c.Gaps) == 0 {
				t.Fatalf("unknown binding lost gap: %+v", c)
			}
			for _, call := range c.Calls {
				if call.ArgumentsChecked {
					t.Fatalf("unsupported argument binding: %+v", call)
				}
			}
			if slices.Contains(codes(c), "compile.argument-count") {
				t.Fatalf("name failure became count violation: %+v", c)
			}
		})
	}
	for _, text := range []string{
		"Option Explicit\nSub Entry(ByVal Provider As Long)\nCall Provider.Work(1)\nEnd Sub\n",
		"Option Explicit\nSub Entry(ByVal value As Long, ByVal VALUE As Long)\nCall Provider.Work(value)\nEnd Sub\n",
		"Option Explicit\nSub Entry(ByVal value As Long)\nDim VALUE As Long\nCall Provider.Work(value)\nEnd Sub\n",
		"Option Explicit\nSub Entry(ByVal value As Long)\nCall Provider.Work(value)\nDim VALUE As Long\nEnd Sub\n",
	} {
		t.Run("BL10/11-"+text, func(t *testing.T) {
			r := byvalProject(t, text, "ByVal value As Long")
			c := r.Modules[0].Result
			for _, call := range c.Calls {
				if call.ArgumentsChecked {
					t.Fatalf("shadowed/duplicate parameter accepted: %+v", c)
				}
			}
			if !strings.Contains(text, "ByVal Provider") && len(c.Violations) != 1 {
				t.Fatalf("duplicate lost: %+v", c)
			}
		})
	}
	r = byvalProject(t, body("Call Provider.Work(1, 2, 3)\n"), "ByVal value As Long, ByVal VALUE As Long")
	if len(r.Modules[0].Result.Violations) != 0 || len(r.Modules[0].Result.Calls) != 1 || r.Modules[0].Result.Calls[0].ArgumentsChecked || len(r.Modules[1].Result.Violations) != 1 {
		t.Fatalf("BL11 ambiguous signature yielded count proof: %+v", r)
	}
	for _, statements := range []string{"value = 1\nDim VALUE As Long\n", "Dim VALUE As Long\nvalue = 1\n"} {
		text := "Option Explicit\nSub Entry(ByVal value As Long)\n" + statements + "End Sub\n"
		c := checked(t, text)
		if len(c.Assignments) != 0 || len(c.Violations) != 1 || c.Violations[0].Span == c.Violations[0].Previous || !slices.Contains(gapCodes(c), "compile.ambiguous-local") {
			t.Fatalf("BL11 parameter/local ambiguity lost: %+v", c)
		}
	}
}

func TestByValLongIdentityAndLocations(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		consumer := strings.ReplaceAll("Option Explicit\n' 日本語 😀\nSub Entry(ByVal incoming As Long)\nCall Provider.Work(incoming, 31)\nEnd Sub\n", "\n", newline)
		provider := strings.ReplaceAll("Option Explicit\nPrivate Sub Work(ByVal first As Long, ByVal second As Long)\nEnd Sub\n", "\n", newline)
		modules := []ModuleInput{{"Consumer", consumer, true}, {"Provider", strings.Replace(provider, "Private", "Public", 1), true}}
		p, err := NewProjectWithReferenceNames("ExperimentProject", modules, nil)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			r, err := CheckProject(p)
			if err != nil {
				t.Fatal(err)
			}
			c := r.Modules[0].Result
			if len(c.Calls) != 1 || !c.Calls[0].ArgumentsChecked {
				t.Fatalf("BL13: %+v", c)
			}
			call := c.Calls[0]
			for _, atom := range []syntax.Atom{call.Qualifier, call.Member, call.Declaration, call.Arguments[0].Expression, call.Arguments[0].Declaration, call.Arguments[0].Parameter, call.Arguments[1].Expression, call.Arguments[1].Parameter} {
				start, end := atom.Span.Bounds()
				if atom.Span.Source().Text()[start:end] != atom.Text {
					t.Fatalf("BL13 wrong byte position: %+v", atom)
				}
			}
		}
		for _, names := range [][]string{nil, {"Provider"}} {
			unknown, err := NewProject("ExperimentProject", modules)
			if err != nil {
				t.Fatal(err)
			}
			if names != nil {
				unknown, err = NewProjectWithReferenceNames("ExperimentProject", modules, names)
				if err != nil {
					t.Fatal(err)
				}
			}
			r, err := CheckProject(unknown)
			if err != nil || len(r.Modules[0].Result.Calls) != 0 || len(r.Modules[0].Result.Violations) != 0 {
				t.Fatalf("BL12 reference knowledge: %+v %v", r, err)
			}
		}
		private := withReferenceNames(t, nil, modules[0], ModuleInput{"Provider", provider, true})
		if len(private.Modules[0].Result.Calls) != 0 || len(private.Modules[0].Result.Violations) != 0 {
			t.Fatal("BL12 private visibility regressed")
		}
	}
	for _, count := range []int{1, 2} {
		parameters := "ByVal first As Long"
		args := "7"
		if count == 2 {
			parameters += ", ByVal second As Long"
			args += ", 9"
		}
		text := fmt.Sprintf("Option Explicit\nSub Entry()\nCall Consumer.Work(%s)\nEnd Sub\nPrivate Sub Work(%s)\nEnd Sub\n", args, parameters)
		r := withReferenceNames(t, nil, ModuleInput{"Consumer", text, true})
		if len(r.Modules[0].Result.Calls) != 1 || !r.Modules[0].Result.Calls[0].ArgumentsChecked {
			t.Fatalf("same-module private parameter call: %+v", r)
		}
	}
}
