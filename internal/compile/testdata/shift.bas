Option Explicit
Public Function Pay(ByVal minutes As Long) As Long
    If Extra(minutes) Then
        Pay = (minutes - 480) * 2
    Else
        Pay = 0
    End If
End Function
Private Function Extra(ByVal n As Long) As Boolean
    Extra = n > 480
End Function
