Option Explicit
' 日本語😀 consumer
Sub Entry()
Dim x As Long
Dim b As Boolean
Dim i As Long
pRoViDeR.ToTaL = 1
x = Provider.total
Provider.total = Provider.total + (x * 2)
b = Provider.total > 0
If Provider.total > 0 Then
Provider.total = x
End If
For i = Provider.total To Provider.total + 2
Provider.total = Provider.Value(1)
Next i
Call Provider.Work
End Sub
