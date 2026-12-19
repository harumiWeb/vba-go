Option Explicit
Public Function Main(ByVal unitPrice As Long, ByVal qty As Long) As Long
    Dim goods As Long
    If unitPrice < 0 Then
        Main = 0
        Exit Function
    ElseIf qty <= 0 Then
        Main = 1
        Exit Function
    End If
    goods = Discounted(Subtotal(unitPrice, qty))
    If Shipping(goods) > 0 Then
        Main = WithFee(goods)
    Else
        Main = goods
    End If
End Function
Private Function Subtotal(ByVal p As Long, ByVal q As Long) As Long
    Subtotal = p * q
End Function
Private Function Shipping(ByVal amount As Long) As Long
    If amount < 5000 Then
        Shipping = 1
    Else
        Shipping = 0
    End If
End Function
Private Function WithFee(ByVal amount As Long, Optional ByVal fee As Long = 500) As Long
    WithFee = amount + fee
End Function
Private Function Discounted(ByVal amount As Long) As Long
    If amount >= 6000 Then
        Discounted = amount - 200
    Else
        Discounted = amount
    End If
End Function
