Option Explicit

Sub Entry()
Dim result As Long
Dim value As Long
result = Collect()
result = Collect(1, value, 3)
result = WithFirst(1)
result = WithFirst(1, value, 3)
End Sub

Function Collect(ParamArray rest() As Variant) As Long
Collect = 7
End Function

Function WithFirst(ByVal first As Long, ParamArray rest() As Variant) As Long
WithFirst = first
End Function
