Option Explicit
Public Function Probe(ByVal mode As Long) As Long
Dim value As Variant
Dim zeroValue As Long
If mode = 0 Then
Probe = VarType(value)
Exit Function
End If
If mode = 1 Then
value = ""
Else
zeroValue = 0
value = zeroValue
End If
Probe = VarType(value)
End Function
