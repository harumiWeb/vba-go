package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

// Reparse the original snapshot and check the resulting syntax in a closed
// standard-module context. No operand, declaration or edge in the expected
// tree comes from the supplied raw, checked or Bound facts.
func subtotalChecks(snapshot source.Snapshot) (syntax.Module, Result, bool) {
	module, err := parseSource(snapshot)
	if err != nil {
		return syntax.Module{}, Result{}, false
	}
	proc := variantSubtotalDeclaration(module)
	if proc == nil {
		return syntax.Module{}, Result{}, false
	}
	project, name := "ExecutionProject", "ExecutionModule"
	if strings.EqualFold(proc.Name.Text, project) || strings.EqualFold(proc.Name.Text, name) {
		project, name = "SubtotalProject", "SubtotalModule"
	}
	checks := checkWithRuntime(Input{ProjectName: project, ModuleName: name, AttributesKnownEmpty: true}, module, true)
	return module, checks, len(checks.Gaps) == 0 && len(checks.Violations) == 0
}

func matchesSubtotalChecks(module syntax.Module, got *Result, symbols map[boundID]boundSymbol) bool {
	raw, expected, ok := subtotalChecks(module.Source)
	return ok && matchSubtotalValue(module, raw, nil) && matchSubtotalValue(*got, expected, nil) &&
		matchSubtotalValue(symbols, boundSymbols(raw), nil)
}

func (m *boundModule) hasVariantSubtotalSource() bool {
	return m.original != nil && (m.original.checks.runtimeVariantSubtotal || variantSubtotalDeclaration(m.original.module) != nil)
}

func (m *boundModule) validateVariantSubtotalEntry(proc *boundProcedure, isCallee bool) (bool, error) {
	reject := unsupported("Variant subtotal entry does not match its checked source", proc.span)
	if isCallee || len(m.procedures) != 1 || proc != &m.procedures[0] || m.original.module.Source != m.source {
		return false, reject
	}
	raw, checks, ok := subtotalChecks(m.source)
	if !ok || !matchSubtotalValue(m.original.module, raw, nil) ||
		!matchSubtotalValue(m.original.checks, checks, nil) {
		return false, reject
	}
	expected := assembleBoundModule(raw, &checks, boundSymbols(raw))
	if !expected.coverage.complete() {
		return false, reject
	}
	// The association must identify the exact checked occurrence, including
	// when two assignments have the same text and types.
	associations := make(map[uintptr]uintptr, len(checks.ValueAssignments))
	for i := range checks.ValueAssignments {
		want := reflect.ValueOf(&checks.ValueAssignments[i]).Pointer()
		got := reflect.ValueOf(&m.original.checks.ValueAssignments[i]).Pointer()
		associations[want] = got
	}
	actual := *m
	actual.original, expected.original = nil, nil
	if !matchSubtotalValue(actual, *expected, associations) {
		return false, reject
	}
	return true, nil
}

// Match from the trusted, acyclic side. Unexpected fields, slice members or
// pointer branches are rejected at their edge. Snapshot and Span are value
// identities, so structurally identical text cannot stand in for the source.
func matchSubtotalValue(got, want any, associations map[uintptr]uintptr) bool {
	return matchSubtotalTree(reflect.ValueOf(got), reflect.ValueOf(want), associations)
}

func matchSubtotalTree(got, want reflect.Value, associations map[uintptr]uintptr) bool {
	switch want.Type() {
	case reflect.TypeFor[source.Span](), reflect.TypeFor[source.Snapshot]():
		return got.Equal(want)
	case reflect.TypeFor[*ValueAssignment]():
		if associations != nil {
			return got.Pointer() == associations[want.Pointer()]
		}
	}
	switch want.Kind() {
	case reflect.Pointer, reflect.Interface:
		if got.IsNil() || want.IsNil() {
			return got.IsNil() == want.IsNil()
		}
		return matchSubtotalTree(got.Elem(), want.Elem(), associations)
	case reflect.Struct:
		for i := 0; i < want.NumField(); i++ {
			if !matchSubtotalTree(got.Field(i), want.Field(i), associations) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		if got.Len() != want.Len() || want.Kind() == reflect.Slice && got.IsNil() != want.IsNil() {
			return false
		}
		for i := 0; i < want.Len(); i++ {
			if !matchSubtotalTree(got.Index(i), want.Index(i), associations) {
				return false
			}
		}
	case reflect.Map:
		if got.Len() != want.Len() || got.IsNil() != want.IsNil() {
			return false
		}
		for iter := want.MapRange(); iter.Next(); {
			value := got.MapIndex(iter.Key())
			if !value.IsValid() || !matchSubtotalTree(value, iter.Value(), associations) {
				return false
			}
		}
	case reflect.Func:
		return got.IsNil() && want.IsNil()
	default:
		return got.Equal(want)
	}
	return true
}
