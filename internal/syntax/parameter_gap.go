package syntax

import "strings"

// ParameterGap accepts horizontal space or a single explicit continuation
// at a supported parameter-list boundary.
func ParameterGap(text string) bool {
	text = strings.TrimLeft(text, " \t")
	if text == "" {
		return true
	}
	if rest, ok := strings.CutPrefix(text, "_\r\n"); ok {
		return strings.Trim(rest, " \t") == ""
	}
	rest, ok := strings.CutPrefix(text, "_\n")
	return ok && strings.Trim(rest, " \t") == ""
}
