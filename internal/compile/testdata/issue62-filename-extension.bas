Option Explicit
Public Function Main(ByVal line As String) As String
    Dim i As Long
    For i = Len(line) To 2 Step -1
        If Mid$(line, i, 1) = "." Then
            Main = Mid$(line, i + 1)
            Exit Function
        End If
    Next i
    Main = ""
End Function
