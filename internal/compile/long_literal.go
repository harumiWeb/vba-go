package compile

import (
	"strings"

	"github.com/harumiWeb/vba-go/internal/syntax"
)

// decimalLong admits only the nonoverlapping unsuffixed Decimal Long row of
// pinned MS-VBAL 3.0 section 3.3.2. At 2147483647 the Double row overlaps;
// neither a type nor invalidity is established for that boundary here.
// smallInteger remains the authority for every existing Integer-only context.
func decimalLong(text string) (int32, bool) {
	if text == "" {
		return 0, false
	}
	var value int32
	for _, c := range []byte(text) {
		if c < '0' || c > '9' {
			return 0, false
		}
		digit := int32(c - '0')
		// Check before multiplication, including arbitrarily long tokens.
		if value > (2147483646-digit)/10 {
			return 0, false
		}
		value = value*10 + digit
	}
	return value, value >= 32768
}

// checkDecimalLongLocal deliberately reuses the existing explicit-local proof
// (including later duplicates), not the broader parameter/module lookup.
// It is called only for a direct, non-structured assignment, never arguments,
// arithmetic, Function results, defaults or the body-scope completion rule.
func checkDecimalLongLocal(r *Result, proc, item syntax.Item) bool {
	value, ok := decimalLong(item.Value.Text)
	if !ok {
		return false
	}
	local, ok := precedingByRefLocal(proc, item, item.Name.Text)
	if !ok || !strings.EqualFold(local.Type.Text, "Long") {
		return false
	}
	r.ValueAssignments = append(r.ValueAssignments, ValueAssignment{
		Span: item.Span, Target: item.Name, Declaration: local.Name, TargetType: local.Type,
		Value: item.Value, SourceType: "Long", longLiteral: new(value),
	})
	return true
}
