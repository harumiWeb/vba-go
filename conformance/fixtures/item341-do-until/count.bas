Option Explicit
Public Function CountUntil(ByVal limit As Long) As Long
Dim i As Long
Do Until i >= limit
i = i + 1
Loop
CountUntil = i
End Function
