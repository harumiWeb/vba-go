Option Explicit

Public Function CSVColumnType(ByVal row As String, ByVal column As Long) As Long
    Dim i As Long
    Dim fieldNumber As Long
    Dim state As Long
    Dim part As String
    Dim character As String
    Dim following As String
    Dim quoteFlag As Long
    Dim commaFlag As Long
    Dim nextQuoteFlag As Long
    Dim startState As Long
    Dim plainState As Long
    Dim quotedState As Long
    Dim closedState As Long
    Dim skipState As Long
    Dim emitFlag As Long
    Dim finalizeFlag As Long
    Dim selected As Variant

    fieldNumber = 1
    For i = 1 To Len(row)
        character = Mid$(row, i, 1)
        following = Mid$(row, i + 1, 1)
        quoteFlag = 0
        If character = """" Then
            quoteFlag = 1
        End If
        commaFlag = 0
        If character = "," Then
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

        finalizeFlag = commaFlag * (startState + plainState + closedState)
        If fieldNumber = column Then
            selected = part
        End If
        If finalizeFlag = 1 Then
            fieldNumber = fieldNumber + 1
            part = ""
        End If

        emitFlag = startState * (1 - quoteFlag) * (1 - commaFlag) + plainState * (1 - commaFlag) + quotedState * (1 - quoteFlag) + quotedState * quoteFlag * nextQuoteFlag
        If emitFlag = 1 Then
            part = part & character
        End If
        state = startState * quoteFlag * 2 + startState * (1 - quoteFlag) * (1 - commaFlag) + plainState * quoteFlag * 4 + plainState * (1 - quoteFlag) * (1 - commaFlag) + quotedState * (1 - quoteFlag) * 2 + quotedState * quoteFlag * nextQuoteFlag * 5 + quotedState * quoteFlag * (1 - nextQuoteFlag) * 3 + closedState * (1 - commaFlag) * 4 + skipState * 2
        If fieldNumber = column Then
            selected = part
        End If
    Next i

    If fieldNumber = column Then
        selected = part
    End If
    CSVColumnType = VarType(selected)
End Function
