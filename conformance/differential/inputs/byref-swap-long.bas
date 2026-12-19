Option Explicit

Public Function Exchange(ByVal n As Long) As Long
    Dim leftValue As Long
    Dim rightValue As Long
    leftValue = n
    rightValue = 9
    Call Swap(second:=rightValue, first:=leftValue)
    Exchange = leftValue * 100 + rightValue
End Function

Private Sub Swap(ByRef first As Long, ByRef second As Long)
    Dim temporary As Long
    temporary = first
    first = second
    second = temporary
End Sub

Public Function AliasTwice(ByVal n As Long) As Long
    Dim value As Long
    value = n
    Call IncrementBoth(first:=value, second:=value)
    AliasTwice = value
End Function

Private Sub IncrementBoth(ByRef first As Long, ByRef second As Long)
    first = first + 1
    second = second + 1
End Sub
