Option Explicit
Public Function Main(ByVal row As String) As String
    Main = CleanField(row)
End Function
Private Function CleanField(ByVal token As String) As String
    CleanField = Trim$(token)
End Function
Public Function Inline(ByVal row As String) As String
    Inline = Trim$(row)
End Function
Public Function Nested(ByVal row As String) As String
    Nested = Relay(row)
End Function
Private Function Relay(ByVal token As String) As String
    Relay = CleanField(CleanField(token))
End Function
Public Function Named(ByVal row As String) As String
    Named = CleanField(token:=row)
End Function
Public Function KeepCaller(ByVal row As String) As String
    Dim result As String
    result = ReplaceValue(row)
    KeepCaller = result & "|" & row
End Function
Private Function ReplaceValue(ByVal token As String) As String
    token = "changed"
    ReplaceValue = token
End Function
Public Function DefaultResult(ByVal row As String) As String
    DefaultResult = NoResult(row)
End Function
Private Function NoResult(ByVal token As String) As String
End Function
Public Function Repeated(ByVal row As String) As String
    Repeated = CleanField(" A ") & "|" & CleanField(" B ")
End Function
