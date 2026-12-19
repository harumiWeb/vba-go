Option Explicit
Public Function Main(ByVal row As String) As Long
    Dim i As Long
    Dim mark As String
    Dim total As Long
    For i = 1 To Len(row)
        mark = Mid$(row, i, 1)
        If mark = "L" Then
            total = total + 1
        ElseIf mark = "A" Then
            total = total + 3
        ElseIf mark <> "P" Then
            Main = 0 - 1
            Exit Function
        End If
    Next i
    Main = total
End Function
