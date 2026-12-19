Option Explicit
Public Function CharacterCodeAt(ByVal row As String, ByVal position As Long) As Long
CharacterCodeAt = CharacterCode(row, position)
End Function
Private Function CharacterCode(ByVal row As String, ByVal position As Long) As Long
CharacterCode = Len(Mid$(row, position, 1))
End Function
