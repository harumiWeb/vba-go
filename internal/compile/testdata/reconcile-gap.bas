Option Explicit
Public Function ReconcileGap(ByVal paid As Double, ByVal due As Double) As Double
    If paid > due Then
        ReconcileGap = paid - due
    Else
        ReconcileGap = due - paid
    End If
End Function
