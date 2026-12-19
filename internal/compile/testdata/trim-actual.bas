Option Explicit
Public Function Main(ByVal row As String) As Long
Main = WidthOf(Trim$(row))
End Function
Private Function WidthOf(ByVal token As String) As Long
WidthOf = Len(token)
End Function
