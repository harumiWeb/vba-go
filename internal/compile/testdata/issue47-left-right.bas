Option Explicit
Public Function Main(ByVal row As String) As String
    Main = Left$(row, 3) & Right$(row, 4)
End Function
