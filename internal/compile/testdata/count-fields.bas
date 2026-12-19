Option Explicit

Public Function CountFields(ByVal row As String) As Long
    Dim i As Long
    Dim count As Long
    count = 1
    For i = 1 To Len(row)
        If Mid$(row, i, 1) = "," Then
            count = count + 1
        End If
    Next i
    CountFields = count
End Function
