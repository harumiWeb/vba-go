# Independent expectation extract

This is an extract of specification reasoning and pre-implementation case design,
not a current support matrix or executed validation record. Historical slice
limits and grammar versions describe the original cases; current support is
assessed by the implementation per input. Microsoft observation is unverified.
Private progress, source revisions and machine validation logs are omitted.
See [specification pin](../../conformance/spec/README.md) and
[public evidence boundary](../../conformance/PUBLIC_SCOPE.md).

## 仕様・証拠

[固定MS-VBAL Revision 3.0 / 2026-08-18 DOCX](https://officeprotocoldocs-f5hpbjgea6b8gneq.b02.azurefd.net/files/MS-VBAL/%5BMS-VBAL%5D-260818.docx)
の本文をローカルで読み、363552 bytes / SHA-256
`5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262` を照合した。

- §3.3.5.1: name valueはcase insensitive textual comparisonで同一。本sliceは既存Latinの
  plain identifierのみ（予約語・型suffix・外国語名・修飾名は拡張しない）。
- §3.4: 除外された論理行を取り除いた本文が通常の構文・意味論の対象。順序を維持する。
- §3.4.1: #Constは除外block内を含め全て処理。名前はmodule内で一意、型はVariant、
  値は静的評価結果。同moduleのbindingは同名project bindingをshadowする。
  本sliceでは評価せず、位置や同名性によらずmodule内の候補を全て保守的に保留する。
- §3.4.2: 条件はBooleanへLet-coercibleである必要があり、true/falseで枝を選択。
- §5.6.10 (Simple Name Expressions): 条件付きコンパイルのtierは同module定数、
  implementation-definedに定義されたproject定数の順。通常のlocal/module変数、
  他moduleの#Const、reference library/host memberはこのtierに参加しない。
  全tierに一致がない場合の一般規則は、別途規定がなければinvalidであり、本文から
  未定義名をEmpty/Falseとする規則は導かなかった。ただし未供給環境は不存在の証明ではない。
  今回は未供給名の違反を追加せず、従来の不足診断とIR holeを維持する。
- §5.6.16.2: 条件定数を定義値へ置換して静的評価する。既知Boolean値だけを使用する。
  §3.3.5.2のTrue/False literalの既存動作を維持し、一般式の対応を主張しない。

VBA組込み/platform/host由来定数の環境登録・優先関係は本sliceで採用しない。
それらをproject定数と混同したprovider、値・出所・優先が不明なproviderは使用しない。
Win64/VBA7等を実行OS/archから生成しない。明示project-originのBoolean値は名前だけで
環境由来と推測しない。参照名の完全性は条件定数環境の完全性を意味しない。
Microsoft観測は未実施。これはspecifiedの限定期待値で、observed/verifiedではない。

## 独立ケース

| ID | 入力条件と期待 |
| --- | --- |
| PC01 | 明示project定数True/Falseとcase違い。既存対応枝のみ選択、元snapshot/位置を維持 |
| PC02 | 不供給、別名、値不明、出所不明、builtin/host由来、case重複providerは保留。既定値を作らない |
| PC03 | 同moduleの#Const（前/後/除外内/別名）または回復で定義候補を排除できないなら保留 |
| PC04 | 別moduleの#Constは非遮蔽。project定数は全moduleに届くが、module単位の保留は伝播しない |
| PC05 | 選択前の宣言収集。同名procedureの非選択宣言を入れず、選択署名へ通常CheckProjectで束縛 |
| PC06 | 選択枝のduplicate-local/undefined-label/argument-name診断、非選択枝の診断抑制とIR除外 |
| PC07 | 参照不明のcall不足は維持。条件値が既知でも参照metadataを補完しない |
| PC08 | literal、未知名、構文回復、非選択未知構文、演算、入れ子、ElseIf等の既存境界を維持 |
| PC09 | 入力の所有/copy、再Check、CRLF/Unicode元位置、IRの穴とproject全体不足を維持 |

private project snapshotだけに供給口を追加し、parserへは来歴確認済みのBoolean部分集合を渡す。
新しい公開契約・依存・IR/VM境界・正式profileを決定しないためADR追加は不要。
広いinventory行のplanned状態と保存engine/reference結果nullを維持する。

