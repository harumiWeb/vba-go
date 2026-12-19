# Independent expectation extract

This is an extract of specification reasoning and pre-implementation case design,
not a current support matrix or executed validation record. Historical slice
limits and grammar versions describe the original cases; current support is
assessed by the implementation per input. Microsoft observation is unverified.
Private progress, source revisions and machine validation logs are omitted.
See [specification pin](../../conformance/spec/README.md) and
[public evidence boundary](../../conformance/PUBLIC_SCOPE.md).

## 仕様と前提

正本はMS-VBAL Revision 3.0 / 2026-08-18。
the pinned specification artifact の本文とinventory validatorで、363552 bytes、
SHA-256 `5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262`
を確認した。取得元・固定方法は [spec README](../../conformance/spec/README.md)。

| 固定節 | 適用する規則 |
| --- | --- |
| 3.3.5.1–3.3.5.3 | Latin名は大小文字を区別しない。無接尾辞のplain IDENTIFIERのみ扱う。裸の予約語、foreign-name、型文字はコンテキスト別の規則が必要なので保留 |
| 4.1、4.2 | 名前付き標準moduleはdistinct、module名は所属/参照project名と重ならない。未知の参照名をこの禁止規則だけから不存在と推定しない |
| 5.3.1、5.3.1.1、5.3.1.5、5.3.1.6 | Public省略はPublic。Publicは所属project内でアクセス可、Privateは所属module内でアクセス可。同moduleの同名Subは違反。空のパラメータリストのみ |
| 5.6.10 | 先行局所変数→所属moduleの宣言→project自身・参照project・所属projectのprocedural moduleというtier順。最後のtierには参照project名も参加する。module宣言は本文の前後に依存しない |
| 5.6.12 | 左辺をprocedural moduleと解決でき、そのmoduleにアクセス可能なSubがあるとき、そのmemberをSubとして参照できる |
| 5.4.2.1 | `Call`とmember accessを指定しindex expressionでなければ引数リストは空。引数なしSubの署名と適合する |

固定grammar `tree-sitter-vba v0.14.6/common/define-grammar.js` の
call_statement → callee:member_expression → qualified_member_expression
(receiver, operator, member)だけを対象にする。物理行上の
`Call Provider.Work` に限定し、Call省略、括弧、引数、連鎖、bang、継続行、colon、
dot前の空白は保留する。grammarを修復せず、回復はinvalidの証拠にしない。

## 独立ケース

以下で束縛可能とは今回の静的呼出に限る。project全体validを意味しない。
属性が既知の空、対応名・完全な宣言section、回復なしを要求する。
対象/呼出module以外の本文が未対応でも、それだけでは選択済みtierを汚染しない。

| ID | 入力差 | 独立期待 |
| --- | --- | --- |
| QC01 | ConsumerからProviderのPublic省略/明示Public Subへ | 完全な参照project名集合が明示され、衝突なしなら1呼出束縛 |
| QC02 | module入力順・手続き宣言順・Latin大小文字を変更 | 同じ対象宣言、入力順に探索優先度なし |
| QC03 | ProviderにPrivate Sub、Consumerから呼出 | 束縛なし、アクセス不能という確定エラーへ昇格しない |
| QC04 | 同moduleのPrivate Subをmodule修飾で呼出 | 適用前提が揃えば束縛可能 |
| QC05 | 同moduleに重複Sub、または重複module名 | 重複の独立違反は保持、候補から任意の対象を選ばない |
| QC06 | 別moduleに同名Public Sub | module修飾の対象は混同せず、重複違反なし |
| QC07 | 未供給の参照名集合 | 対象Subが見えてもproject tierの完全性不足、束縛なし |
| QC08 | 明示的空集合 / VBAを含む完全な名前集合 | 未供給と区別。member metadataの完全性・全体妥当性を推論しない |
| QC09 | 参照project名がProviderと衝突、重複名、解釈不能な名前 | project tierに証明不足、束縛なし |
| QC10 | 先行 `Dim Provider As Long` / 所属moduleに `Sub Provider` | 上位tierが遮蔽、文字列prefixだけでmoduleと断定しない。別解釈の実装は保留 |
| QC11 | 呼出の後に `Dim Provider As Long` | 先行局所tierには参加せず、他の前提が揃えば束縛可 |
| QC12 | 未対応局所宣言 / module-level宣言 / 属性不明 / 回復 | 依存するscopeまたは宣言集合は未検証、束縛なし |
| QC13 | 呼出先に未対応本文のみ | 宣言header自体が既知なら呼出のtargetを保持可。本文gapは残る |
| QC14 | 未知/存在しないmoduleまたはmember | 不存在を確定違反へ昇格せずgapを保持 |
| QC15 | Call省略、引数、括弧、連鎖、予約語、typed/foreign名、疑わしいlayout | 対応構文へ読み替えず保留 |
| QC16 | LF/CRLF、Unicode comment、異なるsnapshot、同本文 | 呼出全体・修飾子・member・解決先宣言の正確なbyte位置と所有元を保持 |

期待の分類はspecified、実機確認pending。名前リストは呼び出し側が対象tierに参加する
全参照project名（該当する暗黙参照も含む）を列挙したと証明する明示入力であり、
実行環境の参照を推定したものではない。

