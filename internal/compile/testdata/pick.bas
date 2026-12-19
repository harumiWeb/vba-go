Option Explicit
Public Function Pick(ByVal row As String) As Long
    Dim items As Variant
    Dim i As Long
    Dim total As Long
    Dim sku As String
    items = Split(row, ",")
    For i = LBound(items) To UBound(items)
        sku = items(i)
        total = total + PackSize(sku)
    Next i
    Pick = total
End Function
Private Function PackSize(ByVal sku As String) As Long
    If sku = "BOX" Then
        PackSize = 6
    ElseIf sku = "EA" Then
        PackSize = 1
    End If
End Function
