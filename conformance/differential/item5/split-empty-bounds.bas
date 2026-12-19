Option Explicit

' Frozen probes for Issue 5. Each public function is invoked independently.
' Empty and unallocated arrays are intentionally queried without error handling.

Public Function EmptySplitLBound(ByVal inputText As String) As Long
    Dim parts As Variant
    parts = Split(inputText, ",")
    EmptySplitLBound = LBound(parts)
End Function

Public Function EmptySplitUBound(ByVal inputText As String) As Long
    Dim parts As Variant
    parts = Split(inputText, ",")
    EmptySplitUBound = UBound(parts)
End Function

Public Function EmptySplitLoopCount(ByVal inputText As String) As Long
    Dim parts As Variant
    Dim index As Long
    Dim count As Long
    parts = Split(inputText, ",")
    For index = LBound(parts) To UBound(parts)
        count = count + 1
    Next index
    EmptySplitLoopCount = count
End Function

Public Function NonemptySplitLBound(ByVal inputText As String) As Long
    Dim parts As Variant
    parts = Split(inputText, ",")
    NonemptySplitLBound = LBound(parts)
End Function

Public Function NonemptySplitUBound(ByVal inputText As String) As Long
    Dim parts As Variant
    parts = Split(inputText, ",")
    NonemptySplitUBound = UBound(parts)
End Function

Public Function NonemptySplitLoopCount(ByVal inputText As String) As Long
    Dim parts As Variant
    Dim index As Long
    Dim count As Long
    parts = Split(inputText, ",")
    For index = LBound(parts) To UBound(parts)
        count = count + 1
    Next index
    NonemptySplitLoopCount = count
End Function

Public Function UnallocatedLBound(ByVal unused As String) As Long
    Dim parts() As String
    UnallocatedLBound = LBound(parts)
End Function

Public Function UnallocatedUBound(ByVal unused As String) As Long
    Dim parts() As String
    UnallocatedUBound = UBound(parts)
End Function
