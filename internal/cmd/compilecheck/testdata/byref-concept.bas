Option Explicit

Sub Main()
    Dim x As Long
    x = Calculate(10, 20)
    y = x * 2
End Sub

Function Calculate(a As Long) As Long
    Calculate = a * 10
End Function
