Option Explicit
Public Function Main(ByVal x As Long, ByVal y As Long) As Long
    Dim z As Long
    z = x + y
    Main = Encode3(third:=z, second:=y, first:=x)
End Function
Private Function Encode3(ByVal first As Long, ByVal second As Long, ByVal third As Long) As Long
    Encode3 = first * 100 + second * 10 + third
End Function
