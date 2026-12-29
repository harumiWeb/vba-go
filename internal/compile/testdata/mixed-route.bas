Public Function MixedRoute(ByVal raw As String) As String
    Dim code As String
    code = Trim$(raw)
    MixedRoute = LCase$(Left$(code, 2)) & "-" & UCase$(Right$(code, 3))
End Function
