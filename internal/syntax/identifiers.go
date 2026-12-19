package syntax

import "strings"

// IsLatinName checks the first slice's supported name spelling, without imposing
// IDENTIFIER's reserved-word exclusions on project/module metadata names.
func IsLatinName(name string) bool {
	return len(name) <= 255 && HasLatinNameSpelling(name)
}

// HasLatinNameSpelling establishes only the ASCII character sequence of a
// Latin name, without the first slice's length gate. It is length evidence,
// not permission to bind or compare a name outside IsLatinName's scope.
func HasLatinNameSpelling(name string) bool {
	if name == "" {
		return false
	}
	for i, c := range []byte(name) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && (c >= '0' && c <= '9' || c == '_') {
			continue
		}
		return false
	}
	return true
}

// IsPlainIdentifier checks the supported Latin subset of MS-VBAL 3.3.5.2
// IDENTIFIER. A false result is not a universal VBA name prohibition: FOREIGN-NAME,
// TYPED-NAME, reserved-name expressions, prefixed procedure names and unrestricted
// member names require their own contexts and remain outside this slice.
func IsPlainIdentifier(name string) bool {
	if !IsLatinName(name) {
		return false
	}
	for reserved := range strings.FieldsSeq(reservedIdentifiers) {
		if strings.EqualFold(name, reserved) {
			return false
		}
	}
	return true
}

// MS-VBAL revision 3.0 (2026-08-18), 3.3.5.2: all ten constituent
// reserved-identifier categories, in specification order. Repeated entries
// reflect overlapping categories. Object is explicitly NOT reserved (3.3.5.3).
// Typographical trailing blanks inside a few quoted spec entries are trimmed:
// this conservative exclusion only prevents normalization, never proves an error.
const reservedIdentifiers = `
Call Case Close Const Declare DefBool DefByte DefCur DefDate DefDbl DefInt DefLng
DefLngLng DefLngPtr DefObj DefSng DefStr DefVar Dim Do Else ElseIf End EndIf Enum
Erase Event Exit For Friend Function Get Global GoSub GoTo If Implements Input
Let Lock Loop LSet Next On Open Option Print Private Public Put RaiseEvent ReDim
Resume Return RSet Seek Select Set Static Stop Sub Type Unlock Wend While With Write

Any As ByRef ByVal Case Each Else In New Shared Until WithEvents Write Optional
ParamArray Preserve Spc Tab Then To

AddressOf And Eqv Imp Is Like New Mod Not Or TypeOf Xor

Array Circle Input InputB LBound Scale UBound

Boolean Byte Currency Date Double Integer Long LongLong LongPtr Single String Variant

Abs CBool CByte CCur CDate CDbl CDec CInt CLng CLngLng CLngPtr CSng CStr CVar CVErr
Date Debug DoEvents Fix Int Len LenB Me PSet Scale Sgn String

True False Nothing Empty Null

Rem

Attribute LINEINPUT VB_Base VB_Control VB_Creatable VB_Customizable VB_Description
VB_Exposed VB_Ext_KEY VB_GlobalNameSpace VB_HelpID VB_Invoke_Func VB_Invoke_Property
VB_Invoke_PropertyPut VB_Invoke_PropertyPutRef VB_MemberFlags VB_Name VB_PredeclaredId
VB_ProcData VB_TemplateDerived VB_UserMemId VB_VarDescription VB_VarHelpID
VB_VarMemberFlags VB_VarProcData VB_VarUserMemId

CDecl Decimal DefDec
`
