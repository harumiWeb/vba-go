Option Explicit
Public Function Probe(ByVal unused As Long) As Long
Dim value As Variant
value = "1.25"
If IsNumeric(value) Then
Probe = 1
Else
Probe = 0
End If
End Function
