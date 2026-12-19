Option Explicit
Public Function Count(ByVal limit As Long) As Long
Dim i As Long
Do While i < limit
i = i + 1
Loop
Count = i
End Function
