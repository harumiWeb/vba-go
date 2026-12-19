Option Explicit

Public Function Fibonacci(ByVal n As Long) As Long
If n <= 1 Then
Fibonacci = n
Exit Function
End If
Fibonacci = Fibonacci(n - 1) + Fibonacci(n - 2)
End Function
