package compile

import (
	"reflect"
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// basicLocalType canonicalizes only the two additional declared types in this
// slice. Normalization has already excluded fixed lengths, arrays and As New.
func basicLocalType(text string) string {
	switch {
	case strings.EqualFold(text, "Boolean"):
		return "Boolean"
	case strings.EqualFold(text, "String"):
		return "String"
	default:
		return ""
	}
}

// precedingBasicLocal does not widen Long argument/arithmetic/parameter rules.
// Unknown scope and any duplicate (including a later declaration) leave these
// new associations pending. A local cannot impersonate a Function result.
func precedingBasicLocal(proc, assignment syntax.Item, name string) (syntax.Item, bool) {
	if proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, name) {
		return syntax.Item{}, false
	}
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			return syntax.Item{}, false
		}
	}
	var candidate syntax.Item
	count := 0
	start, _ := assignment.Span.Bounds()
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) {
			return syntax.Item{}, false
		}
		if item.Kind == syntax.Local && !item.DynamicArrayDeclaration && strings.EqualFold(item.Name.Text, name) {
			count++
			candidate = item
		}
	}
	localStart, _ := candidate.Span.Bounds()
	return candidate, count == 1 && localStart < start && basicLocalType(candidate.Type.Text) != ""
}

func checkBasicLocalAssignment(r *Result, proc, item syntax.Item) {
	pending := func() {
		r.gap("compile.value-assignment-unverified", item.Span, "Boolean/String assignment requires unique preceding same-type locals or a same-type literal; other conversions remain unchecked")
	}
	local, ok := assignmentBasicBinding(proc, item, item.Name.Text)
	if !ok {
		local, ok = precedingVariantLocal(proc, item, item.Name.Text)
	}
	if !ok {
		pending()
		return
	}
	a := ValueAssignment{Span: item.Span, Target: item.Name, Declaration: local.Name, TargetType: local.Type, Value: item.Value}
	if strings.EqualFold(local.Type.Text, "Variant") {
		switch item.LiteralKind {
		case syntax.StringExpression:
			a.SourceType = "String"
		case syntax.BooleanExpression:
			a.SourceType = "Boolean"
		case syntax.NullExpression:
			a.SourceType = "Null"
		default:
			if !syntax.IsPlainIdentifier(item.Value.Text) {
				pending()
				return
			}
			source, found := precedingBasicLocal(proc, item, item.Value.Text)
			if found && strings.EqualFold(source.Type.Text, "String") {
				a.SourceDeclaration, a.SourceType = source.Name, "String"
			} else if source, found = precedingLongLocal(proc, item, item.Value.Text); found {
				a.SourceDeclaration, a.SourceType = source.Name, "Long"
			} else {
				pending()
				return
			}

		}
		r.ValueAssignments = append(r.ValueAssignments, a)
		return
	}
	switch item.LiteralKind {
	case syntax.BooleanExpression:
		a.SourceType = "Boolean"
	case syntax.StringExpression:
		a.SourceType = "String"
	default:
		if !syntax.IsPlainIdentifier(item.Value.Text) {
			pending()
			return
		}
		source, ok := assignmentBasicBinding(proc, item, item.Value.Text)
		if !ok {
			if basicLocalType(local.Type.Text) == "String" && r.isCheckedStringResultCopy(proc, item, local) {
				a.SourceType, a.SourceDeclaration = "String", proc.Name
				a.expression = functionResultRead(item.Value, proc.Name, proc.Type, a.SourceType).checkedLeaf()
				r.ValueAssignments = append(r.ValueAssignments, a)
				return
			}
			if formal, accepted := r.checkedPublicStringCopyFormal(proc, item, local); accepted {
				a.SourceDeclaration, a.SourceType = formal.Name, basicLocalType(formal.Type.Text)
				r.ValueAssignments = append(r.ValueAssignments, a)
				return
			}
			pending()
			return
		}
		a.SourceDeclaration, a.SourceType = source.Name, basicLocalType(source.Type.Text)
	}
	// MS-VBAL 5.4.3.8 / 5.5.1.1: same-type Let compatibility only. A
	// different type here is incomplete evidence, not a proved type mismatch.
	if a.SourceType != basicLocalType(local.Type.Text) {
		pending()
		return
	}
	r.ValueAssignments = append(r.ValueAssignments, a)
}

func precedingLongLocal(proc, assignment syntax.Item, name string) (syntax.Item, bool) {
	if proc.Kind == syntax.Function && strings.EqualFold(proc.Name.Text, name) {
		return syntax.Item{}, false
	}
	for _, parameter := range proc.Parameters {
		if strings.EqualFold(parameter.Name.Text, name) {
			return syntax.Item{}, false
		}
	}
	var found syntax.Item
	count := 0
	start, _ := assignment.Span.Bounds()
	for _, item := range proc.Body {
		if syntax.UnverifiedScope(item) {
			return syntax.Item{}, false
		}
		if item.Kind == syntax.Local && strings.EqualFold(item.Name.Text, name) {
			found = item
			count++
		}
	}
	localStart, _ := found.Span.Bounds()
	return found, count == 1 && localStart < start && strings.EqualFold(found.Type.Text, "Long")
}

// assignmentBasicBinding reuses the unique String binding for the selected
// ByVal helper. Its parameter is a per-invocation writable variable (5.3.1).
func assignmentBasicBinding(proc, item syntax.Item, name string) (syntax.Item, bool) {
	if local, ok := precedingBasicLocal(proc, item, name); ok {
		return local, true
	}
	if privateStringFunctionSignature(proc) {
		return bodyStringBinding(proc, item, name)
	}
	if privateStringLongFunctionSignature(proc) && strings.EqualFold(proc.Parameters[0].Name.Text, name) {
		d, ok := uniqueProcedureScalar(proc, item, name)
		return d, ok && d.Name == proc.Parameters[0].Name
	}
	return syntax.Item{}, false
}

// The source gate checks uniqueness and spelling but does not choose the
// destination for the checked assignment.
func (r *Result) isCheckedStringResultCopy(proc, item, local syntax.Item) bool {
	if !stringResultCopyShape(proc, item) || !r.uniqueResultOwner(proc) {
		return false
	}
	declared, ok := copyUniqueDeclaration(proc, item.Name.Text)
	if !ok || !reflect.DeepEqual(declared, local) {
		return false
	}
	_, ok = stringResultCopySite(proc, item, local)
	return ok
}
