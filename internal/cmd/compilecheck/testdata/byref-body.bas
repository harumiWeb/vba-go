Option Explicit
Function Calculate(ByRef a As Long) As Long
    Dim x As Long
    a = 1
    x = a
    a = x * 10
    Calculate = a * 10
End Function
