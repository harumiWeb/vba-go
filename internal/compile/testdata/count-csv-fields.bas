Option Explicit

Public Function CountCSVFields(ByVal row As String) As Long
    Dim i As Long
    Dim count As Long
    Dim state As Long
    Dim part As String
    Dim following As String
    Dim quoteFlag As Long
    Dim commaFlag As Long
    Dim nextQuoteFlag As Long
    Dim startState As Long
    Dim plainState As Long
    Dim quotedState As Long
    Dim closedState As Long
    Dim invalidState As Long
    Dim skipState As Long

    count = 1
    For i = 1 To Len(row)
        part = Mid$(row, i, 1)
        following = Mid$(row, i + 1, 1)
        quoteFlag = 0
        If part = """" Then
            quoteFlag = 1
        End If
        commaFlag = 0
        If part = "," Then
            commaFlag = 1
        End If
        nextQuoteFlag = 0
        If following = """" Then
            nextQuoteFlag = 1
        End If

        startState = 0
        If state = 0 Then
            startState = 1
        End If
        plainState = 0
        If state = 1 Then
            plainState = 1
        End If
        quotedState = 0
        If state = 2 Then
            quotedState = 1
        End If
        closedState = 0
        If state = 3 Then
            closedState = 1
        End If
        invalidState = 0
        If state = 4 Then
            invalidState = 1
        End If
        skipState = 0
        If state = 5 Then
            skipState = 1
        End If

        count = count + commaFlag * (startState + plainState + closedState)
        state = startState*quoteFlag*2 + startState*(1-quoteFlag)*(1-commaFlag) + plainState*quoteFlag*4 + plainState*(1-quoteFlag)*(1-commaFlag) + quotedState*(1-quoteFlag)*2 + quotedState*quoteFlag*nextQuoteFlag*5 + quotedState*quoteFlag*(1-nextQuoteFlag)*3 + closedState*(1-commaFlag)*4 + invalidState*4 + skipState*2
    Next i

    invalidState = 0
    If state = 2 Then
        invalidState = 1
    End If
    If state = 4 Then
        invalidState = 1
    End If
    count = count - invalidState*(count+1)
    CountCSVFields = count
End Function
