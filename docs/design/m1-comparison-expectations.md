# Independent expectation extract

This is an extract of specification reasoning and pre-implementation case design,
not a current support matrix or executed validation record. Historical slice
limits and grammar versions describe the original cases; current support is
assessed by the implementation per input. Microsoft observation is unverified.
Private progress, source revisions and machine validation logs are omitted.
See [specification pin](../../conformance/spec/README.md) and
[public evidence boundary](../../conformance/PUBLIC_SCOPE.md).

## 固定根拠と限定範囲

MS-VBAL Revision 3.0 / 2026-08-18の[固定公式DOCX](https://officeprotocoldocs-f5hpbjgea6b8gneq.b02.azurefd.net/files/MS-VBAL/%5BMS-VBAL%5D-260818.docx)
を the pinned specification artifact で参照した。validatorで363552 bytes、
SHA-256 `5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262` を確認。
本文の静的規則と実行時規則を区別し、既存のprivate Bound IRだけを拡張する。

| 節 | 独立規則 |
| --- | --- |
| 3.3.2、5.6.5 | 既存の無接尾辞十進0..32767はInteger literal。Longは既存の一意な先行局所または対応済みByVal Long仮引数から取得 |
| 5.6.6 | 括弧は内側の宣言型を保持。括弧と内部位置を区別 |
| 5.6.9.1 | 算術が比較より優先、同優先度は左結合。CSTの構造をそのまま保持 |
| 5.6.9.2、5.6.9.5 | 比較operandはsimple data valueとして検査。非VariantのInteger/Long組合せでは結果の宣言型はBoolean |
| 5.6.9.5 実行時規則 | 非Null operandをeffective value typeへLet変換した後に数値比較。Integer/IntegerはInteger、Longが片側以上ならLong。ここでは静的に確定する変換の記録のみ行い、評価しない |
| 5.6.9.5.1〜.6 | `=`、`<>`、`<`、`>`、`<=`、`>=` を対応対象とする。仕様にある別綴り `><`、`=<`、`=>` はこのsliceの対応外で、違反としない |
| 5.4.3.8、5.5.1.1 | Boolean局所へのBoolean→Boolean Let代入を記録。他型への代入変換は本sliceで追加しない |
| 5.4.2.8、5.6.16.3 | Boolean contextは元の式の型とは別のLet変換。比較結果のBoolean→Booleanを記録し、既知Long条件をBoolean identityにしない。両枝を静的検査し、条件でcompile時枝選択しない |

| 左operand型 | 右operand型 | operand変換先 | 比較結果型 |
| --- | --- | --- | --- |
| Integer | Integer | Integer | Boolean |
| Integer | Long | Long | Boolean |
| Long | Integer | Long | Boolean |
| Long | Long | Long | Boolean |

operandは既存のliteral、Long局所/対応済み仮引数、`+ - *`算術、括弧のみ。
Long literal、Integer局所宣言、Boolean/String/Variantをoperandとする比較、比較の連鎖、
論理演算、call operand、Option Compareは拡張しない。これらは通常VBAで成立し得るため、
対応外を確定違反へ置き換えない。実行順序の新しい保証は採用せず、左右のoperand順と構造を保存する。

## 実装から独立したケース

| ID | 期待 |
| --- | --- |
| CP01 | 6演算子×4型組合せをBoolean局所代入とブロックIf条件の通常Check/CheckProjectで検査。数値operand変換先とBoolean結果/代入/context変換先を混同しない |
| CP02 | `a + 2 * 3 < b - 1`、`(a + 2) * 3 >= (b - 1)`、`((a = b))`の構造を保持。比較連鎖と比較を算術operandにする式は保留 |
| CP03 | `32767 + 1 = 0`等の実行時overflow候補も静的にはBoolean。値計算・畳み込み・実行時エラーのcompile違反化なし |
| CP04 | 定数的True/False相当の比較、未解決operandの比較でも両枝にある既知の引数個数違反と保留を検査。親IRに枝内操作を平坦化しない |
| CP05 | 未対応型、欠落/後方/曖昧/別手続きoperand、ByRef、call、回復、欠落括弧、継続行、未対応演算子は保留。部分式から成功代入/context変換を作らない |
| CP06 | 既知Long条件はLong型のままcontext変換がnil、比較のBoolean結果はBoolean identity。単なる算術Boolean変換も今回追加しない |
| CP07 | Unicodeコメント、BOM、LF/CRLF、CST Close後、再チェックで式/operand/operator/括弧/宣言の元snapshotとbyte位置を保持 |
| CP08 | 開発用compilecheck実ファイル経路で関連付け数と違反/保留を確認。既存fixture、算術、Boolean局所、If、IRの検証を維持 |

inventoryの広い機能行、保存engine/reference fixture、互換性reportを昇格しない。
今回の局所的な内部対応はwhole-project valid、Microsoft一致、全比較対応を意味しない。

