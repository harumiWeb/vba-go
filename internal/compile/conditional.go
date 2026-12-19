package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// This private input experiment is not a public profile or provider protocol.
// Only explicit enclosing-project bindings have established precedence here.
// Builtin/host providers need a separate environment registration contract.
type conditionalOrigin uint8

const (
	conditionalOriginUnknown conditionalOrigin = iota
	conditionalOriginProject
	conditionalOriginBuiltin
	conditionalOriginHost
)

type conditionalConstant struct {
	name            string
	value           *bool // nil is unknown; false is an explicitly supplied Boolean value.
	origin          conditionalOrigin
	precedenceKnown bool // Caller established this provider's project binding, including collisions with environment providers.
}

// withConditionalConstants snapshots explicit input without mutating its source
// project. This neither closes the environment nor proves absent names invalid.
func withConditionalConstants(p *Project, constants []conditionalConstant) *Project {
	copy := *p
	copy.conditionalConstants = make([]conditionalConstant, len(constants))
	for i, constant := range constants {
		copy.conditionalConstants[i] = constant
		if constant.value != nil {
			copy.conditionalConstants[i].value = new(*constant.value)
		}
	}
	return &copy
}

func (p *Project) conditionalBooleans() map[string]bool {
	values := map[string]bool{}
	seen := map[string]bool{}
	for _, constant := range p.conditionalConstants {
		key := strings.ToLower(constant.name)
		if seen[key] {
			// Conflicting or duplicate providers do not establish a unique
			// project binding, even if one provider has a known Boolean value.
			delete(values, key)
			continue
		}
		seen[key] = true
		if !syntax.IsPlainIdentifier(constant.name) || constant.origin != conditionalOriginProject || !constant.precedenceKnown || constant.value == nil {
			continue
		}
		values[key] = *constant.value
	}
	return values
}
