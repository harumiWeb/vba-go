Option Explicit
Public Function Warehouse(ByVal row As String) As Long
    Dim items As Variant
    Dim i As Long
    Dim total As Long
    Dim sku As String
    items = Split(row, ",")
    For i = LBound(items) To UBound(items)
        sku = items(i)
        If sku = "BOX" Then
            Call AddBox(total)
        End If
        If sku = "EA" Then
            Call AddEach(total)
        End If
    Next i
    Warehouse = total
End Function

Private Sub AddBox(ByRef units As Long)
    units = units + 6
End Sub

Private Sub AddEach(ByRef units As Long)
    units = units + 1
End Sub
