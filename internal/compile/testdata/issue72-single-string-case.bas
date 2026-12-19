Option Explicit
Public Function Score(ByVal row As String) As Long
Dim mark As String
mark = Trim$(row)
Select Case mark
Case "A"
Score = 3
Case Else
Score = 7
End Select
End Function
