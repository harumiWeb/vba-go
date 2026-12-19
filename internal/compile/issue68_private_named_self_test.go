package compile

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const (
	issue68SelfSignature = "Private Function Encode3(ByVal first As Long, ByVal second As Long, ByVal third As Long) As Long"
	issue68FullNamedCall = "Encode3(second:=y, third:=x, first:=x)"
	issue68EncodeBody    = "first * 100 + second * 10 + third"
)

func issue68SelfInput(caller, locals, helper string) Input {
	text := "Option Explicit\nPublic Function Main(ByVal x As Long, ByVal y As Long) As Long\n" +
		"    Main = " + caller + "\nEnd Function\n" + issue68SelfSignature + "\n" +
		locals + "    Encode3 = " + helper + "\nEnd Function\n"
	return Input{ProjectName: "Issue68", ModuleName: "NamedCalls", Text: text, AttributesKnownEmpty: true}
}

func TestIssue68PrivateNamedShortCall(t *testing.T) {
	const shortOther = "Encode3(first:=x, second:=y)"
	const shortSelf = "Encode3(first:=first, second:=second)"
	const mixedSelf = "Encode3(held, second:=second)"
	const positionalSelf = "Encode3(first, second)"
	const arraySelf = "Encode3(values, second:=second)"
	for _, tc := range []struct {
		name, caller, locals, helper, site string
		missingRequired                    bool
	}{
		{"other-procedure", shortOther, "", issue68EncodeBody, shortOther, true},
		{"self", issue68FullNamedCall, "", shortSelf, shortSelf, true},
		{"mixed-self", issue68FullNamedCall, "    Dim held As Long\n", mixedSelf, mixedSelf, true},
		{"positional-self", issue68FullNamedCall, "", positionalSelf, positionalSelf, false},
		{"array-prefix-self", issue68FullNamedCall, "    Dim values(0 To 1) As Long\n", arraySelf, arraySelf, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := issue68SelfInput(tc.caller, tc.locals, tc.helper)
			for _, mode := range []struct {
				name      string
				check     func(Input) (Result, error)
				execution ExecutionCheckMode
			}{
				{"basic", Check, ExecutionCheckBasic},
				{"runtime", checkRuntime, ExecutionCheckRuntime},
			} {
				t.Run(mode.name, func(t *testing.T) {
					r, err := mode.check(in)
					if err != nil || r.ir == nil || r.ir.coverage.complete() {
						t.Fatalf("expected incomplete coverage: result=%+v err=%v", r, err)
					}
					mod, err := parseSource(r.ir.source)
					if err != nil || len(mod.Recovery) != 0 {
						t.Fatalf("expected source without recovery: err=%v recovery=%+v", err, mod.Recovery)
					}
					start := strings.Index(in.Text, tc.site)
					site, err := mod.Source.Span(start, start+len(tc.site))
					if err != nil {
						t.Fatal(err)
					}
					var raw *syntax.Item
					for _, proc := range mod.Items {
						for _, stmt := range proc.Body {
							if stmt.Expression != nil && stmt.Expression.Span == site {
								raw = stmt.Expression
							}
						}
					}
					if raw == nil || raw.Kind != syntax.SimpleValueCall || !raw.ArgumentsKnown || len(raw.Arguments) != 2 {
						t.Fatalf("expected a known two-argument simple call at %q: %+v", tc.site, raw)
					}
					var fact *Call
					for i := range r.Calls {
						if r.Calls[i].Span == site {
							fact = &r.Calls[i]
							break
						}
					}
					lookupGap := slices.ContainsFunc(r.Gaps, func(g diagnostic.Diagnostic) bool {
						return g.Code == "compile.call-lookup-unverified" && g.Span == site
					})
					class, code := vm.ErrorClassUnsupported, ExecutionUnsupported
					if tc.missingRequired {
						nameStart := strings.Index(in.Text, issue68SelfSignature) + len("Private Function ")
						if len(r.Violations) != 1 || r.Violations[0].Code != "compile.argument-count" ||
							r.Violations[0].Span != site ||
							!issue68SpanMatches(r.Violations[0].Previous, mod.Source, nameStart, nameStart+len("Encode3")) ||
							lookupGap || fact == nil || fact.argumentsAssociated || fact.ArgumentsChecked {
							t.Fatalf("expected missing required argument with both sites: calls=%+v violations=%+v gaps=%+v", r.Calls, r.Violations, r.Gaps)
						}
						class, code = vm.ErrorClassInvalidInput, ExecutionInvalidInput
					} else if !lookupGap || fact != nil || len(r.Violations) != 0 {
						t.Fatalf("expected unresolved self-name call: calls=%+v violations=%+v gaps=%+v", r.Calls, r.Violations, r.Gaps)
					}
					got, err := ExecuteFunction(t.Context(), in, "Main", []ExecutionArgument{
						{Kind: ExecutionArgumentLong, Long: 1}, {Kind: ExecutionArgumentLong, Long: 2},
					}, 100000, mode.execution)
					issue68RequireError(t, got, err, class, code)
				})
			}
		})
	}
}

func TestIssue68PrivateNamedCallExecutionLimits(t *testing.T) {
	in := issue68SelfInput(issue68FullNamedCall, "", issue68EncodeBody)
	args := []ExecutionArgument{
		{Kind: ExecutionArgumentLong, Long: 1}, {Kind: ExecutionArgumentLong, Long: 2},
	}
	issue68RequireLong(t, in, 1, 2, 121)
	t.Run("pre-cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		got, err := ExecuteFunction(ctx, in, "Main", args, 100000, ExecutionCheckRuntime)
		failure := issue68RequireError(t, got, err, vm.ErrorClassCancellation, ExecutionCancelled)
		if !errors.Is(failure.Err, context.Canceled) {
			t.Fatalf("expected the original cancellation cause: %v", failure)
		}
	})
	t.Run("actual-load-budget", func(t *testing.T) {
		// The assignment and call consume one tick each. The next tick
		// belongs to the actual mapped to the first formal.
		got, err := ExecuteFunction(t.Context(), in, "Main", args, 2, ExecutionCheckRuntime)
		failure := issue68RequireError(t, got, err, vm.ErrorClassResourceLimit, ExecutionBudget)
		const label = "first:="
		start := strings.Index(in.Text, label+"x") + len(label)
		issue68RequireExecutionSite(t, failure.Span, in.Text, start, start+len("x"))
	})
	t.Run("complete-named-self-depth", func(t *testing.T) {
		const self = "Encode3(second:=second, third:=third, first:=first)"
		recursive := issue68SelfInput(issue68FullNamedCall, "", self)
		got, err := issue68Execute(t, recursive, 1, 2)
		failure := issue68RequireError(t, got, err, vm.ErrorClassResourceLimit, ExecutionCallDepthLimit)
		start := strings.Index(recursive.Text, self)
		issue68RequireExecutionSite(t, failure.Span, recursive.Text, start, start+len(self))
	})
}

func issue68RequireExecutionSite(t *testing.T, span source.Span, text string, start, end int) {
	t.Helper()
	gotStart, gotEnd := span.Bounds()
	if !span.HasLocation() || span.Source().Text() != text || gotStart != start || gotEnd != end {
		t.Fatalf("execution span = %v [%d,%d); want original source at [%d,%d)", span, gotStart, gotEnd, start, end)
	}
}
