package parser

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
	sitter "github.com/tree-sitter/go-tree-sitter"
)

// The runtime extension starts only at the top-level declaration inventory.
// Normalization of nested statement lists uses the default name rules.
func runtimeStringModule(root *sitter.Node, s source.Snapshot) bool {
	items := named(root)
	if len(items) == 2 && items[0].Kind() == "option_statement" &&
		normalize(items[0], s, true, nil).Kind == syntax.Explicit {
		items = items[1:]
	}
	return len(items) == 1 && items[0].Kind() == "function_declaration"
}

// The header has already passed the scalar ByVal String signature checks.
// Establish the declaration namespace and direct targets before admitting any
// runtime-only call names in an assignment operand.
func runtimeStringBody(stmts []*sitter.Node, proc syntax.Item, s source.Snapshot) bool {
	targets := map[string]bool{strings.ToLower(proc.Name.Text): true}
	for _, formal := range proc.Parameters {
		name := strings.ToLower(formal.Name.Text)
		if _, duplicate := targets[name]; duplicate {
			return false
		}
		targets[name] = false
	}
	assigning := false
	for _, stmt := range stmts {
		switch stmt.Kind() {
		case "variable_declaration":
			d := normalize(stmt, s, false, nil)
			if assigning || d.Kind != syntax.Local || !strings.EqualFold(d.Type.Text, "String") ||
				d.ArrayBounds.Span.HasLocation() || len(d.ArrayDimensions) != 0 {
				return false
			}
			key := strings.ToLower(d.Name.Text)
			if _, duplicate := targets[key]; duplicate {
				return false
			}
			targets[key] = true
		case "assignment_statement", "let_statement":
			assigning = true
			left := stmt.ChildByFieldName("left")
			if left == nil || left.Kind() != "identifier" || !targets[strings.ToLower(atom(left, s).Text)] {
				return false
			}
		default:
			return false
		}
	}
	_, shadowed := targets["lcase"]
	return assigning && !shadowed
}
