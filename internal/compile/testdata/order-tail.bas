Public Function OrderTail(ByVal raw As String) As String
    OrderTail = UCase$(Right$(Trim$(raw), 3))
End Function
