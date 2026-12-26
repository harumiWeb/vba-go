Option Explicit
Public Function Main(ByVal row As String) As Long
Dim width As Long
width = WidthOf(LTrim$(row))
Main = WidthOf(RTrim$(row))
End Function
Private Function WidthOf(ByVal token As String) As Long
WidthOf = Len(token)
End Function
