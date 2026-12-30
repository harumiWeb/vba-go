Public Function RawRoute(ByVal raw As String) As String
    Dim code As String
    code = Trim$(raw)
    RawRoute = Left$(code, 2) & "-" & Right$(code, 3)
End Function
