Option Explicit

Public Function FirstNonNumericField(ByVal row As String) As Long
    Dim fields As Variant
    Dim i As Long
    Dim firstNonNumeric As Long

    firstNonNumeric = 0
    fields = Split(row, ",")
    For i = LBound(fields) To UBound(fields)
        If Not IsNumeric(fields(i)) Then
            firstNonNumeric = i + 1
            Exit For
        End If
    Next i

    FirstNonNumericField = firstNonNumeric
End Function
