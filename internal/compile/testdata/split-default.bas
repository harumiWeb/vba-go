Option Explicit

Public Function DefaultUpper(ByVal row As String) As Long
    Dim fields As Variant
    fields = Split(row)
    DefaultUpper = UBound(fields)
End Function

Public Function DefaultFirst(ByVal row As String) As String
    Dim fields As Variant
    fields = Split(row)
    DefaultFirst = fields(0)
End Function

Public Function DefaultSecond(ByVal row As String) As String
    Dim fields As Variant
    fields = Split(row)
    DefaultSecond = fields(1)
End Function

Public Function ExplicitSpaceSecond(ByVal row As String) As String
    Dim fields As Variant
    fields = Split(row, " ")
    ExplicitSpaceSecond = fields(1)
End Function

Public Function ExplicitSpaceFirst(ByVal row As String) As String
    Dim fields As Variant
    fields = Split(row, " ")
    ExplicitSpaceFirst = fields(0)
End Function

Public Function ExplicitEmptyFirst(ByVal row As String) As String
    Dim fields As Variant
    fields = Split(row, "")
    ExplicitEmptyFirst = fields(0)
End Function

Public Function CustomUpper(ByVal row As String) As Long
    Dim fields As Variant
    fields = Split(row, ",")
    CustomUpper = UBound(fields)
End Function

Public Function CustomFirst(ByVal row As String) As String
    Dim fields As Variant
    fields = Split(row, ",")
    CustomFirst = fields(0)
End Function
