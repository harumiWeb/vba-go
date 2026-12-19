Option Explicit
Public Function RateRow(ByVal row As String) As Long
Select Case row
Case "A"
RateRow = 3
Case Else
RateRow = 7
End Select
End Function
