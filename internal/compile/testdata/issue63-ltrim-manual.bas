Option Explicit
Public Function Main(ByVal line As String) As String
    Dim i As Long
    For i = 1 To Len(line)
        If Mid$(line, i, 1) <> " " Then
            Main = Mid$(line, i)
            Exit Function
        End If
    Next i
    Main = ""
End Function
