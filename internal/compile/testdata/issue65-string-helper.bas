Option Explicit
Public Function Main(ByVal row As String) As String
    Main = CleanField(row)
End Function
Private Function CleanField(ByVal token As String) As String
    CleanField = Trim$(token)
End Function
