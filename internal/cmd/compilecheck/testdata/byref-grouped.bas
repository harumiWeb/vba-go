Option Explicit
Sub Main()
    Dim result As Long
    Dim value As Long
    result = Calculate((value))
End Sub
Function Calculate(ByRef amount As Long) As Long
    Calculate = amount
End Function
