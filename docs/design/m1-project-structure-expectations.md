# Independent expectation extract

This is an extract of specification reasoning and pre-implementation case design,
not a current support matrix or executed validation record. Historical slice
limits and grammar versions describe the original cases; current support is
assessed by the implementation per input. Microsoft observation is unverified.
Private progress, source revisions and machine validation logs are omitted.
See [specification pin](../../conformance/spec/README.md) and
[public evidence boundary](../../conformance/PUBLIC_SCOPE.md).

## 仕様と適用前提

MS-VBAL Revision 3.0 / 2026-08-18、公式DOCXの363552 bytesとSHA-256
`5a844dc540fd44903019c0e2c5dc90d1b402eef642ae41386478add3b591c262`
をvalidatorで再確認し、ローカル the pinned specification artifact の本文を読んだ。

- §4.2 Modules: module名はVB_Name属性の値、最大31文字、所属project名と参照project名に
  重ならず、各module名はdistinct。Latinの比較は§3.3.5.1に従い大小を区別しない。
- §4.1 Projects: 参照先project名はdistinct。所属projectと参照projectが同名でよいかは
  implementation-dependentなので、その一致自体は違反にしない。
- §2.7.1 The VBA Standard Library / §6.1 VBA Project: 全VBA環境に標準libraryと
  VBAというhost projectが存在する。ただし存在と、今回の対象projectの参照集合への所属を
  同一視しない。現行入力に対象projectの種別・host/library identityの証拠はない。
  unknown参照でmodule名がVBAというだけの診断は保留する。標準library自体やhostを誤適用
  しないため、名前文字列からuser projectであることを推論しない。
- metadata名のreserved spellingに関するSHOULD NOTを、新たな確定違反にしない。
  unsupportedなforeign名・曖昧なexport属性を通常Latin名へ補完しない。

構造検査の対象は既存CheckProjectの標準module snapshot。通常bodyの論理名は呼出者metadata
なので無位置。exportの一意な対応VB_Nameは元snapshotの引用内spanを使う。
header取得は構文・来歴の確定であり、31文字上限の適否判定とは分離する。
既存の回復・継続comment・重複VB_Name・位置不明headerは依然unknown。
Latin spellingの既存対応上限255文字を越える名前やforeign名の一般判定は拡張しない。

## 独立期待値

| ID | 入力条件 | 期待 |
| --- | --- | --- |
| PS01 / C01 | Demo / Main、対応本文、属性既知空 | 構造違反なし、project/reference gapは2件とも維持、全体complete=false |
| PS02 | Latin module名31文字 / 32文字 / 255文字 | 31は長さ違反なし、32/255は長さ違反。metadata名なら無位置 |
| PS03 | Demo / dEMO、未知参照・未知追加属性・未対応本文 | 所属project名衝突は確定、不足は併存。metadata由来は無位置 |
| PS04 | module Provider、明示参照名pROVIDER | 参照名衝突が確定。参照memberや属性の完全性とは独立 |
| PS05 | module Provider、参照unknown / 明示空 / 別名のみ | 参照名衝突を捏造しない。いずれも全体gapは維持 |
| PS06 / C04 | First / FIRST、同じ本文、未知参照 | 既存distinct module名違反を維持、body名のprimary/previousは無位置 |
| PS07 | 参照名Lib / lIB、別の未知・foreign参照も存在 | distinct参照名違反は確定、不足を消さない。project/参照同名だけなら違反なし |
| PS08 / C08 | module VBA、参照unknown、所属project VBAを含む | unknownから暗黙参照を導かない。所属projectと同名ならその独立根拠のみで違反 |
| PS09 | 一意export VB_Nameの32文字、LF/CRLF/BOM | 長さ違反、元引用内span。名前取得と未知追加属性のgapを維持 |
| PS10 | 一意exportと所属project/確認済み参照名が大小一致 | 衝突違反のprimaryは引用内span、metadata側に偽related位置なし |
| PS11 | 重複VB_Name（同値/別値）、回復、外国名、予約語header | 名前取得unknownを維持、構造違反を捏造しない |
| PS12 | 確定構造違反と局所重複・未知外部型・属性不足 | 全証拠を共存させ、private Bound IRにも構造違反と既存gapを保持 |
| PS13 | 空/非Latin/256文字名 | 既存context/export不足。名前flag欠落など既存入力エラーとは別 |

既存C04の重複検出は仕様どおりで、検査自体を再実装しない。body名の位置だけを来歴に合わせる。
C08の通常unknown参照は引き続きindeterminate/3。VBAを明示参照名として供給した場合や
所属project名との一致は通常の確定衝突規則を適用する。
CLIの投影は既存のままで、確定違反ならinvalid/1、不足のみならindeterminate/3、
unknown profile/reference/constantsはnull。新しいvalid経路は設けない。

