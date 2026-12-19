Option Explicit
Sub Main()
Dim result As Long
result = Calculate(1)
result = Calculate(second:=2, first:=1)
End Sub
Function Calculate(ByVal first As Long, Optional ByVal second As Long = 7) As Long
Calculate = second
End Function
