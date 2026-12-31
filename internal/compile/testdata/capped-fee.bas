Option Explicit
Public Function CappedFee(ByVal amount As Double, ByVal rate As Double) As Double
    If amount > rate Then
        CappedFee = rate
    Else
        CappedFee = amount
    End If
End Function
