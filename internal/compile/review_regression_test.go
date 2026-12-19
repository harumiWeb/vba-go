package compile

import (
	"strings"
	"testing"
)

// MS-VBAL 3.2.2 and 3.3.1 put the following physical line inside a
// continued comment. The pinned grammar does not preserve that boundary.
// Until supported, no declaration or binding may be proved through it.
func TestReviewR1ContinuedComments(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, comment := range []string{"' comment _", "Rem comment _", "rEm comment\t_", "' comment\u3000_"} {
			for _, text := range []string{
				body(comment + "\nDim x As Long\nX = 1\n"),
				body(comment + "\nDim x As Long\nDim X As Long\nX = 1\n"),
				body("Dim x As Long\n" + comment + "\nDim X As Long\nX = 1\n"),
				body("Dim x As Long\nx = 1 " + comment + "\nDim X As Long\n"),
				// A continuation can consume an End Sub or a Sub header, so
				// normalizing only the grammar's alleged body is not safe.
				"Option Explicit\nSub Calculate()\n" + comment + "\nEnd Sub\nSub Other()\nDim x As Long\nDim X As Long\nEnd Sub\n",
				"Option Explicit\n" + comment + "\nSub Calculate()\nDim x As Long\nDim X As Long\nEnd Sub\n",
				comment + "\nOption Explicit\nOption Explicit\nSub Calculate()\nEnd Sub\n",
				"Option Explicit\nSub Calculate()\nEnd Sub " + comment + "\nSub Other()\nDim x As Long\nDim X As Long\nEnd Sub\n",
			} {
				text = strings.ReplaceAll(text, "\n", nl)
				t.Run(text, func(t *testing.T) {
					r := checked(t, text)
					if len(r.Assignments) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
						t.Fatalf("continued-comment boundary was trusted: assignments=%d violations=%v gaps=%v", len(r.Assignments), codes(r), gapCodes(r))
					}
				})
			}
		}
	}
}

func TestReviewR1OrdinaryComments(t *testing.T) {
	for _, comment := range []string{"' comment", "Rem comment", "rEm comment", "' comment_", "' comment _ ", "' comment _\t", "' _ remains text", "' Next Long If", "' text with a quote \" _ remains text"} {
		r := checked(t, body(comment+"\nDim amount As Long\nAMOUNT = 1\n"))
		if len(r.Assignments) != 1 || len(r.Violations) != 0 || len(r.Gaps) != 0 {
			t.Fatalf("ordinary comment %q changed: %+v", comment, r)
		}
	}
	// A non-comment string ending with whitespace/underscore is unsupported
	// syntax, but must not erase an independent, genuine duplicate pair.
	r := checked(t, body("Dim x As Long\nDim X As Long\nx = \"comment _\"\n"))
	if len(r.Violations) != 1 {
		t.Fatalf("string was treated as comment: %+v", r)
	}
}

// MS-VBAL 3.3.5.2 excludes every reserved-identifier category from
// IDENTIFIER. 5.2.3.1.1 requires IDENTIFIER for an untyped local name;
// 5.3.1.3 uses IDENTIFIER or special prefixed forms for a Sub name.
// Reserved-name expressions and FOREIGN-NAME need other rules (5.6.10,
// 3.3.5.3), so the first slice keeps them incomplete rather than banning
// all reserved spellings in every VBA context.
func TestReviewR2IdentifierEligibility(t *testing.T) {
	for _, name := range []string{
		"Next", "nExT", "If", "Long", // reported examples / case folding
		"As", "And", "Abs", "Array", "True", "Rem", "VB_Name", "Decimal", // other reserved categories
		"[Next]", "[value]", "value%", // unimplemented forms, not ordinary IDENTIFIER
	} {
		cases := []string{
			"Option Explicit\nSub " + name + "()\nEnd Sub\n",
			body("Dim " + name + " As Long\n" + name + " = 1\n"),
			body("Dim " + name + " As Long\nDim " + name + " As Long\n"),
		}
		// Rem followed by whitespace begins a comment (5.4.1.2), not a
		// simple-name assignment. It is covered by the ordinary-comment controls.
		if name != "Rem" {
			cases = append(cases, body("Dim value As Long\n"+name+" = 1\n"))
		}
		for _, text := range cases {
			t.Run(text, func(t *testing.T) {
				r := checked(t, text)
				if len(r.Assignments) != 0 || len(r.Violations) != 0 || len(r.Gaps) == 0 {
					t.Fatalf("non-ordinary name was trusted: assignments=%d violations=%v gaps=%v", len(r.Assignments), codes(r), gapCodes(r))
				}
			})
		}
	}
}

func TestReviewR2OrdinaryNamesAndContext(t *testing.T) {
	for _, name := range []string{"nextValue", "IfThen", "Long_1", "amount", "Object"} {
		// Object is explicitly not a reserved-identifier in MS-VBAL 3.3.5.3.
		r := checked(t, "Option Explicit\nSub "+name+"()\nDim "+name+" As Long\n"+strings.ToUpper(name)+" = 1\nEnd Sub\n")
		if len(r.Assignments) != 1 || len(r.Violations) != 0 || len(r.Gaps) != 0 {
			t.Fatalf("ordinary name %q changed: %+v", name, r)
		}
	}
	// Project/module names have SHOULD NOT rules, not the IDENTIFIER
	// requirement applied to the declaration contexts above (4.1, 4.2).
	in := input(body("Dim value As Long\nvalue = 1\n"))
	in.ProjectName = "Next"
	in.ModuleName = "Long"
	r, err := Check(in)
	if err != nil || len(r.Assignments) != 1 || len(r.Violations) != 0 || len(r.Gaps) != 0 {
		t.Fatalf("metadata-name policy expanded: %+v %v", r, err)
	}
}
