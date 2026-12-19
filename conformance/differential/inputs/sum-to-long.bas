Option Explicit
Public Function SumTo(ByVal n As Long) As Long
    Dim i As Long
    Dim total As Long

    For i = 1 To n
        total = total + i
    Next i

    SumTo = total
End Function
