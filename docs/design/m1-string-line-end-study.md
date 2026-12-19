# Independent expectation extract

This is an extract of specification reasoning and pre-implementation case design,
not a current support matrix or executed validation record. Historical slice
limits and grammar versions describe the original cases; current support is
assessed by the implementation per input. Microsoft observation is unverified.
Private progress, source revisions and machine validation logs are omitted.
See [specification pin](../../conformance/spec/README.md) and
[public evidence boundary](../../conformance/PUBLIC_SCOPE.md).

## 実装前の独立期待と根拠

規範資料は[固定MS-VBAL 3.0 / 2026-08-18](../../conformance/spec/README.md)。
ローカル the pinned specification artifact の本文をXMLから読み、取得物の363552 bytes、
SHA-256 `5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262` をvalidatorで照合した。
実装の出力から言語期待値を作らない。以下は仕様に基づく事前の期待で、Microsoft観測ではない。

| 節 | 確認した規則と含意 |
| --- | --- |
| §3.2.1 Physical Line Grammar | CRLF/CR/LF/U+2028/U+2029を区別。EOFの非終端行は実装が改行付きとみなしてよい。EOFだけから不正を導けない |
| §3.2.2 Logical Line Grammar | whitespace＋underscore＋改行で論理行が続く。物理行末と論理行末を同一視しない |
| §3.3.1 Separator and Special Tokens | comment-bodyは継続を含めてLINE-ENDまで。apostrophe以降の引用符をcodeとして再解釈しない。colonはEOSに関係する |
| §3.3.3 Date Tokens | date tokenは独立の語彙規則。任意token内部の引用符からString開始を推論しない |
| §3.3.4 String Tokens | STRINGの終端にdouble-quote、line-continuation、LINE-ENDの三つを明記。連続二重引用符はdata中の引用符一文字を表す。LINE-ENDで終わる場合のdata値の規則もある |
| §3.4/3.4.2 Conditional Compilation / If Directives | 除外された論理行はpreprocessed module bodyに含めない。未知条件を選択済みとみなさない |

特に§3.3.4は開始引用符の後、閉じ引用符なしにLINE-ENDに達すること自体を禁止していない。
ASCIIの `s = "open` をLFで終える最小候補についても、この事実とCST回復だけでは違反を証明できない。
これはmodule全体validや、実Excelが同じtextを受理するという主張ではない。
EOFは手続きend欠落等とも交絡し、採用済みの対象profileもないため引き続き保留する。

独立期待は次のとおり。ST01〜06の候補から新しい確定構文違反を作らず、回復はunverifiedとして残す。
ST07は独立した別手続きの意味違反を保持する。ST08は既存の閉じたString対応の対照。

| ID | 入力・対照 | 期待 |
| --- | --- | --- |
| ST01 | 平坦なSub、String局所、`s = "open`、LF/CRLF、BOM有無、前行Unicodeコメント | 確定構文診断なし、原byte位置の回復を保持 |
| ST02 | 同じ候補をEOFで終了、または末尾の二重引用符pair | 誤った閉鎖判定やEOF違反を追加しない |
| ST03 | apostrophe/Remコメント内quote、continued comment、正常escaped quotes | quote走査で違反を作らない |
| ST04 | date/他token、colon、式の行継続、literal内underscore | 語彙/論理境界が不明なら保留 |
| ST05 | `#If False`除外枝、未知条件枝、選択枝内の候補 | 不完全CSTから選択・構文違反を断定しない |
| ST06 | 後続の閉じたliteralまで回復、end欠落 | 回復が変えた境界を確定言語根拠にしない |
| ST07 | ST01と独立した正常形SubにLong局所名の重複、project名等は既知 | 重複意味違反とproject/reference不足を共存させる |
| ST08 | 正常閉鎖/空String/escaped quote String代入 | 内部の既存String型検査を保持。ADR-0004本文Long scopeを拡張しない |

