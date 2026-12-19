# Independent expectation extract

This is an extract of specification reasoning and pre-implementation case design,
not a current support matrix or executed validation record. Historical slice
limits and grammar versions describe the original cases; current support is
assessed by the implementation per input. Microsoft observation is unverified.
Private progress, source revisions and machine validation logs are omitted.
See [specification pin](../../conformance/spec/README.md) and
[public evidence boundary](../../conformance/PUBLIC_SCOPE.md).

## 根拠と適用条件

MS-VBAL Revision 3.0 / 2026-08-18、取得元は[spec README](../../conformance/spec/README.md)。
the pinned specification artifact の本文を読み、validatorで363552 bytesとSHA-256
`5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262`を照合した。

| 節 | 独立した規則 |
| --- | --- |
| 5.3.1、5.3.1.5 Parameter Lists | 順序付き仮引数、明示ByVal、明示As Long。省略mechanismはByRefでありByValと推定しない。仮引数名は相互に、また局所変数名と重複不可 |
| 5.3.1.11 Procedure Invocation Argument Processing | 左から位置対応。非optionalの不足、ParamArrayなしの過剰は静的非互換。ByValの非Object型はLet-coercionで検査し、ByRefの型一致条件を流用しない |
| 5.4.2.1 Call Statement、5.6.13 Index Expressions、5.6.13.1 Argument Lists | 明示Callと括弧付き位置引数。空括弧と括弧なしCallは引数0。名前付き・省略slot・ByVal実引数modifierは別規則なので今回は保留 |
| 3.3.2、5.6.5、5.5.1.1 | 無接尾辞十進0..32767はInteger値。Integer→LongとLong→Longは静的に有効。未対応のString等を一律に型不一致としない |
| 5.6.10、5.6.12 | 仮引数はprocedure namespaceに参加。既存の先行局所・module宣言・project/reference名tierと可視性・曖昧さを維持 |

固定grammar v0.14.6のparameter/passing_mode/name/type、call_statement/callee/arguments
を使う。Go所有の仮引数・実引数atomとspanのみコピーする。署名は0〜2個の必須明示
ByVal As Longに限定。未知署名は従来どおり保留。呼出構文は明示Callと単純module.member、
括弧付き位置引数に拡張し、式は既存Integer literalとplain名から始める。
対応外の式・名前付き・省略slotなどは、名前解決できても引数検査完了としない。
引数数の違反は完全な対応署名と既知の位置対応の場合のみ出す。

## 独立ケース

既存QC01〜QC16の名前・位置・参照名知識条件を継承する。

| ID | ケースと独立期待 |
| --- | --- |
| BL01 | 1個の必須ByVal Longへ0/1/32767を渡せる。Integer→Longを型不一致としない |
| BL02 | 2個の必須ByVal Longへ異なるliteral/先行Long局所を左から対応。各実引数と仮引数の位置を保持 |
| BL03 | 仮引数Longを別Subへ渡す、またはliteral代入する。仮引数は先行Dimを必要としない |
| BL04 | 既知1/2引数署名に不足/過剰、既知0引数署名に実引数ありは個数違反。Call位置と署名位置を保持 |
| BL05 | 空括弧付き0引数Callは従来の括弧なしCallと同等 |
| BL06 | 明示ByRef、省略mechanism、Optional、ParamArray、3引数署名、未知型は署名保留。個数違反にしない |
| BL07 | 名前付き、省略slot、ByVal実引数、式/括弧式/外部member等は引数検査保留。対象だけの解決を引数成功としない |
| BL08 | 32768、負数、接尾辞、文字列、Doubleなどは範囲外として保留。正当な変換を一律型不一致にしない |
| BL09 | 未宣言名、後方Dim、他Subの局所、重複した局所、未知宣言が関係する名前は実引数束縛保留 |
| BL10 | 仮引数名がmodule修飾子を遮蔽したらmodule呼出と断定しない |
| BL11 | 仮引数同士/局所との大小文字同名は両位置付きの独立重複違反。曖昧な署名/局所から呼出引数成功を出さない |
| BL12 | Private跨module、参照名未供給/明示空/衝突、module重複、候補Sub重複は既存の保留原則を維持 |
| BL13 | LF/CRLF、Unicodeコメント、大小文字、宣言順、再チェック、tree解放後も位置とsnapshot所有を維持 |
| BL14 | 単一module入口でも対応仮引数の局所検査は行うが、project呼出は引き続き保留 |

既存17fixtureの期待値・保存観測、inventoryの機能群全体の状態は変更しない。
これはprocedures.signatures/parameters/arguments、expressions.coercion-static、binding.namesの
狭い内部証跡であり、全機能のimplemented/verifiedやproject-validの主張ではない。

