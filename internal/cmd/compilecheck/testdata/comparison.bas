Option Explicit
' Numeric comparisons are static facts; both branches remain checked.
Sub Work()
    Dim a As Long
    Dim b As Long
    Dim flag As Boolean
    flag = a + 2 * 3 < b - 1
    If ((a >= 1)) Then
        flag = 1 = 1
    Else
        flag = a <> b
    End If
End Sub
