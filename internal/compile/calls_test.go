package compile

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestNestedCallBindingsSurviveAppending(t *testing.T) {
	fixture, err := os.ReadFile("testdata/issue-41-nested-call.bas")
	if err != nil {
		t.Fatal(err)
	}
	base := string(fixture)
	for preceding := range 8 {
		text := strings.Replace(base, "    Main = More(Calc(n))", strings.Repeat("    Main = Calc(n)\n", preceding)+"    Main = More(Calc(n))", 1)
		t.Run("preceding_"+strconv.Itoa(preceding), func(t *testing.T) {
			input := Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true}
			checked, err := Check(input)
			if err != nil {
				t.Fatal(err)
			}
			var outer, inner *Call
			var innerIndex int
			for i := range checked.Calls {
				switch checked.Calls[i].Member.Text {
				case "More":
					outer = &checked.Calls[i]
				case "Calc":
					if start, _ := checked.Calls[i].Span.Bounds(); start > strings.LastIndex(text, "Main = More") {
						inner = &checked.Calls[i]
						innerIndex = i
					}
				}
			}
			if len(checked.Calls) != preceding+2 || outer == nil || inner == nil || !outer.ArgumentsChecked || !inner.ArgumentsChecked {
				t.Fatalf("nested calls not both checked: %+v", checked.Calls)
			}
			if innerIndex <= slices.IndexFunc(checked.Calls, func(call Call) bool { return call.Member.Text == "More" }) ||
				len(outer.Arguments) != 1 || len(inner.Arguments) != 1 ||
				outer.Arguments[0].Expression.Text != "Calc(n)" || outer.Arguments[0].Parameter.Text != "n" || outer.Arguments[0].SourceType != "Long" ||
				outer.Arguments[0].expression == nil || outer.Arguments[0].expression.call == nil || outer.Arguments[0].expression.call.Member.Text != "Calc" ||
				inner.Arguments[0].Expression.Text != "n" || inner.Arguments[0].Parameter.Text != "n" || inner.Arguments[0].Declaration.Text != "n" || inner.Arguments[0].SourceType != "Long" {
				t.Fatalf("nested argument associations were not retained: outer=%+v inner=%+v", outer, inner)
			}
			for _, site := range []struct {
				span source.Span
				text string
			}{
				{outer.Span, "More(Calc(n))"},
				{outer.Member.Span, "More"},
				{outer.Declaration.Span, "More"},
				{outer.Arguments[0].Expression.Span, "Calc(n)"},
				{outer.Arguments[0].Parameter.Span, "n"},
				{inner.Span, "Calc(n)"},
				{inner.Member.Span, "Calc"},
				{inner.Declaration.Span, "Calc"},
				{inner.Arguments[0].Expression.Span, "n"},
				{inner.Arguments[0].Parameter.Span, "n"},
				{inner.Arguments[0].Declaration.Span, "n"},
			} {
				start, end := site.span.Bounds()
				if site.span.Source() != checked.ir.source || checked.ir.source.Text()[start:end] != site.text {
					t.Fatalf("source span lost for %q: %v", site.text, site.span)
				}
			}
			result, err := ExecuteFunction(t.Context(), input, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 7}}, 100000, ExecutionCheckRuntime)
			if err != nil || result.Value.Type != "Long" || result.Value.Long != 16 {
				t.Fatalf("typed nested call result = %+v, %v; want Long 16", result, err)
			}
		})
	}

	for _, tc := range []struct {
		name, expression string
		want             int32
	}{
		{"reverse-order", "Calc(More(n))", 15},
		{"repeated-helper", "More(Calc(Calc(n)))", 18},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(base, "More(Calc(n))", tc.expression, 1)
			result, err := ExecuteFunction(t.Context(), Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true}, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 7}}, 100000, ExecutionCheckRuntime)
			if err != nil || result.Value.Type != "Long" || result.Value.Long != tc.want {
				t.Fatalf("typed result = %+v, %v; want Long %d", result, err, tc.want)
			}
		})
	}

	control := strings.Replace(base, "    Main = More(Calc(n))", "    Dim intermediate As Long\n    intermediate = Calc(n)\n    Main = More(intermediate)", 1)
	controlResult, err := ExecuteFunction(t.Context(), Input{ProjectName: "P", ModuleName: "M", Text: control, AttributesKnownEmpty: true}, "Main", []ExecutionArgument{{Kind: ExecutionArgumentLong, Long: 7}}, 100000, ExecutionCheckRuntime)
	if err != nil || controlResult.Value.Type != "Long" || controlResult.Value.Long != 16 {
		t.Fatalf("two-statement control = %+v, %v; want Long 16", controlResult, err)
	}

	invalid := strings.Replace(base, "More(Calc(n))", "More(Calc(n, 1))", 1)
	checked, err := Check(Input{ProjectName: "P", ModuleName: "M", Text: invalid, AttributesKnownEmpty: true})
	if err != nil || len(checked.Violations) != 1 || checked.Violations[0].Code != "compile.argument-count" {
		t.Fatalf("invalid inner arity diagnostics = %+v, %v; want one argument-count violation", checked.Violations, err)
	}
	if len(checked.Calls) != 2 || checked.Calls[0].Member.Text != "More" || checked.Calls[1].Member.Text != "Calc" ||
		checked.Calls[0].ArgumentsChecked || checked.Calls[1].ArgumentsChecked {
		t.Fatalf("invalid inner call lost a call record or became checked: %+v", checked.Calls)
	}
	violation := checked.Violations[0]
	start, end := violation.Span.Bounds()
	if checked.ir.source.Text()[start:end] != "Calc(n, 1)" {
		t.Fatalf("inner diagnostic span = %q; want Calc(n, 1)", checked.ir.source.Text()[start:end])
	}
	previousStart, previousEnd := violation.Previous.Bounds()
	if checked.ir.source.Text()[previousStart:previousEnd] != "Calc" {
		t.Fatal("inner diagnostic lost the Calc declaration span")
	}
}

func TestDuplicateByRefNestedArrayArgumentsDoNotAddUnsupportedGap(t *testing.T) {
	base := `Option Explicit
Public Sub Main()
    Dim a(0 To 1) As Long
    CALL_PLACEHOLDER
End Sub
Private Sub Touch(ByRef value As Long)
End Sub
Private Function Index() As Long
    Index = 0
End Function
`
	text := strings.Replace(base, "    CALL_PLACEHOLDER", "    Call Touch(value:=a(Index()), value:=a(Index()))", 1)
	checked, err := Check(Input{ProjectName: "P", ModuleName: "M", Text: text, AttributesKnownEmpty: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(codes(checked), []diagnostic.Code{"compile.argument-duplicate"}) || len(checked.Gaps) != 0 {
		t.Fatalf("duplicate argument diagnostics = violations:%v gaps:%+v; want only compile.argument-duplicate", codes(checked), checked.Gaps)
	}
	violation := checked.Violations[0]
	start, end := violation.Span.Bounds()
	if checked.ir.source.Text()[start:end] != "value" {
		t.Fatalf("duplicate argument span = %q; want second value label", checked.ir.source.Text()[start:end])
	}
	previousStart, previousEnd := violation.Previous.Bounds()
	if checked.ir.source.Text()[previousStart:previousEnd] != "value" || violation.Previous == violation.Span {
		t.Fatalf("duplicate argument previous span = %q; want first value label", checked.ir.source.Text()[previousStart:previousEnd])
	}

	for _, tc := range []struct{ name, actual string }{
		{"named", "value:=a(Index())"},
		{"positional", "a(Index())"},
	} {
		t.Run(tc.name+"_supported_association_stays_unverified", func(t *testing.T) {
			callText := "Call Touch(" + tc.actual + ")"
			caseText := strings.Replace(base, "CALL_PLACEHOLDER", callText, 1)
			result, err := Check(Input{ProjectName: "P", ModuleName: "M", Text: caseText, AttributesKnownEmpty: true})
			if err != nil {
				t.Fatal(err)
			}
			touchIndex := slices.IndexFunc(result.Calls, func(call Call) bool { return call.Member.Text == "Touch" })
			if touchIndex < 0 {
				t.Fatalf("Touch call was not bound: %+v", result.Calls)
			}
			touch := result.Calls[touchIndex]
			if !touch.argumentsAssociated || touch.byrefStaticComplete || len(touch.associations) != 1 || touch.associations[0].parameter.Name.Text != "value" ||
				!slices.Contains(gapCodes(result), "compile.call-arguments-unverified") || len(result.Gaps) != 1 {
				t.Fatalf("supported ByRef actual lost its existing incomplete boundary: call=%+v gaps=%+v", touch, result.Gaps)
			}
			start, end := touch.Span.Bounds()
			if touch.Span.Source() != result.ir.source || touch.Span.Source().Text()[start:end] != callText {
				t.Fatalf("outer Call span = %q; want %q", touch.Span.Source().Text()[start:end], callText)
			}
			indexCount := 0
			for _, child := range result.Calls {
				if child.Member.Text != "Index" {
					continue
				}
				indexCount++
				childStart, childEnd := child.Span.Bounds()
				if child.Span.Source() != result.ir.source || child.Span.Source().Text()[childStart:childEnd] != "Index()" {
					t.Fatalf("nested Index call lost its source span: %+v", child)
				}
			}
			if indexCount != 1 || slices.IndexFunc(result.Calls, func(call Call) bool { return call.Member.Text == "Index" }) <= touchIndex {
				t.Fatalf("nested Index call order = %+v", result.Calls)
			}
		})
	}
}

// QC01..QC16 expectations are specified independently in
// docs/design/m1-qualified-call-expectations.md. No Microsoft VBA observation.
func withReferenceNames(t *testing.T, names []string, modules ...ModuleInput) ProjectResult {
	t.Helper()
	p, err := NewProjectWithReferenceNames("ExperimentProject", modules, names)
	if err != nil {
		t.Fatal(err)
	}
	r, err := CheckProject(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Gaps) != 2 || r.Gaps[0].Code != "compile.project-checks-unverified" || r.Gaps[1].Code != "compile.references-unverified" {
		t.Fatalf("name completeness became whole-project/member completeness: %+v", r.Gaps)
	}
	return r
}

func TestQualifiedCallsVisibilityAndOrder(t *testing.T) {
	for _, visibility := range []string{"", "Public ", "Private "} {
		for _, reverse := range []bool{false, true} {
			consumer := ModuleInput{"Consumer", body("Call pRoViDeR.wOrK\n"), true}
			provider := ModuleInput{"Provider", "Option Explicit\n" + visibility + "Sub Work()\nEnd Sub\n", true}
			modules := []ModuleInput{consumer, provider}
			caller, target := 0, 1
			if reverse {
				slices.Reverse(modules)
				caller, target = 1, 0
			}
			t.Run(visibility+modules[0].Name, func(t *testing.T) {
				r := withReferenceNames(t, []string{"VBA"}, modules...)
				c := r.Modules[caller].Result
				if len(c.Violations) != 0 || len(r.Violations) != 0 {
					t.Fatalf("cross-module call inferred invalidity: %+v", r)
				}
				if visibility == "Private " {
					if len(c.Calls) != 0 || !slices.Contains(gapCodes(c), "compile.call-lookup-unverified") {
						t.Fatalf("private access must stay pending: %+v", c)
					}
				} else if len(c.Calls) != 1 || len(c.Gaps) != 0 || c.Calls[0].Declaration.Span.Source() != r.Modules[target].Source {
					t.Fatalf("missing public target: %+v", c)
				}
			})
		}
	}
	for _, before := range []bool{false, true} {
		entry := "Sub Entry()\nCall Consumer.Work\nEnd Sub\n"
		private := "Private Sub Work()\nEnd Sub\n"
		text := entry + private
		if before {
			text = private + entry
		}
		r := withReferenceNames(t, nil, ModuleInput{"Consumer", "Option Explicit\n" + text, true}, ModuleInput{"Other", body(""), true})
		if len(r.Modules[0].Result.Calls) != 1 || len(r.Modules[0].Result.Gaps) != 0 {
			t.Fatalf("same-module Private access or forward declaration lost: %+v", r.Modules[0].Result)
		}
	}
	// Empty parentheses on a declaration may also be omitted (5.3.1).
	r := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Call Provider.Work\n"), true}, ModuleInput{"Provider", "Option Explicit\nSub Work\nEnd Sub\n", true})
	if len(r.Modules[0].Result.Calls) != 1 {
		t.Fatal("omitted empty procedure parameters lost a known signature")
	}
}

func TestQualifiedCallsReferenceNameKnowledge(t *testing.T) {
	modules := []ModuleInput{{"Consumer", body("Call Provider.Work\n"), true}, {"Provider", "Option Explicit\nSub Work()\nEnd Sub\n", true}}
	unknown := projectChecked(t, modules...)
	if len(unknown.Modules[0].Result.Calls) != 0 || len(unknown.Modules[0].Result.Violations) != 0 || len(unknown.Modules[0].Result.Gaps) == 0 {
		t.Fatalf("missing reference names became empty: %+v", unknown)
	}
	for _, names := range [][]string{nil, {}, {"VBA"}, {"VBA", "Library"}} {
		r := withReferenceNames(t, names, modules...)
		if len(r.Modules[0].Result.Calls) != 1 {
			t.Fatalf("explicit complete names %v: %+v", names, r.Modules[0].Result)
		}
	}
	for _, names := range [][]string{{"pRoViDeR"}, {"VBA", "vba"}, {"日本語"}, {"Library%"}, {"[Library]"}, {"Next"}, {""}, {"ExperimentProject"}} {
		r := withReferenceNames(t, names, modules...)
		if len(r.Modules[0].Result.Calls) != 0 || len(r.Modules[0].Result.Violations) != 0 || len(r.Modules[0].Result.Gaps) == 0 {
			t.Fatalf("uncertain/conflicting reference names %v selected a module: %+v", names, r)
		}
	}
	// The names are copied; subsequent caller mutation cannot alter this snapshot.
	names := []string{"VBA"}
	p, err := NewProjectWithReferenceNames("ExperimentProject", modules, names)
	if err != nil {
		t.Fatal(err)
	}
	names[0] = "Provider"
	r, err := CheckProject(p)
	if err != nil || len(r.Modules[0].Result.Calls) != 1 {
		t.Fatalf("reference name ownership: %+v %v", r, err)
	}
	// The single-module entry has no reference-name completeness assertion.
	single := checked(t, body("Call Provider.Work\n"))
	if len(single.Calls) != 0 || !slices.Contains(gapCodes(single), "compile.call-project-unverified") {
		t.Fatalf("single entry guessed a project target: %+v", single)
	}
}

func TestQualifiedCallsNamespaceAndCoverage(t *testing.T) {
	provider := ModuleInput{"Provider", "Option Explicit\nSub Work()\nEnd Sub\n", true}
	for _, tc := range []struct {
		name, consumer string
		provider       ModuleInput
		calls          int
	}{
		{"preceding-local", body("Dim Provider As Long\nCall Provider.Work\n"), provider, 0},
		{"later-local", body("Call Provider.Work\nDim Provider As Long\n"), provider, 1},
		{"other-procedure-local", body("Call Provider.Work\n") + "Sub Other()\nDim Provider As Long\nEnd Sub\n", provider, 1},
		{"module-sub-shadow-after", body("Call Provider.Work\n") + "Sub Provider()\nEnd Sub\n", provider, 0},
		{"module-sub-shadow-before", "Option Explicit\nSub Provider()\nEnd Sub\nSub Entry()\nCall Provider.Work\nEnd Sub\n", provider, 0},
		{"unknown-local", body("Const x = 1\nCall Provider.Work\n"), provider, 0},
		{"parameter-shadow", "Option Explicit\nSub Entry(Provider As Object)\nCall Provider.Work\nEnd Sub\n", provider, 0},
		{"unknown-module-member", "Option Explicit\nPublic Provider As Long\nSub Entry()\nCall Provider.Work\nEnd Sub\n", provider, 0},
		{"target-unknown-member", body("Call Provider.Work\n"), ModuleInput{"Provider", provider.Text + "Public value As Long\n", true}, 0},
		{"target-unknown-body", body("Call Provider.Work\n"), ModuleInput{"Provider", "Option Explicit\nSub Work()\nConst value = 1\nEnd Sub\n", true}, 1},
		{"target-unknown-attributes", body("Call Provider.Work\n"), ModuleInput{"Provider", provider.Text, false}, 0},
		{"target-recovery", body("Call Provider.Work\n"), ModuleInput{"Provider", "Option Explicit\nSub Work()\nx =\nEnd Sub\n", true}, 0},
		{"target-optional-parameters", body("Call Provider.Work\n"), ModuleInput{"Provider", "Option Explicit\nSub Work(Optional value As Long)\nEnd Sub\n", true}, 0},
		{"target-static", body("Call Provider.Work\n"), ModuleInput{"Provider", "Option Explicit\nStatic Sub Work()\nEnd Sub\n", true}, 0},
		{"target-continued-comment", body("Call Provider.Work\n"), ModuleInput{"Provider", "Option Explicit\n' continued _\nSub Work()\nEnd Sub\n", true}, 0},
		{"missing-target", body("Call Unknown.Work\n"), provider, 0},
		{"missing-member", body("Call Provider.Unknown\n"), provider, 0},
		{"implicit-mode", "Sub Entry()\nCall Provider.Work\nEnd Sub\n", provider, 0},
		{"unqualified", body("Call Work\n"), provider, 0},
		{"bare-call", body("Provider.Work\n"), provider, 0},
		{"bare-reserved", body("Call Next.Work\n"), ModuleInput{"Next", provider.Text, true}, 0},
		{"bare-reserved-member", body("Call Provider.Next\n"), ModuleInput{"Provider", "Option Explicit\nSub Next()\nEnd Sub\n", true}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := withReferenceNames(t, []string{"VBA"}, ModuleInput{"Consumer", tc.consumer, true}, tc.provider)
			c := r.Modules[0].Result
			if len(c.Calls) != tc.calls || len(c.Violations) != 0 || len(r.Violations) != 0 || tc.calls == 0 && len(c.Gaps) == 0 {
				t.Fatalf("calls=%d want=%d; %+v", len(c.Calls), tc.calls, r)
			}
			if tc.name == "target-unknown-body" && len(r.Modules[1].Result.Gaps) == 0 {
				t.Fatal("target body gap was lost")
			}
		})
	}
	r := withReferenceNames(t, nil, ModuleInput{"Consumer", body("Call Provider.Work\n"), false}, provider)
	if len(r.Modules[0].Result.Calls) != 0 || len(r.Modules[0].Result.Gaps) == 0 {
		t.Fatal("unknown caller attributes were guessed empty")
	}
}

func TestQualifiedCallsDuplicateCandidates(t *testing.T) {
	consumer := ModuleInput{"Consumer", body("Call Provider.Work\n"), true}
	provider := ModuleInput{"Provider", "Option Explicit\nSub Work()\nEnd Sub\n", true}
	r := withReferenceNames(t, nil, consumer, provider, ModuleInput{"Another", provider.Text, true})
	if len(r.Modules[0].Result.Calls) != 1 || len(r.Violations) != 0 {
		t.Fatal("same-named member in another module affected qualified selection")
	}
	r = withReferenceNames(t, nil, consumer, provider, ModuleInput{"pRoViDeR", provider.Text, true})
	if len(r.Modules[0].Result.Calls) != 0 || len(r.Violations) != 1 || r.Violations[0].Code != "compile.duplicate-module" {
		t.Fatalf("duplicate module chosen arbitrarily: %+v", r)
	}
	provider.Text += "Public Sub wOrK()\nEnd Sub\n"
	r = withReferenceNames(t, nil, consumer, provider)
	if len(r.Modules[0].Result.Calls) != 0 || !slices.Equal(codes(r.Modules[1].Result), []diagnostic.Code{"compile.duplicate-sub"}) {
		t.Fatalf("duplicate Sub chosen arbitrarily: %+v", r)
	}
	v := r.Modules[1].Result.Violations[0]
	if v.Span.Source() != r.Modules[1].Source || v.Previous.Source() != r.Modules[1].Source || v.Span == v.Previous {
		t.Fatal("duplicate declaration positions were merged")
	}
}

func TestQualifiedCallsIndependentModuleAndIdentityGaps(t *testing.T) {
	consumer := ModuleInput{"Consumer", body("Call Provider.Work\n"), true}
	provider := ModuleInput{"Provider", "Option Explicit\nSub Work()\nEnd Sub\n", true}
	// A third module's unknown body/declarations cannot change a known module
	// prefix in a higher tier, nor add members to a different standard module.
	r := withReferenceNames(t, []string{"VBA"}, consumer, provider, ModuleInput{"Unverified", "Option Explicit\nPublic value As MissingType\n", false})
	if len(r.Modules[0].Result.Calls) != 1 || len(r.Modules[2].Result.Gaps) == 0 {
		t.Fatalf("unrelated incomplete module erased local binding evidence: %+v", r)
	}
	for _, modules := range [][]ModuleInput{
		{consumer, provider, {"日本語", body(""), true}},
		{consumer, provider, {"ExperimentProject", body(""), true}},
		{consumer, provider, {"Library", body(""), true}},
		{consumer, provider, {"Other", body(""), true}, {"oThEr", body(""), true}},
	} {
		r := withReferenceNames(t, []string{"Library"}, modules...)
		if len(r.Modules[0].Result.Calls) != 0 || len(r.Modules[0].Result.Gaps) == 0 {
			t.Fatalf("incomplete/conflicting project identities were ignored: %+v", r)
		}
	}
}

func TestQualifiedCallsPositionsAndRepeatedChecks(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Option Explicit\n' 日本語😀\nSub Entry()\nCall Provider.Work\nCall Provider.Work\nEnd Sub\n", "\n", nl)
		targetText := strings.ReplaceAll("Option Explicit\n' 日本語😀\nPublic Sub Work()\nEnd Sub\n", "\n", nl)
		p, err := NewProjectWithReferenceNames("ExperimentProject", []ModuleInput{{"Consumer", text, true}, {"Provider", targetText, true}}, []string{"VBA"})
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			r, err := CheckProject(p)
			if err != nil || len(r.Modules[0].Result.Calls) != 2 || len(r.Modules[0].Result.Gaps) != 0 {
				t.Fatalf("multiple calls/recheck: %+v %v", r, err)
			}
			for i, call := range r.Modules[0].Result.Calls {
				start := strings.Index(text, "Call Provider.Work") + i*(len("Call Provider.Work")+len(nl))
				for _, site := range []struct {
					span     source.Span
					snapshot source.Snapshot
					start    int
					text     string
				}{
					{call.Span, p.modules[0].source, start, "Call Provider.Work"},
					{call.Qualifier.Span, p.modules[0].source, start + 5, "Provider"},
					{call.Member.Span, p.modules[0].source, start + 14, "Work"},
					{call.Declaration.Span, p.modules[1].source, strings.Index(targetText, "Work"), "Work"},
				} {
					s, e := site.span.Bounds()
					if site.span.Source() != site.snapshot || s != site.start || e != s+len(site.text) || site.snapshot.Text()[s:e] != site.text {
						t.Fatalf("binding source mapping mismatch: %+v", site)
					}
				}
			}
			r.Modules[0].Result.Calls[0].Declaration.Text = "mutated"
		}
	}
}
