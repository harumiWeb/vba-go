package compilecli

import (
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/vm"
)

const maxVariantArrayWire = 262144

// Identify the new descriptor before RawMessage could expand it. Quoted
// legacy arguments can contain arbitrary descriptor-like text.
func variantArrayWire(text string) (candidate bool, depth int) {
	current := 0
	var key string
	var hint, taggedDouble bool
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '[':
			candidate = candidate || current == 1
			current++
			depth = max(current, depth)
		case '{':
			current++
			depth = max(current, depth)
		case ']', '}':
			if current == 2 && text[i] == '}' {
				candidate = candidate || hint && !taggedDouble
				key, hint, taggedDouble = "", false, false
			}
			current--
		case '"':
			start := i
			for i++; i < len(text) && text[i] != '"'; i++ {
				if text[i] == '\\' && i+1 < len(text) {
					i++
				}
			}
			if !candidate && current == 2 && i < len(text) && i-start <= 6*9+1 {
				tag := text[start+1 : i]
				if strings.ContainsRune(tag, '\\') {
					if err := json.Unmarshal([]byte(text[start:i+1]), &tag); err != nil {
						continue
					}
				}
				tag = strings.ToLower(tag)
				if strings.HasPrefix(strings.TrimLeft(text[i+1:], " \r\n\t"), ":") {
					key = tag
					switch key {
					case "subtype", "lower", "values":
						hint = true
					}
				} else {
					candidate = key == "type" && (tag == "variant" || tag == "variant()") ||
						key == "subtype" && tag == "variant()"
					taggedDouble = taggedDouble || key == "type" && tag == "double"
					key = ""
				}
			} else if current == 2 {
				key = ""
			}
		}
		if candidate && (len(text) > maxVariantArrayWire || depth > 4) {
			return candidate, depth
		}
	}
	return candidate || hint && !taggedDouble, depth
}

var errVariantArrayJSON = errors.New("expected a Variant array descriptor followed by one signed 32-bit integer")

func parseVariantArrayArguments(text string, depth int) ([]runArgument, error) {
	if len(text) > maxVariantArrayWire || depth > 4 {
		return nil, errors.New("Variant array JSON exceeds its byte or nesting limit")
	}
	if !utf8.ValidString(text) {
		return nil, errors.New("Variant array JSON must contain valid UTF-8")
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	if token, err := d.Token(); err != nil || token != json.Delim('[') {
		return nil, errVariantArrayJSON
	}
	var array compile.ExecutionVariantArray
	err := readVariantObject(d, []string{"type", "subtype", "lower", "values"}, func(key string) error {
		switch key {
		case "values":
			values, err := readVariantElements(d, text)
			array.Values = values
			return err
		case "lower":
			lower, err := variantJSONLong(d)
			array.Lower = lower
			return err
		}
		want := "Variant"
		if key == "subtype" {
			want = "Variant()"
		}
		if tag, err := d.Token(); err != nil || tag != want {
			return errVariantArrayJSON
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !vm.ValidVariantArrayBounds(array.Lower, len(array.Values)) {
		return nil, errors.New("Variant array length or inclusive upper bound is out of range")
	}
	index, err := variantJSONLong(d)
	if err != nil {
		return nil, err
	}
	if token, err := d.Token(); err != nil || token != json.Delim(']') {
		return nil, errVariantArrayJSON
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errVariantArrayJSON
	}
	return []runArgument{{array: &array}, {integer: index}}, nil
}

func readVariantObject(d *json.Decoder, keys []string, read func(string) error) error {
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return errVariantArrayJSON
	}
	var seen uint8
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		var bit uint8
		for i, expected := range keys {
			if key == expected {
				bit = 1 << i
				break
			}
		}
		if !ok || bit == 0 || seen&bit != 0 {
			return errors.New("Variant array object has an unknown or duplicate key")
		}
		seen |= bit
		if err := read(key); err != nil {
			return err
		}
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') || seen != (1<<len(keys))-1 {
		return errors.New("Variant array object lacks its required keys or closing delimiter")
	}
	return nil
}

func readVariantElements(d *json.Decoder, text string) ([]compile.ExecutionVariantElement, error) {
	if token, err := d.Token(); err != nil || token != json.Delim('[') {
		return nil, errVariantArrayJSON
	}
	var values []compile.ExecutionVariantElement
	bytesLeft, unitsLeft := vm.MaxVariantArrayUTF8, vm.MaxVariantArrayUTF16
	for d.More() {
		if len(values) == vm.MaxVariantArrayElements {
			return nil, errors.New("Variant array has too many elements")
		}
		var tag, raw string
		var value json.Token
		err := readVariantObject(d, []string{"type", "value"}, func(key string) error {
			start := d.InputOffset()
			token, err := d.Token()
			if err != nil {
				return err
			}
			if key == "type" {
				tag, _ = token.(string)
			} else {
				value = token
				raw = strings.TrimLeft(text[start:d.InputOffset()], " \n\t\r:")
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		var element compile.ExecutionVariantElement
		switch tag {
		case "Long":
			element.Kind = compile.ExecutionArgumentLong
			element.Long, err = variantLong(value)
		case "Double":
			element.Kind = compile.ExecutionArgumentDouble
			element.Double, err = finiteJSONDouble(value)
		case "String":
			str, ok := value.(string)
			if !ok || !pairedJSONSurrogates(raw) {
				return nil, errors.New("Variant array String requires a valid Unicode JSON string")
			}
			var units int
			units, err = vm.VariantArrayString(nil, str, bytesLeft, unitsLeft, nil)
			if err == nil {
				bytesLeft -= len(str)
				unitsLeft -= units
				element = compile.ExecutionVariantElement{Kind: compile.ExecutionArgumentString, String: str}
			}
		default:
			return nil, errors.New("Variant array elements require Long, String or Double")
		}
		if err != nil {
			return nil, err
		}
		values = append(values, element)
	}
	if token, err := d.Token(); err != nil || token != json.Delim(']') {
		return nil, errVariantArrayJSON
	}
	return values, nil
}

func variantJSONLong(d *json.Decoder) (int32, error) {
	token, err := d.Token()
	if err != nil {
		return 0, err
	}
	return variantLong(token)
}

func variantLong(token json.Token) (int32, error) {
	if number, ok := token.(json.Number); ok {
		if n, err := strconv.ParseInt(string(number), 10, 32); err == nil {
			return int32(n), nil
		}
	}
	return 0, errors.New("Variant array bounds, Long elements and index require signed 32-bit integer tokens")
}

// encoding/json validates the escape syntax but replaces lone surrogates.
// Inspect the original escapes before accepting the decoded String.
func pairedJSONSurrogates(raw string) bool {
	for i := 1; i+1 < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		n, _ := strconv.ParseUint(raw[i+1:i+5], 16, 16)
		i += 4
		if n < 0xd800 || n > 0xdfff {
			continue
		}
		if n > 0xdbff || i+6 >= len(raw) || raw[i+1:i+3] != "\\u" {
			return false
		}
		low, err := strconv.ParseUint(raw[i+3:i+7], 16, 16)
		if err != nil || low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}
