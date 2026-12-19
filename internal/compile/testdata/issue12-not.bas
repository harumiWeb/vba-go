Option Explicit

Public Function HasNonNumeric(ByVal row As String) As Long
    Dim fields As Variant
    Dim i As Long
    fields = Split(row, ",")
    For i = LBound(fields) To UBound(fields)
        If Not IsNumeric(fields(i)) Then
            HasNonNumeric = 1
        End If
    Next i
End Function
