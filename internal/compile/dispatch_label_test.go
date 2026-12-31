package compile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func stringPairSource(t *testing.T, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("testdata", name+".bas"))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func stringPairArguments(first, second string) []ExecutionArgument {
	return []ExecutionArgument{
		{Kind: ExecutionArgumentString, String: first},
		{Kind: ExecutionArgumentString, String: second},
	}
}

func TestDispatchLabelStringPairBudget(t *testing.T) {
	for _, tc := range []struct {
		name, file, entry, first, second, want string
		ticks                                  uint64
		start, end                             int
	}{
		{"label", "DispatchLabel", "DispatchLabel", "  Jp-East  ", "  PK-9Qa  ", "Jp-9Qa", 116, 202, 240},
		{"swapped", "DispatchLabel", "DispatchLabel", "  PK-9Qa  ", "  Jp-East  ", "PK-ast", 116, 202, 240},
		{"empty", "DispatchLabel", "DispatchLabel", "", "", "-", 25, 202, 240},
		{"explicit", "ExplicitLabel", "DispatchLabel", "  Jp-East  ", "  PK-9Qa  ", "Jp-9Qa", 116, 218, 256},
		{"join", "JoinFields", "JoinFields", "A", "2", "A:2", 26, 101, 121},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := stringPairSource(t, tc.file)
			args := stringPairArguments(tc.first, tc.second)
			for _, budget := range []uint64{0, tc.ticks - 1, tc.ticks, tc.ticks + 1} {
				got, err := ExecuteFunction(t.Context(), declaredStringInput(text), tc.entry, args, budget, ExecutionCheckRuntime)
				switch budget {
				case 0:
					failure := requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
					if failure.Span.HasLocation() {
						t.Fatalf("zero-budget diagnostic has a position: %v", failure)
					}
				case tc.ticks - 1:
					failure := requireMixedRouteFailure(t, got, err, ExecutionBudget)
					if failure.Err.Error() != "String result conversion exceeds the available execution budget" {
						t.Fatal(failure)
					}
					requireRouteFailureSpan(t, failure, text, tc.start, tc.end)
				default:
					if err != nil || got.Value.Type != "String" || got.Value.String != tc.want || got.Instructions != tc.ticks {
						t.Fatalf("budget %d: got %+v, %v; want %q / %d", budget, got, err, tc.want, tc.ticks)
					}
				}
			}
			checked, err := checkRuntime(declaredStringInput(text))
			if err != nil {
				t.Fatal(err)
			}
			_, proc, slots, err := prepareLongFunction(checked.ir, tc.entry)
			if err != nil || len(proc.parameters) != 2 || slots[proc.parameters[0]] != 1 || slots[proc.parameters[1]] != 2 {
				t.Fatalf("direct preparation: %v, %v", slots, err)
			}
		})
	}
}

func TestDispatchLabelStringPairPreflight(t *testing.T) {
	text := stringPairSource(t, "DispatchLabel")
	valid := declaredStringInput(text)
	invalid := declaredStringInput("\xff")
	for _, tc := range []struct {
		name          string
		input         Input
		first, second string
		budget        uint64
		code          ExecutionErrorCode
		message       string
		position      bool
	}{
		{"first exceeds before second Unicode check", invalid, "😀", "\xff", 1, ExecutionBudget, "String argument exceeds the available execution budget", false},
		{"strict UTF-8 before first allowance", invalid, "😀\xff", "z", 1, ExecutionInvalidInput, "String argument must contain valid UTF-8", false},
		{"strict UTF-8 before second allowance", invalid, "😀", "z\xff", 2, ExecutionInvalidInput, "String argument must contain valid UTF-8", false},
		{"combined 20", invalid, "  Jp-East  ", "  PK-9Qa  ", 20, ExecutionBudget, "String argument exceeds the available execution budget", false},
		{"combined 21 reaches source", invalid, "  Jp-East  ", "  PK-9Qa  ", 21, ExecutionInvalidInput, "source: input is not UTF-8", false},
		{"combined 21 reaches execution", valid, "  Jp-East  ", "  PK-9Qa  ", 21, ExecutionBudget, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), tc.input, "DispatchLabel", stringPairArguments(tc.first, tc.second), tc.budget, ExecutionCheckRuntime)
			failure := requireMixedRouteFailure(t, got, err, tc.code)
			if failure.Span.HasLocation() != tc.position || tc.message != "" && failure.Err.Error() != tc.message {
				t.Fatalf("got %v at %v, want %q with position=%v", failure.Err, failure.Span, tc.message, tc.position)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err := ExecuteFunction(ctx, invalid, "DispatchLabel", stringPairArguments("A", "\xff"), 100, ExecutionCheckRuntime)
	if failure := requireMixedRouteFailure(t, got, err, ExecutionCancelled); failure.Span.HasLocation() {
		t.Fatal(failure)
	}
}

func TestDispatchLabelStringPairAssignments(t *testing.T) {
	label := stringPairSource(t, "DispatchLabel")
	join := stringPairSource(t, "JoinFields")
	for _, tc := range []struct {
		name, entry, source, first, second, want string
	}{
		{"second-name case", "DispatchLabel", strings.Replace(label, "Trim$(parcel)", "Trim$(PARCEL)", 1), "aa", "bbb", "aa-bbb"},
		{"same formal twice", "JoinFields", strings.Replace(join, "first & \":\" & second", "Left$(second, 1) & Right$(SECOND, 1)", 1), "12", "ab", "ab"},
		{"left empty", "DispatchLabel", label, "", "bbb", "-bbb"},
		{"right empty", "DispatchLabel", label, "aa", "", "aa-"},
		{"supplementary character", "DispatchLabel", label, "😀x", "z", "😀-z"},
		{"reassign after formal copy", "DispatchLabel", strings.Replace(label, "zone = Trim$(depot)", "zone = depot\n    Let zone = Trim$(zone)", 1), "  aa", "bbb", "aa-bbb"},
		{"case operand retains composed selection", "DispatchLabel", strings.Replace(label, "Left$(zone, 2)", "UCase$(Left$(zone & code, 2))", 1), "aa", "bbb", "AA-bbb"},
		{"explicit join without selection", "JoinFields", "Option Explicit\n" + join, "A", "2", "A:2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExecuteFunction(t.Context(), declaredStringInput(tc.source), tc.entry, stringPairArguments(tc.first, tc.second), 1000, ExecutionCheckRuntime)
			if err != nil || got.Value.Type != "String" || got.Value.String != tc.want {
				t.Fatalf("got %+v, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestDispatchLabelStringPairRejectsUnsupportedDeclarationsAndReads(t *testing.T) {
	label := stringPairSource(t, "DispatchLabel")
	for _, tc := range []struct{ name, original, replacement string }{
		{"duplicate formal", "ByVal parcel", "ByVal DEPOT"},
		{"local shadows formal", "Dim zone", "Dim parcel"},
		{"formal writes", "zone = Trim$(depot)", "depot = Trim$(depot)"},
		{"unknown local", "Trim$(depot)", "Trim$(unknown)"},
		{"bare read before store", "zone = Trim$(depot)", "zone = code"},
		{"intrinsic read before store", "zone = Trim$(depot)", "zone = Trim$(code)"},
		{"substring read before store", "zone = Trim$(depot)", "zone = Right$(code, 1)"},
		{"result read", "Trim$(depot)", "Trim$(DispatchLabel)"},
		{"implicit ByRef", "ByVal depot", "depot"},
		{"explicit ByRef", "ByVal depot", "ByRef depot"},
		{"optional", "ByVal parcel", "Optional ByVal parcel"},
		{"ParamArray", "ByVal parcel As String", "ParamArray parcel() As Variant"},
		{"array formal", "ByVal parcel As String", "ByVal parcel() As String"},
		{"non-String result", ") As String", ") As Long"},
		{"extra String", "ByVal parcel As String)", "ByVal parcel As String, ByVal third As String)"},
		{"implicit Public", "Public Function", "Function"},
		{"other procedure", "End Function\n", "End Function\nPrivate Function Helper(ByVal s As String) As String\nHelper = s\nEnd Function\n"},
		{"procedure call", "Trim$(depot)", "Helper(depot)"},
		{"direct grouped actual", "Left$(zone, 2)", "Left$((zone), 2)"},
		{"direct composed actual", "Left$(zone, 2)", "Left$(zone & code, 2)"},
		{"direct expression length", "Left$(zone, 2)", "Left$(zone, 1 + 1)"},
		{"direct oversized length", "Left$(zone, 2)", "Left$(zone, 32768)"},
		{"composed sibling outside case", "Right$(code, 3)", "UCase$(Right$(code, 3)) & Right$(zone & code, 3)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := declaredStringInput("Option Explicit\n" + strings.Replace(label, tc.original, tc.replacement, 1))
			got, err := ExecuteFunction(t.Context(), input, "DispatchLabel", stringPairArguments("aa", "bbb"), 1000, ExecutionCheckRuntime)
			if _, ok := errors.AsType[*ExecutionError](err); !ok || got != (ExecutionResult{}) {
				t.Fatalf("got %+v, %v; want rejection without payload", got, err)
			}
		})
	}
	withoutAttributes := declaredStringInput(label)
	withoutAttributes.AttributesKnownEmpty = false
	got, err := ExecuteFunction(t.Context(), withoutAttributes, "DispatchLabel", stringPairArguments("aa", "bbb"), 1000, ExecutionCheckRuntime)
	requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
	got, err = ExecuteFunction(t.Context(), declaredStringInput(label), "DispatchLabel", stringPairArguments("aa", "bbb"), 1000, ExecutionCheckBasic)
	requireMixedRouteFailure(t, got, err, ExecutionInvalidInput)
	got, err = ExecuteFunction(t.Context(), declaredStringInput(label), "DispatchLabel", stringPairArguments("aa", "bbb")[:1], 1000, ExecutionCheckRuntime)
	requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
}

func TestDispatchLabelStringPairCopyCancellationAndSurrogate(t *testing.T) {
	text := stringPairSource(t, "JoinFields")
	args := stringPairArguments("A", "2")
	for _, stage := range []struct {
		name     string
		tick     int
		fragment string
	}{
		{"first input copy", 1, ""},
		{"second input copy", 2, ""},
		{"concatenation copy", 8, "first & \":\""},
		{"result conversion", 18, "first & \":\" & second"},
	} {
		t.Run(stage.name, func(t *testing.T) {
			ctx := &accountCancelAtTick{Context: t.Context(), remaining: stage.tick + 4}
			got, err := ExecuteFunction(ctx, declaredStringInput(text), "JoinFields", args, 100, ExecutionCheckRuntime)
			failure := requireMixedRouteFailure(t, got, err, ExecutionCancelled)
			if stage.fragment != "" {
				start := strings.LastIndex(text, stage.fragment)
				end := start + len(stage.fragment)
				if stage.name == "concatenation copy" {
					start += strings.IndexByte(stage.fragment, '&')
					end = start + 1
				}
				requireRouteFailureSpan(t, failure, text, start, end)
			} else if failure.Span.HasLocation() {
				t.Fatal(failure)
			}
		})
	}
	label := strings.Replace(stringPairSource(t, "DispatchLabel"), "Left$(zone, 2)", "Left$(zone, 1)", 1)
	got, err := ExecuteFunction(t.Context(), declaredStringInput(label), "DispatchLabel", stringPairArguments("😀x", "z"), 1000, ExecutionCheckRuntime)
	failure := requireMixedRouteFailure(t, got, err, ExecutionUnsupported)
	if failure.Err.Error() != "String result contains an unpaired UTF-16 surrogate and cannot be encoded as UTF-8" {
		t.Fatal(failure)
	}
}
