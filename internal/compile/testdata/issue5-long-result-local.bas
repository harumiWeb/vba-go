Option Explicit
Public Function Balance(ByVal row As String, ByVal n As Long) As Long
Dim delta As Long
Balance = n
delta = 10 - Balance
Balance = delta
End Function
