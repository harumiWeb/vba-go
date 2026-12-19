Option Explicit

Public Function FirstCSVField(ByVal row As String) As String
    Dim i As Long
    Dim state As Long
    Dim firstPart As String
    Dim part As String
    Dim following As String
    Dim quoteFlag As Long
    Dim commaFlag As Long
    Dim nextQuoteFlag As Long
    Dim startState As Long
    Dim plainState As Long
    Dim quotedState As Long
    Dim closedState As Long
    Dim skipState As Long
    Dim doneState As Long
    Dim emitFlag As Long
    Dim endFlag As Long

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
        skipState = 0
        If state = 5 Then
            skipState = 1
        End If
        doneState = 0
        If state = 6 Then
            doneState = 1
        End If

        emitFlag = startState*(1-quoteFlag)*(1-commaFlag) + plainState*(1-commaFlag) + quotedState*(1-quoteFlag) + quotedState*quoteFlag*nextQuoteFlag
        endFlag = commaFlag*(startState + plainState + closedState)
        If emitFlag = 1 Then
            firstPart = firstPart & part
        End If
        state = startState*quoteFlag*2 + startState*(1-quoteFlag)*(1-commaFlag) + plainState*quoteFlag*4 + plainState*(1-quoteFlag)*(1-commaFlag) + quotedState*(1-quoteFlag)*2 + quotedState*quoteFlag*nextQuoteFlag*5 + quotedState*quoteFlag*(1-nextQuoteFlag)*3 + closedState*(1-commaFlag)*4 + skipState*2 + endFlag*6 + doneState*6
    Next i
    FirstCSVField = firstPart
End Function
