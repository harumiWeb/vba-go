Option Explicit

Public Function SumCSV(ByVal row As String) As Double
    Dim fields As Variant
    Dim total As Double
    Dim i As Long
    fields = Split(row, ",")
    For i = LBound(fields) To UBound(fields)
        If IsNumeric(fields(i)) Then
            total = total + CDbl(fields(i))
        End If
    Next i
    SumCSV = total
End Function
