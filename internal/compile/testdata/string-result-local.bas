Option Explicit
Public Function Main(ByVal row As String) As String
Dim part As String
Main = Trim$(row)
part = Main & "!"
Main = "reset"
Main = part
End Function
