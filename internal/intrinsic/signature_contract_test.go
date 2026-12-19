package intrinsic

import "testing"

func TestSignatureCarriesDeclaredTypesRuntimeKindsConversionsAndResult(t *testing.T) {
	tests := []struct {
		name     string
		id       ID
		declared [][]string
		kinds    [][]string
		convert  map[int]Conversion
		result   string
	}{
		{"Len", Len, [][]string{{"String"}}, [][]string{{"String"}}, nil, "Long"},
		{"Mid$", MidString, [][]string{{"String"}, {"Integer", "Long"}, {"Integer", "Long"}}, [][]string{{"String"}, {"Long"}, {"Long"}}, map[int]Conversion{1: {From: IntegerType, To: LongType}, 2: {From: IntegerType, To: LongType}}, "String"},
		{"Left$", LeftString, [][]string{{"String"}, {"Integer", "Long"}}, [][]string{{"String"}, {"Long"}}, map[int]Conversion{1: {From: IntegerType, To: LongType}}, "String"},
		{"Right$", RightString, [][]string{{"String"}, {"Integer", "Long"}}, [][]string{{"String"}, {"Long"}}, map[int]Conversion{1: {From: IntegerType, To: LongType}}, "String"},
		{"VarType", VarType, [][]string{{"Variant"}}, [][]string{{"Empty", "Long", "String", "Boolean", "Null", "Double"}}, nil, "Integer"},
		{"IsNumeric", IsNumeric, [][]string{{"Variant"}}, [][]string{{"Empty", "Long", "String", "Boolean", "Null", "Double"}}, nil, "Boolean"},
		{"CDbl", CDbl, [][]string{{"Variant"}}, [][]string{{"Empty", "Null", "Long", "String", "Double"}}, nil, "Double"},
		{"LBound", LBound, [][]string{{"rank-1-dynamic-String-array-reference"}, {"Integer", "Long"}}, [][]string{nil, {"Long"}}, map[int]Conversion{1: {From: IntegerType, To: LongType}}, "Long"},
		{"UBound", UBound, [][]string{{"rank-1-dynamic-String-array-reference"}, {"Integer", "Long"}}, [][]string{nil, {"Long"}}, map[int]Conversion{1: {From: IntegerType, To: LongType}}, "Long"},
		{"Split", Split, [][]string{{"String"}, {"String"}}, [][]string{{"String"}, {"String"}}, nil, "Array"},
		{"CVar", CVar, [][]string{{"String"}}, [][]string{{"String"}}, nil, "Variant"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			definition, ok := Lookup(test.name)
			wantMinimum := uint8(0)
			if test.id == LBound || test.id == UBound || test.id == Split {
				wantMinimum = 1
			}
			if !ok || definition.ID != test.id || int(definition.Arity) != len(test.declared) || definition.MinimumArity != wantMinimum || string(definition.Result) != test.result {
				t.Fatalf("definition = %+v, found=%t", definition, ok)
			}
			for position := range test.declared {
				for _, kind := range test.declared[position] {
					if !Accepts(definition, position, kind) {
						t.Errorf("declared argument %d must accept %s", position, kind)
					}
				}
				for _, kind := range test.kinds[position] {
					if !AcceptsKind(definition, position, kind) {
						t.Errorf("runtime argument %d must accept %s", position, kind)
					}
				}
				want, hasConversion := test.convert[position]
				got, found := ConversionFor(definition, position, "Integer")
				if found != hasConversion || found && got != want {
					t.Errorf("Integer conversion at %d = (%+v, %t), want (%+v, %t)", position, got, found, want, hasConversion)
				}
			}
		})
	}
}
