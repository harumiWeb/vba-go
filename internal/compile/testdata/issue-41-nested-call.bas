Option Explicit
Public Function Main(ByVal n As Long) As Long
    Main = More(Calc(n))
End Function
Private Function Calc(ByVal n As Long) As Long
    Calc = n + 1
End Function
Private Function More(ByVal n As Long) As Long
    More = n * 2
End Function
