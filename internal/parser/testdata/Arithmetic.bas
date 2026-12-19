Attribute VB_Name = "Arithmetic"
Option Explicit

Private Const Increment As Long = 2

Public Sub Main()
    Dim result As Long
    result = Add(3, Increment)
    Call Record(result)
End Sub

Private Sub Record(ByVal value As Long)
    Dim message As String
    message = "結果😀"
End Sub

Public Function Add(ByVal left As Long, ByVal right As Long) As Long
    Add = left + right
End Function
