package intrinsic

import "testing"

func TestIssue48TrimStringSignatureIsAppendOnlyAndTyped(t *testing.T) {
	definition, ok := Lookup("tRiM$")
	if !ok || definition.ID != 12 || TrimString != 12 || definition.Name != "Trim$" || definition.Arity != 1 || definition.MinimumArity != 0 || definition.Result != StringType || definition.RuntimeOnly {
		t.Fatalf("Trim$ definition = %+v, found=%t, ID=%d; want ID 12, String(String), exact arity", definition, ok, TrimString)
	}
	argument := definition.Arguments[0]
	if argument.DeclaredTypeLen != 1 || argument.DeclaredTypes[0] != StringType || argument.RuntimeKindLen != 1 || argument.RuntimeKinds[0] != StringType || argument.ConversionLen != 0 {
		t.Fatalf("Trim$ argument metadata = %+v; want String with no conversion", argument)
	}
	if _, ok := Lookup("Trim"); ok {
		t.Fatal("Trim alias resolved; only Trim$ is in this execution slice")
	}
	rtrim, ok := Lookup("rTrIm$")
	if !ok || rtrim.ID != 14 || RTrimString != 14 || rtrim.Name != "RTrim$" || rtrim.Arity != 1 || rtrim.MinimumArity != 0 || rtrim.Result != StringType || rtrim.RuntimeOnly {
		t.Fatalf("RTrim$ definition = %+v, found=%t, ID=%d; want appended ID 14, String(String), exact arity", rtrim, ok, RTrimString)
	}
	rtrimArgument := rtrim.Arguments[0]
	if rtrimArgument.DeclaredTypeLen != 1 || rtrimArgument.DeclaredTypes[0] != StringType || rtrimArgument.RuntimeKindLen != 1 || rtrimArgument.RuntimeKinds[0] != StringType || rtrimArgument.ConversionLen != 0 {
		t.Fatalf("RTrim$ argument metadata = %+v; want String with no conversion", rtrimArgument)
	}
}
