Option Explicit
Public Function AccountKey(ByVal raw As String) As String
    AccountKey = "acct:" & LCase$(Trim$(raw))
End Function
