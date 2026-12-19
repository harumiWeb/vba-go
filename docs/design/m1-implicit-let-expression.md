# Independent expectation extract

This is an extract of specification reasoning and pre-implementation case design,
not a current support matrix or executed validation record. Historical slice
limits and grammar versions describe the original cases; current support is
assessed by the implementation per input. Microsoft observation is unverified.
Private progress, source revisions and machine validation logs are omitted.
See [specification pin](../../conformance/spec/README.md) and
[public evidence boundary](../../conformance/PUBLIC_SCOPE.md).

## 仕様と最小形

[固定MS-VBAL Revision 3.0 / 2026-08-18](../../conformance/spec/README.md)の
the pinned specification artifact本文を確認した。
§5.4.3.8は `let-statement = ["Let"] l-expression "=" expression` とし、
Let keywordは省略可能、expressionは必須である。
左辺のvalue/variable/property/function/unbound member分類は後続の静的意味規則であり、
構文上の右辺欠落を証明するために既知局所への束縛を要求しない。
§3.2.1/3.2.2では物理行と論理行を区別し、whitespace＋underscore＋行末は継続になる。
§3.3.1のEOSはEOL/colonの反復であり、comment-bodyにも継続がある。
§5.4.1のstatement blockと§5.6のexpressionを併読し、回復だけを仕様違反の根拠にしない。

```vb
Option Explicit
Sub Main()
x =
End Sub
```

上記LFの元bytesでassignmentは `27,30)`、left `[27,28)`、実在`=` `[29,30)`、
right MISSING identifier `[30,30)`、実newline `[30,31)`。
実CSTは `sub_declaration` → `block` →
`assignment_statement left: (identifier) right: (MISSING identifier)`。
grammar v0.14.6では正常な省略形もassignment_statement、明示Letはlet_statement。
明示Letはhidden keywordの元byte prefixをmarkerとして確認するが、省略形にはmarkerがない。
その代わり、assignment開始とleft開始が同じであること、実newlineの前にこの独立文だけが
存在すること、既知Sub header/endと本文直下の所有、module全体の回復一意性を要求する。
比較式・呼出引数・初期化などの別構造を単なる `=` の検索で昇格しない。

## 独立期待

| ID | 期待 |
| --- | --- |
| IL01 | 平坦な既知Sub内の単純名＋実在`=`＋right MISSING＋実LF/CRLFだけを確定違反にする。未宣言名、宣言前、Option Explicitなし、異なる型の左辺でも構文事実は同じ |
| IL02 | 正常右辺、比較式、名前付き引数、初期化、回復した別構造、同位置の別missing、ERRORのみから新違反を出さない |
| IL03 | EOF/End Sub欠落、継続・continued comment/Rem、特殊物理行区切り、colon/comment付き、修飾左辺、入れ子、条件枝、未知module構造は保留 |
| IL04 | 明示Letの既存認定、同位置回復gap、別手続きの独立重複違反・未知型gap、元snapshot byte spanと複数source identityを保持 |
| IL05 | 通常Check/複数module CheckProjectと実binary JSON v1/v2で同じ事実。正式code/Microsoftはnull、本文六義務とpositive scope、project/coverage不足を維持 |

当時の実CST事前probeログは非公開で保全され、このsnapshotには含まれない。仕様原文とは別のparser観測である。
比較引数 `Foo x =` はcall下のcomparison_expression、`Foo x:=`と
`Dim x As Long =`はERROR、コメント付きassignmentは4 childであり、候補3 childと区別できる。
継続はline_continuation childを持ち、既存module gateで保留する。
項目164の全module recovery gate、context不足、独立Exitの既存保留条件を維持する。
この期待は既存[右辺欠落の独立期待](m1-missing-let-expression.md)のLE03のうち暗黙Letの限定形だけを更新し、
それ以外を一般化しない。上流grammar・一般lexer・公開契約の新設・Excel起動は対象外。

