Option Explicit

Sub Main()
    Dim x As Long
    x = Calculate(x)
End Sub

Function Calculate(ByRef a As Long) As Long
    Calculate = a * 10
End Function
