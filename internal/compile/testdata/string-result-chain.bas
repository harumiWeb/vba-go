Option Explicit
Public Function TagRow(ByVal row As String) As String
Dim part As String
part = Trim$(row)
TagRow = Trim$(row)
TagRow = "[" & TagRow & "]"
End Function
