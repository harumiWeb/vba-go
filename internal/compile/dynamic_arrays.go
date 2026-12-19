package compile

import (
	"strconv"
	"strings"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
	"github.com/harumiWeb/vba-go/internal/syntax"
)

type checkedRedim struct {
	span         source.Span
	name         syntax.Atom
	lower, upper int32
	preserve     bool
}

func checkDynamicRedim(r *Result, proc, item syntax.Item) {
	if len(item.ArrayDimensions) != 1 {
		r.gapWithReason(diagnostic.Unsupported, "compile.redim-unverified", item.Span, "Only a single explicit-bound ReDim is supported")
		return
	}
	local, ok := precedingArrayLocal(proc, item, item.Name.Text)
	if !ok || !local.DynamicArrayDeclaration || !strings.EqualFold(local.Type.Text, "String") {
		r.gapWithReason(diagnostic.Unsupported, "compile.redim-target-unverified", item.Name.Span, "ReDim target must be a preceding local dynamic String array")
		return
	}
	bounds := item.ArrayDimensions[0]
	lower, lowerErr := strconv.ParseInt(bounds.Lower.Text, 10, 32)
	upper, upperErr := strconv.ParseInt(bounds.Upper.Text, 10, 32)
	if bounds.Lower.Text == "" || lowerErr != nil || upperErr != nil {
		r.gapWithReason(diagnostic.Unsupported, "compile.redim-bounds-unverified", item.Span, "ReDim requires explicit decimal Long bounds")
		return
	}
	if lower > upper {
		r.gapWithReason(diagnostic.Unsupported, "compile.redim-bounds-unverified", item.Span, "Reversed dynamic ReDim bounds are outside the supported evidence profile")
		return
	}
	r.dynamicRedims = append(r.dynamicRedims, checkedRedim{span: item.Span, name: local.Name, lower: int32(lower), upper: int32(upper), preserve: item.Preserve})
}
