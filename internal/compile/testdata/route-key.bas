Public Function RouteKey(ByVal raw As String) As String
    Dim code As String
    code = Trim$(raw)
    RouteKey = UCase$(Left$(code, 2) & "-" & Right$(code, 3))
End Function
