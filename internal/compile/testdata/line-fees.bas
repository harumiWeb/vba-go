Option Explicit
Public Function LineFees(ByVal amounts As Variant, ByVal rate As Double) As Double
    Dim i As Long
    Dim fees As Double
    For i = LBound(amounts) To UBound(amounts)
        If IsNumeric(amounts(i)) Then
            fees = fees + Round(CDbl(amounts(i)) * rate, 2)
        End If
    Next i
    LineFees = fees
End Function
