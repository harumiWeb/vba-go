' 日本語😀
Option Explicit
Private total As Long
Dim offset As Long
Sub Main()
total = 1
offset = total
total = total + offset * 2
total = Calculate(total)
End Sub
Function Calculate(ByVal incoming As Long) As Long
Calculate = total + incoming
End Function
