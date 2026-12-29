package intrinsic

import "testing"

func TestRegistryContainsOnlySupportedCallShapes(t *testing.T) {
	if Invalid != 0 || Len != 1 || MidString != 2 || VarType != 3 || IsNumeric != 4 || CDbl != 5 || LBound != 6 || UBound != 7 || Split != 8 || CVar != 9 || LeftString != 10 || RightString != 11 || TrimString != 12 || MidStringToEnd != 13 || RTrimString != 14 || LTrimString != 15 || UCaseString != 16 {
		t.Fatalf("intrinsic IDs changed: Len=%d Mid$=%d VarType=%d IsNumeric=%d CDbl=%d LBound=%d UBound=%d Split=%d CVar=%d Left$=%d Right$=%d", Len, MidString, VarType, IsNumeric, CDbl, LBound, UBound, Split, CVar, LeftString, RightString)
	}
	for _, tc := range []struct {
		name        string
		id          ID
		arguments   [][]string
		result      string
		runtimeOnly bool
	}{
		{"lEn", Len, [][]string{{"String"}}, "Long", false},
		{"MID$", MidString, [][]string{{"String"}, {"Integer", "Long"}, {"Integer", "Long"}}, "String", false},
		{"vartype", VarType, [][]string{{"Variant"}}, "Integer", true},
		{"IsNumeric", IsNumeric, [][]string{{"Variant"}}, "Boolean", true},
		{"CDbl", CDbl, [][]string{{"Variant"}}, "Double", true},
		{"Split", Split, [][]string{{"String"}, {"String"}}, "Array", true},
		{"CVar", CVar, [][]string{{"String"}}, "Variant", true},
		{"lEfT$", LeftString, [][]string{{"String"}, {"Integer", "Long"}}, "String", false},
		{"RIGHT$", RightString, [][]string{{"String"}, {"Integer", "Long"}}, "String", false},
		{"Trim$", TrimString, [][]string{{"String"}}, "String", false},
		{"RTrim$", RTrimString, [][]string{{"String"}}, "String", false},
		{"lTrIm$", LTrimString, [][]string{{"String"}}, "String", false},
		{"uCaSe$", UCaseString, [][]string{{"String"}}, "String", false},
	} {
		definition, ok := Lookup(tc.name)
		if !ok || definition.ID != tc.id || definition.Result != DefinitionType(tc.result) || definition.RuntimeOnly != tc.runtimeOnly || int(definition.Arity) != len(tc.arguments) {
			t.Fatalf("Lookup(%q) = %+v, %t", tc.name, definition, ok)
		}
		for position, accepted := range tc.arguments {
			for _, typ := range accepted {
				if !Accepts(definition, position, typ) {
					t.Errorf("%s argument %d must accept %s", tc.name, position, typ)
				}
			}
			if Accepts(definition, position, "Boolean") {
				t.Errorf("%s argument %d unexpectedly accepts Boolean", tc.name, position)
			}
		}
		if _, ok := ByID(tc.id); !ok {
			t.Errorf("ByID(%d) failed", tc.id)
		}
	}
	if _, ok := Lookup("Mid"); ok {
		t.Fatal("unsupported Mid alias resolved")
	}
	if _, ok := Lookup("Left"); ok {
		t.Fatal("unsupported Left alias resolved")
	}
	if _, ok := Lookup("Right"); ok {
		t.Fatal("unsupported Right alias resolved")
	}
}

func TestMidOmittedLengthHasAppendedPrivateID(t *testing.T) {
	three, ok := Lookup("mId$")
	if !ok || three.ID != MidString || three.Arity != 3 {
		t.Fatalf("Lookup keeps the original three-argument Mid$ definition: %+v, %t", three, ok)
	}
	two, ok := ByID(MidStringToEnd)
	if !ok || two.ID != MidStringToEnd || two.Name != "Mid$" || two.Arity != 2 || two.Result != StringType || two.RuntimeOnly {
		t.Fatalf("ByID omitted-Length definition = %+v, %t", two, ok)
	}
	if !Accepts(two, 0, "String") || !Accepts(two, 1, "Integer") || !Accepts(two, 1, "Long") || Accepts(two, 2, "Long") {
		t.Fatalf("unexpected omitted-Length signature: %+v", two)
	}
	if conversion, ok := ConversionFor(two, 1, "Integer"); !ok || conversion != (Conversion{From: IntegerType, To: LongType}) {
		t.Fatalf("Integer start conversion = %+v, %t", conversion, ok)
	}
}

func TestRoundDoubleTwoPlacesSignature(t *testing.T) {
	if _, ok := Lookup("rOuNd"); ok {
		t.Fatal("Round visible in the general intrinsic catalog")
	}
	definition, ok := ByID(RoundDoubleTwoPlaces)
	if !ok || definition.ID != 17 || definition.Name != "Round" || definition.Arity != 2 ||
		definition.MinimumArity != 0 || definition.Result != DoubleType || !definition.RuntimeOnly {
		t.Fatalf("Round definition: %+v, %t", definition, ok)
	}
	if !Accepts(definition, 0, "Double") || !AcceptsKind(definition, 0, "Double") ||
		!Accepts(definition, 1, "Integer") || !AcceptsKind(definition, 1, "Long") ||
		Accepts(definition, 1, "Long") || AcceptsKind(definition, 1, "Integer") {
		t.Fatalf("Round argument signature: %+v", definition.Arguments)
	}
	if conversion, ok := ConversionFor(definition, 1, "Integer"); !ok || conversion != (Conversion{From: IntegerType, To: LongType}) {
		t.Fatalf("Round argument conversion: %+v, %t", conversion, ok)
	}
}
