Option Explicit
Public Function DispatchLabel(ByVal depot As String, ByVal parcel As String) As String
    Dim zone As String
    Dim code As String
    zone = Trim$(depot)
    code = Trim$(parcel)
    DispatchLabel = Left$(zone, 2) & "-" & Right$(code, 3)
End Function
