Option Explicit
Public Function Weight(ByVal code As String) As Long
    Weight = Points(code)
End Function
Private Function Points(ByVal token As String) As Long
    Points = Len(token)
End Function
