# Independent expectation extract

This is an extract of specification reasoning and pre-implementation case design,
not a current support matrix or executed validation record. Historical slice
limits and grammar versions describe the original cases; current support is
assessed by the implementation per input. Microsoft observation is unverified.
Private progress, source revisions and machine validation logs are omitted.
See [specification pin](../../conformance/spec/README.md) and
[public evidence boundary](../../conformance/PUBLIC_SCOPE.md).

## 固定仕様と独立期待

[固定MS-VBAL Revision 3.0 / 2026-08-18](../../conformance/spec/README.md)のDOCX
the pinned specification artifactの本文XMLを確認した。
§5.4.3.8 Let Statementは `let-statement = ["Let"] l-expression "=" expression` とし、
expressionは必須。§3.2.1の物理行、§3.2.2の論理行とwhitespace＋underscoreの継続、
§3.3.1のEOL/EOS/comment-bodyを併読し、確定した論理行末まで式が存在しないことを必要条件とする。
§3.4の非選択枝・未知条件は処理対象の証拠にならない。
§3.3.4のStringにはLINE-END終端もあるため、項目163のquote数判定は流用しない。
EOSが反復であることからも、単なる隣接やCST回復だけを違反の根拠にしない。

| ID | 独立期待 |
| --- | --- |
| LE01 | 既知の標準Subの平坦な独立論理行 `Let x =`＋LF/CRLF、明示終端ありなら構文違反。単純名、大文字小文字、ASCII空白/tab、BOMと前置Unicodeで元bytesを保持 |
| LE02 | `Let x = 1`、名前、unary、括弧、String/date等の式開始を欠落扱いしない。合法性/対応の完成を主張しない |
| LE03 | 暗黙Let、修飾名、colon、コメント付き候補、継続、continued comment、未知文字や別回復、EOF/終端欠落は新違反を保留 |
| LE04 | 非選択/未知/選択枝内の候補はいずれも今回の平坦shape外。条件処理を拡張しない |
| LE05 | 同位置のmissing回復とmodule不足、別手続きの独立重複意味違反と未知型不足を保持。Exitは既存のmodule recovery gateを維持し、今回の欠落と共存するExitを追加確定しない |
| LE06 | 通常Check、複数module CheckProject、実binary JSON v1/v2で同じ構文事実を保持。正式code/Microsoftはnull、coverage不足とproject不足を保持 |

固定parserのLE01実CSTは、Sub/block直下の `let_statement` に実在left identifier、
実在`=`、ゼロ幅のright MISSING identifierを持つ。`Let x =`だけの元byte領域と
実newline、既知Sub header/end、その他の回復不存在を合わせて証拠とする。
ERROR単独、文字列検索、一般lexer、binderでの原文再parseでは判定しない。
独立構文事実はGo所有位置へコピーし、従来の回復/Unknownと別に保持する。
既存公開schema、正式診断ID、ADR-0003/0004と本文positive scopeは変更しない。
広いinventory機能行や真正参照の状態は昇格しない。

