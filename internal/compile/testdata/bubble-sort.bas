Option Explicit
Public Function BubbleSort(ByVal mode As Long) As Long
Dim values(0 To 4) As Long
Dim i As Long
Dim j As Long
values(0) = 4
values(1) = 1
values(2) = 5
values(3) = 2
values(4) = 3
If mode = 1 Then
values(0) = 1
values(1) = 2
values(2) = 3
values(3) = 4
values(4) = 5
End If
If mode = 2 Then
values(0) = 3
values(1) = 1
values(2) = 3
values(3) = 2
values(4) = 1
End If
For i = 0 To 3
For j = i + 1 To 4
If values(i) > values(j) Then
Call Swap(rightValue:=values(j), leftValue:=values(i))
End If
Next j
Next i
BubbleSort = values(0) * 10000 + values(1) * 1000 + values(2) * 100 + values(3) * 10 + values(4)
End Function
Private Sub Swap(ByRef leftValue As Long, ByRef rightValue As Long)
Dim temporary As Long
temporary = leftValue
leftValue = rightValue
rightValue = temporary
End Sub
