Option Explicit
Sub Main()
    Dim value As Long
    Dim result As Long
    value = 1
    result = Calculate(value)
End Sub
Function Calculate(amount As Long) As Long
    Calculate = amount * 10
End Function
