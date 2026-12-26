Option Explicit
Public Function Main(ByVal row As String, ByVal n As Long) As Long
Main = GapFor(quota:=n, token:="A")
End Function
Private Function GapFor(ByVal token As String, ByVal quota As Long) As Long
GapFor = quota - Len(token)
End Function
