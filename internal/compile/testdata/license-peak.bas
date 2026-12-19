Option Explicit
Public Function Peak(ByVal events As String, ByVal capacity As Long) As Long
    Dim i As Long
    Dim active As Long
    Dim high As Long
    Dim mark As String
    If capacity < 0 Then
        Peak = 0 - 3
        Exit Function
    End If
    For i = 1 To Len(events)
        mark = Mid$(events, i, 1)
        active = active + Delta(mark)
        If active < 0 Then
            Peak = 0 - 1
            Exit Function
        End If
        If active > capacity Then
            Peak = 0 - 2
            Exit Function
        End If
        If active > high Then
            high = active
        End If
    Next i
    Peak = high
End Function
Private Function Delta(ByVal mark As String) As Long
    If mark = "+" Then
        Delta = 1
    ElseIf mark = "-" Then
        Delta = 0 - 1
    Else
        Delta = 0
    End If
End Function
