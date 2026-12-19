Option Explicit

Public Function Main(ByVal n As Long) As Long
    If IsZero(n) Or IsPositive(n) Then
        Main = 1
    Else
        Main = 0
    End If
End Function

Public Function InlineCheck(ByVal n As Long) As Long
    If n = 0 Or n > 0 Then
        InlineCheck = 1
    Else
        InlineCheck = 0
    End If
End Function

Public Function DirectCheck(ByVal n As Long) As Long
    If IsNonnegative(n) Then
        DirectCheck = 1
    Else
        DirectCheck = 0
    End If
End Function

Public Function BooleanResult() As Boolean
    Dim n As Long
    n = 0
    BooleanResult = Not IsPositive(n) And (IsZero(n) Or False)
End Function

Public Function StringCheck(ByVal row As String) As Long
    If Not BlankField(row) And (BlankField("  ") Or False) Then
        StringCheck = 1
    Else
        StringCheck = 0
    End If
End Function

Private Function IsZero(ByVal n As Long) As Boolean
    IsZero = (n = 0)
End Function

Private Function IsPositive(ByVal n As Long) As Boolean
    IsPositive = (n > 0)
End Function

Private Function IsNonnegative(ByVal n As Long) As Boolean
    IsNonnegative = n = 0 Or n > 0
End Function

Private Function BlankField(ByVal token As String) As Boolean
    BlankField = Len(Trim$(token)) = 0
End Function
