Option Explicit
Public Function RowGap(ByVal row As String, ByVal n As Long) As Long
RowGap = GapFor(QuOtA:=n, ToKeN:=row)
End Function
Private Function GapFor(ByVal token As String, ByVal quota As Long) As Long
GapFor = quota - Len(token)
End Function
