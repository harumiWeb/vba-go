Option Explicit
Public Function TrimField(ByVal value As String) As String
TrimField = Trim$(value)
End Function
Public Function SecondTrimmedField(ByVal row As String) As String
Dim fields As Variant
fields = Split(row, ",")
SecondTrimmedField = Trim$(fields(1))
End Function
Public Function MissingTrimmedField(ByVal row As String) As String
Dim fields As Variant
fields = Split(row, ",")
MissingTrimmedField = Trim$(fields(1))
End Function
Public Function ExistingLeft(ByVal value As String) As String
ExistingLeft = Left$(value, 2)
End Function
Public Function ExistingRight(ByVal value As String) As String
ExistingRight = Right$(value, 2)
End Function
