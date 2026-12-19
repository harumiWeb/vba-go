Option Explicit

Public Function Payload(ByVal row As String) As String
    Payload = Mid$(row, 4)
End Function

Public Function EmptyPayload(ByVal row As String) As String
    EmptyPayload = Mid$(row, 4)
End Function

Public Function FromFirst(ByVal row As String) As String
    FromFirst = Mid$(row, 1)
End Function

Public Function LastCharacter(ByVal row As String) As String
    LastCharacter = Mid$(row, Len(row))
End Function

Public Function BeyondEnd(ByVal row As String) As String
    BeyondEnd = Mid$(row, Len(row) + 1)
End Function

Public Function BeforeStartZero(ByVal row As String) As String
    BeforeStartZero = Mid$(row, 0)
End Function

Public Function BeforeStartNegative(ByVal row As String) As String
    BeforeStartNegative = Mid$(row, 0 - 1)
End Function

Public Function LongStart(ByVal row As String) As String
    Dim startAt As Long
    startAt = 4
    LongStart = Mid$(row, startAt)
End Function

Public Function ExplicitZero(ByVal row As String) As String
    ExplicitZero = Mid$(row, 4, 0)
End Function

Public Function ThreeArgumentControl(ByVal row As String) As String
    ThreeArgumentControl = Mid$(row, 4, Len(row))
End Function

Public Function Utf16TrailingUnit(ByVal row As String) As String
    Utf16TrailingUnit = Mid$(row, 2)
End Function
