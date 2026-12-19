// Package vm contains private runtime primitives shared within the VM.
package vm

import (
	"math"
	"strconv"

	"github.com/harumiWeb/vba-go/internal/source"
)

// asciiDecimal recognizes the locale-independent lexical subset used by this
// runtime slice. The second result marks forms outside that subset, including
// values whose interpretation depends on locale.
func asciiDecimal(units []uint16) (valid, outsideProfile bool) {
	hasDigit := false
	for _, unit := range units {
		if unit > 0x7f || unit == ',' || unit == '$' || unit == '%' || unit == ' ' || unit == '\t' || unit == '\r' || unit == '\n' {
			return false, true
		}
		if unit >= '0' && unit <= '9' {
			hasDigit = true
		}
	}
	if len(units) == 0 {
		return false, false
	}
	start := 0
	if units[0] == '+' || units[0] == '-' {
		start++
	}
	digits, dots := 0, 0
	for _, unit := range units[start:] {
		switch {
		case unit >= '0' && unit <= '9':
			digits++
		case unit == '.':
			dots++
			if dots > 1 {
				return false, false
			}
		default:
			return false, hasDigit
		}
	}
	return digits > 0, false
}

// asciiIsNumericDecimal recognizes the existing decimal-dot String profile
// and the observed uppercase-E exponent form. Recognizable malformed exponent
// shapes return False; other exponent forms remain outside the profile.
func asciiIsNumericDecimal(units []uint16) (valid, outsideProfile bool) {
	exponent := -1
	for i, unit := range units {
		if unit != 'E' {
			continue
		}
		if exponent >= 0 {
			mantissaValid, mantissaOutside := asciiDecimal(units[:exponent])
			if !mantissaValid || mantissaOutside {
				return asciiDecimal(units)
			}
			if i != exponent+1 || i+1 == len(units) {
				return false, true
			}
			for _, digit := range units[i+1:] {
				if digit < '0' || digit > '9' {
					return false, true
				}
			}
			return false, false
		}
		exponent = i
	}
	if exponent < 0 {
		return asciiDecimal(units)
	}

	mantissaValid, mantissaOutside := asciiDecimal(units[:exponent])
	if !mantissaValid || mantissaOutside {
		return asciiDecimal(units)
	}
	digits := units[exponent+1:]
	if len(digits) == 0 {
		return false, false
	}
	if digits[0] == '+' || digits[0] == '-' {
		digits = digits[1:]
	}
	if len(digits) == 0 {
		return false, false
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return false, true
		}
	}
	// The oracle covers the exponent syntax, not arbitrary magnitude. Use the
	// Go parser only as a range guard so overflow/underflow cannot be reported
	// as a supported IsNumeric result. It does not define VBA's accepted range.
	text := string(unitsToASCII(units))
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) || (value == 0 && hasNonzeroDecimalDigit(units[:exponent])) {
		return false, true
	}
	return true, false
}

func hasNonzeroDecimalDigit(units []uint16) bool {
	for _, unit := range units {
		if unit >= '1' && unit <= '9' {
			return true
		}
	}
	return false
}

func unitsToASCII(units []uint16) []byte {
	text := make([]byte, len(units))
	for i, unit := range units {
		text[i] = byte(unit)
	}
	return text
}

// asciiCDblDecimal adds the observed uppercase E exponent form to CDbl's
// existing locale-independent decimal subset. IsNumeric uses its separate
// lexical recognizer because malformed observed exponent inputs return False.
func asciiCDblDecimal(units []uint16) (valid, outsideProfile bool) {
	exponent := -1
	for i, unit := range units {
		if unit == 'E' {
			if exponent >= 0 {
				return false, true
			}
			exponent = i
		}
	}
	if exponent < 0 {
		return asciiDecimal(units)
	}
	mantissaValid, mantissaOutside := asciiDecimal(units[:exponent])
	if !mantissaValid || mantissaOutside {
		return false, true
	}
	digits := units[exponent+1:]
	if len(digits) == 0 {
		return false, true
	}
	if digits[0] == '+' || digits[0] == '-' {
		digits = digits[1:]
	}
	if len(digits) == 0 {
		return false, true
	}
	for _, unit := range digits {
		if unit < '0' || unit > '9' {
			return false, true
		}
	}
	return true, false
}

func convertInteger(value int64, from, to string, span source.Span) (int64, error) {
	switch from {
	case "Integer":
		if value < math.MinInt16 || value > math.MaxInt16 {
			return 0, overflow("Integer overflow", span)
		}
	case "Long":
		if value < math.MinInt32 || value > math.MaxInt32 {
			return 0, overflow("Long overflow", span)
		}
	default:
		return 0, unsupported("source conversion type is not Integer or Long: "+from+" to "+to, span)
	}
	switch to {
	case "Integer":
		if value < math.MinInt16 || value > math.MaxInt16 {
			return 0, overflow("Integer conversion overflow", span)
		}
	case "Long":
		if value < math.MinInt32 || value > math.MaxInt32 {
			return 0, overflow("Long conversion overflow", span)
		}
	default:
		return 0, unsupported("target conversion type is not Integer or Long", span)
	}
	return value, nil
}
