Option Explicit
Public Function Normalize(ByVal row As String) As String
Normalize = Trim$(row)
Normalize = Normalize & "!"
End Function
