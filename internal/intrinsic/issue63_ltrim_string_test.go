package intrinsic

import "testing"

func TestIssue63LTrimStringIsAppendedAndTyped(t *testing.T) {
	definition, ok := Lookup("lTrIm$")
	if !ok || definition.ID != 15 || LTrimString != 15 || definition.Name != "LTrim$" || definition.Arity != 1 || definition.MinimumArity != 0 || definition.Result != StringType || definition.RuntimeOnly {
		t.Fatalf("LTrim$ definition = %+v, found=%t, ID=%d; want appended ID 15, String(String), exact arity", definition, ok, LTrimString)
	}
	argument := definition.Arguments[0]
	if argument.DeclaredTypeLen != 1 || argument.DeclaredTypes[0] != StringType || argument.RuntimeKindLen != 1 || argument.RuntimeKinds[0] != StringType || argument.ConversionLen != 0 {
		t.Fatalf("LTrim$ argument metadata = %+v; want String with no conversion", argument)
	}
	if _, ok := Lookup("LTrim"); ok {
		t.Fatal("dollarless LTrim alias resolved")
	}
}
