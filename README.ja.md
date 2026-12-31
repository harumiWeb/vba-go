# vba-go

[English](README.md)

Goで実装する実験段階のVBAコンパイラ・ランタイムです。現在のM1では明示的なUTF-8標準
モジュールを検査し、限定されたBoundプログラムを実行します。VBA全体やExcel/COMホストは
提供しません。Go公開APIは未確定で、実装パッケージはinternalです。

## 導入と試行

go.modの最小版Go 1.26.1、CGO有効、C11コンパイラが必要です。LinuxはGCC、Windowsは
MSYS2 UCRT64等のGCC、macOSはCommand Line Tools/Clangを用意します。クロスコンパイルには
対応するCツールチェーンが必要です。宣言された依存設定は非公開モジュール資格情報や
grammar生成を要求しません。Linux containerでは空のGo module/build cacheから公開proxy経由・
GOSUMDB有効での匿名依存取得に成功しました。整合性は固定go.sumと照合しており、別途freshな
checksum database照会の成功を主張しません。

使い捨て環境でリポジトリ直下から実行します。

```text
go mod download
go mod verify
go test ./...
go vet ./...
go build ./...
gofmt -l .
go build -o vba.exe ./cmd/vba
.\vba.exe --help
.\vba.exe compile --scope single-module-long-function-v1 --project Demo --module Sample=conformance/differential/inputs/sum-to-long.bas --attributes-known-empty --json
.\vba.exe run conformance/differential/inputs/sum-to-long.bas --entry SumTo --args '[10]'
```

Linux/macOSでは`-o vba`と`./vba`に読み替えます。Linux containerでSumTo(10)が55を返すことを確認しました。
PowerShell手順とWindows/macOS native実行は未検証です。レビュー済みの有界入力を
使い捨てOSサンドボックスで扱ってください。静的検査には一般的な資源budget制御がなく、
VMの制限だけではサンドボックスになりません。

`Option Explicit` のある標準モジュールに、必須のスカラー `ByVal … As Double` 引数を
2 個取り Double を返す明示的な Public Function が一つある場合は、
`--args '[{"type":"Double","value":80},{"type":"Double","value":0.125}]'` で実行できます。
各オブジェクトには、大小文字を区別する `Double` を値とする `type` と、有限な JSON 数値を
値とする `value` が一つずつ必要です。タグのない整数は Long として扱い、タグのない小数は
拒否します。仮引数と符号なし十進 Integer リテラル（0 から 32767）を、括弧、加算、
二項減算、乗算で組み合わせられます。乗算は加減算より先に評価され、同じ優先順位の
演算は括弧がなければ左結合です。関数結果への代入には Double 型の式が必要です。
Integer 同士の演算は Integer で行い、範囲を超えるとオーバーフローします。
混在演算では、Integer 側の計算を終えてから Double に拡張します。
CLI は Double の結果を数値として出力します。

Double 引数が二つの実行入口では、関数結果への先行代入が完了すると、
後続の結果代入の右辺にある二項演算から関数名で値を読み出せます。
直線的な本体の先頭にはスカラーの `Dim ... As Double` 宣言を置けます。
各局所変数には、読出しより前の代入と、その後の読出しが必要です。
各代入の右辺には Double の式を使います。

```vb
Option Explicit
Public Function RepeatNet(ByVal amount As Double, ByVal rate As Double) As Double
    Dim discount As Double
    discount = amount * rate
    RepeatNet = amount - discount
    RepeatNet = RepeatNet - discount
End Function
```

入力が 9 と 0.125 の場合、CLI は `6.75` を出力します。関数結果を読み出す本体では
`Round` を含む呼び出し、分岐、条件付きコンパイルは対象外です。
この範囲の Microsoft VBA 実行結果は未確認です。

局所変数のない `Option Explicit` の実行入口では、単一の複数行 `If` と
`Else` も使えます。互いに異なる必須のスカラー `ByVal Double` 仮引数二つを
裸の名前で `>` により比較し、各腕で Double の関数結果に一度代入します。
両方の右辺を仮引数の裸の名前にするか、両方を異なる二つの仮引数の裸の名前による
一層の減算にします。各減算は記述した左右の順序で計算します。たとえば、
`paid > due` なら `paid - due`、そうでなければ `due - paid` を代入すると、
128 と 120 はどちらの引数順でも 8 を返します。選ばれた腕の代入だけを実行します。

裸の名前と減算を片腕ずつにする形、同じ仮引数同士の減算、代入内の他の演算子、
リテラル、括弧、連鎖式、呼び出し、関数結果の読み出し、追加の文、`ElseIf`、
入れ子、条件付きコンパイルは対象外です。これらの形の Microsoft VBA 実行挙動は未測定です。

二つの Double 仮引数を持つ直線の実行形式では、宣言済みの Double 局所変数に
Integer の二項式を代入できます。式には 0～32767 の十進整数リテラル、括弧、
二項演算子 `+`、`-`、`*` が使えます。例えば `fixedFee = (10 + 2)` は
Integer で最後まで計算し、右辺全体の位置で1命令を使って Double に変換してから
格納します。Integer 演算がオーバーフローすると、その演算子の位置で変換や格納の
前にゲストエラー 6 が発生します。既存の結果再読を含む直線本体でも使えます。
関数結果への代入には引き続き Double の式が必要です。

同じ実行入口で、終端の `If` の前にスカラー Double の局所変数を一つ宣言し、
一度だけ代入できます。代入の右辺には裸の仮引数名二つと `+`、`-`、`*` の
いずれか一つを使います。同じ仮引数名を二度使えます。格納済みの局所変数と
仮引数一つを `>` で比較し、左右はどちらの順でも構いません。二つの腕が
比較に使った異なる名前を一つずつ関数結果に代入する形と、両腕が比較に
使った二つの名前の差を関数結果に代入する形を扱います。減算の左右の順序は
腕ごとに指定できます。局所変数の計算が失敗した場合は比較に進みません。

```vb
Option Explicit
Public Function CappedCharge(ByVal units As Double, ByVal cap As Double) As Double
    Dim charge As Double
    charge = units + units
    If charge > cap Then
        CappedCharge = cap
    Else
        CappedCharge = charge
    End If
End Function
```

9 と 12 を渡すと CLI は `12`、4 と 12 では `8` を出力します。等値では
`Else` を実行します。この局所変数を使う形では両腕に裸の名前が必要です。

`Option Explicit` のある標準モジュールの明示的な Public Function に、
呼び出し元の Variant 配列と Long の添字を渡せます。仮引数はどちらも必須の
スカラー `ByVal` です。本体は `VarType(配列(添字))` を Long の関数結果に、
または `CDbl(配列(添字))` を Double の関数結果に直接代入する一文です。
`CDbl` は選択された要素だけを変換します。String には既存の ASCII 十進表記と
大文字 E の指数表記の規則を適用し、UTF-16 コード単位ごとに命令予算を1消費します。

```vb
Option Explicit
Public Function ItemKind(ByVal prices As Variant, ByVal i As Long) As Long
    ItemKind = VarType(prices(i))
End Function
```

```sh
vba run ItemKind.bas --entry ItemKind --args '[{"type":"Variant","subtype":"Variant()","lower":-1,"values":[{"type":"Long","value":10},{"type":"String","value":"20"}]},0]'
```

この例は `8` を出力します。記述子の `lower` が配列の下限になります。要素に指定できるのは
Long、有限な Double、有効な Unicode の String です。記述子と要素のキーは例にあるものだけを、
大小文字も含めて正確に指定します。範囲外の添字は VBA エラー 9 になります。要素数は
1～4096、全 String 要素の合計は UTF-8 で 65,536 バイト、UTF-16 で 32,768 コード単位までです。
JSON は 262,144 バイト、コンテナーの深さは4までです。実行入口で要素数と UTF-16 コード単位数の
合計を命令予算から差し引きます。

必須の `ByVal Variant` 引数を一つ取り `Double` を返す `Public Function` では、
同じ記述子だけを引数に指定できます。読み取り専用配列を `Long` のカウンターで
`LBound` から `UBound` まで反復し、`IsNumeric` が真の要素を `CDbl` で変換して
`Double` の局所変数に加算できます。数値文字列には既存の制限が適用されます。

必須のスカラー `ByVal Variant` と `ByVal Double` をこの順に取り、Double を返す
Public Function では、上記の小計処理を最上位の結果式と組み合わせられます。
結果式では Double の局所変数と率を読み取り、括弧・上記の算術演算・`Round(D, 2)`
を使えます。この署名では `(` の直後、仮引数間のカンマの直後、`)` の直前に
明示的な行継続を一つずつ置けます。率にはタグ付き Double オブジェクトを渡します。
タグのない JSON 整数は従来どおり Long の添字として扱います。

たとえば、数値行を `total` に合計し、結果に `Round(total * (1 + rate), 2)`
を代入する `CalculateTotal` は、次の入力で `33` を出力します。

```sh
vba run CalculateTotal.bas --entry CalculateTotal --args '[{"type":"Variant","subtype":"Variant()","lower":0,"values":[{"type":"Long","value":10},{"type":"String","value":"20"},{"type":"String","value":"x"}]},{"type":"Double","value":0.1}]'
```

混在署名の配列 For ループでは、既存の `If` の各腕も含めて、Double 局所変数を
更新する和の左右に `Round(P, 2)` を置けます。第1引数には Double 局所変数、
率、現カウンターが指す同じ配列要素の `CDbl` を一つだけ指定するか、これらを
括弧と乗算で組み合わせます。同じ和に独立した丸め項を複数置けます。外側の括弧を
除いた更新式の根は加算です。局所変数への Round の直接代入、Round の入れ子、
丸め項の外の率参照や積は局所更新では受け付けません。この規則には混在署名が必要です。

数値の明細ごとに手数料を丸めてから加算する例を `LineFees.bas` に保存します。

~~~vb
Option Explicit
Public Function LineFees(ByVal amounts As Variant, ByVal rate As Double) As Double
    Dim i As Long
    Dim fees As Double
    For i = LBound(amounts) To UBound(amounts)
        If IsNumeric(amounts(i)) Then
            fees = fees + Round(CDbl(amounts(i)) * rate, 2)
        End If
    Next i
    LineFees = fees
End Function
~~~

~~~sh
vba run LineFees.bas --entry LineFees --args '[{"type":"Variant","subtype":"Variant()","lower":1,"values":[{"type":"Long","value":1},{"type":"String","value":"n/a"},{"type":"Double","value":1}]},{"type":"Double","value":0.125}]'
~~~

出力は `0.24` です。2件の数値行がそれぞれ 0.125 になり、0.12 に丸められてから
加算されます。集計後に一度だけ丸めると 0.25 になります。

次の例を `InvoiceNet.bas` に保存します。Double 引数が二つの実行入口では、実行文に先立つ単一変数の `Dim ... As Double` 宣言を使えます。各局所変数には読み出し前に代入が必要で、少なくとも一度は読み出します。この例の出力は `7.88` です。

~~~vb
Option Explicit
Public Function InvoiceNet(ByVal amount As Double, ByVal rate As Double) As Double
    Dim fee As Double
    fee = Round(amount * rate, 2)
    InvoiceNet = amount - fee
End Function
~~~

~~~sh
vba run InvoiceNet.bas --entry InvoiceNet --args '[{"type":"Double","value":9},{"type":"Double","value":0.125}]'
~~~

Double 引数が二つの実行入口と上記の Variant/Double の結果式では、
修飾されず同名宣言に隠されていない `Round(D, 2)` を Double のオペランドとして使えます。第1引数は別の `Round` を含まない
Double の式で、第2引数はリテラルトークン `2` です。有限の binary64 値を
厳密に最寄りの百分の一へ中点偶数丸めし、Double に戻します。ゼロの符号も
保持します。これは vba-go の実行契約です。この挙動の Microsoft 実行確認と
strict 比較はともに0件です。

割引を適用する場合は、同じ最上位の結果代入に `Round(total * (1 - rate), 2)`
を使えます。小計ループでは選択した行の値を加算します。

減算時の Integer/Double の昇格は既存の実行プロファイルと VBA の減算演算子の
解説に基づきます。参照している MS-VBAL リビジョン 3.0 の混在実効型表には
Double に関する空欄があります。

## 対応範囲と証拠

通常compileはproject/referenceの証拠不足があれば`indeterminate`を残します。
`standard-module-body-v1`は小さなSub本文、`single-module-long-function-v1`と追加の
`single-module-long-function-features-v1`は閉じた静的範囲です。限定範囲のvalidはproject全体の
validを意味しません。JSON schema 1/2/3はローカル契約です。lowering/runtime supportと
`microsoft_observation`は別の項目です。

実行はLong/Double/Boolean/String/Variantの一部演算、制限付きループ・呼び出し・配列・組込みを
入力ごとの適用条件の下で扱います。未対応を明示し、guest実行時エラー、未対応、cancel、資源上限、
内部失敗を区別します。全coercion・locale・object lifetime・host・言語網羅は主張しません。

限定された[String selector例](internal/compile/testdata/formal-string-selector.bas)では、
Longを返すPublic Functionの唯一の必須・明示・scalar `ByVal String`仮引数を、
既定Binaryで単一の文字列リテラルCaseと末尾Elseに分類します。元の仮引数を読むため、
`"A"`は3、`" A "`は7です。この仮引数selector経路だけを公開入口に限定し、
既存の先行String局所selectorと適格helper呼び出しの動作は維持します。
Case全般、明示比較mode、追加署名はこの拡張の範囲外です。

限定された[String copy例](internal/compile/testdata/public-string-copy.bas)では、既存のPublic Functionの
必須・明示・scalar `ByVal String`仮引数の裸名を、直接procedure bodyの先行一意String局所へコピーします。
元の値、別の局所storage、既存callabilityを保持し、適格なPublic内部呼出しをentry-onlyにはしません。
括弧と空文字連結は既存の独立経路のままです。仮引数への書込、後方局所、structured-child配置、
追加署名をこのコピー経路から許可することはありません。

限定された[String result-to-local例](internal/compile/testdata/string-result-local.bas)では、
現在のFunctionのString結果を単一`&`で一度読み、直接bodyの先行一意scalar String局所へ代入します。
既存の適格Functionは一つの必須・明示scalar `ByVal String`仮引数を持ちます。
裸の結果名は左右どちらでもよく、他方はStringリテラル、適格仮引数、先行局所です。
宛先局所を他方にも使う場合はstore前の旧値を読み、後から結果を書き換えても保存局所を保ちます。
括弧、結果の二回読出し、長いlocal宛てchain、新child配置は追加せず、
既存own-result chainとcallabilityは維持します。

限定された[String result-copy例](internal/compile/testdata/string-result-copy.bas)では、
直接bodyの単純なAssignment/Letに限り、同一Functionの裸のString結果を、別の先行一意scalar String局所へコピーします。
同じく必須・明示scalar `ByVal String`仮引数を一つ持つ適格Functionに限り、既存のPublic entryまたは既にcall可能なPrivate helperへ適用します。
括弧、別Function名、call、child body、一般lookupや署名の拡張は対象外です。

固定リテラルの連結では、`"[" & Main & "]"` を直下代入の RHS 全体として、
同じ Function 内の別の先行一意 scalar String 局所に保存できます。
裸の String 結果コピーと同じ String entry または既に呼び出せる Private helper の署名が必要です。
左結合の二連結で結果を中央から一度だけ読み、両端には空文字列と引用符のエスケープを含む通常の String
リテラルを使えます。明示的な Let は同じ代入に正規化される場合に使えます。
結果の別位置、他の変数を端に置く式、括弧、子ブロック内の代入は対象外です。

明示的な Public Function が Long を返し、必須の明示スカラー引数を
`ByVal String`、`ByVal Long` の順に取る場合、手続き直下の `saved = Main`
で現在の Long 結果を先行する別の一意なスカラー `Dim ... As Long` 局所へ
退避できます。既存の正規化で同じ代入になる明示 Let も対象です。
初期 Long 0 を含む現在のフレームの値をコピーするので、その後に
Function の結果を上書きしても退避値は保たれます。別文には既存の
二項算術の規則が適用されます。

限定された[Trim$実引数の例](internal/compile/testdata/trim-actual.bas)と
[片側trimの例](internal/compile/testdata/trim-sides-actual.bas)では、一つのpositional
`Trim$(leaf)`・`LTrim$(leaf)`・`RTrim$(leaf)`を、同moduleの一意・unqualifiedなPrivate Functionへ直接渡します。
helperは一つの必須・明示scalar `ByVal String`仮引数とLong結果を持つ既存署名です。
直接bodyの代入whole RHSがそのcallで、宛先は既存own Long結果又は先行一意Long局所です。
選択した非shadowed intrinsicは適格String仮引数・先行一意String局所・通常Stringリテラルを一度評価し、
既存ByVal frameが値を一度コピーします。括弧・連結・nested operand、別intrinsic、named expression actual、
このprofileでのPublic helper call、新child配置は追加しません。既存bare/literal call、Private String戻りhelperの
expression actual、既存署名・body制約は維持します。元sourceから決めたIDを持つ三つのsuffixed名だけの閉集合で、
unsuffixed名は対象外です。順に両端・左端・右端のU+0020を除き、tab/NBSPとUTF-16単位を保持します。
scanとcopyの費用はintrinsicごとに異なる場合があります。

明示的な Public Function が一つだけある標準モジュールでは、必須の
`ByVal String` 仮引数と String 戻り値を持ち、先行する String 局所宣言だけで
すべての読み書き先が確定する場合に、`Option Explicit` を省略しても実行できます。
直接代入ではリテラル、宣言済み変数の読み取り、括弧、`&`、`Trim$`、`UCase$` を
組み合わせられます。`UCase$` は ASCII の英小文字を大文字にし、非 ASCII の値は
呼び出し位置で拒否します。プロジェクト全体の検証とロケール依存の大文字変換は対象外です。

同じ宣言済み String 関数の実行では、非修飾の `UCase$` または `LCase$` の原文照合を
通過した引数の中で `Left$` と `Right$` を使えます。
どちらも、対応する String 式に続けて、0 から 32767 までの符号なし ASCII 十進 Integer
トークンを一つ位置指定します。`Left$` は先頭、`Right$` は末尾を UTF-16 単位で取り出します。
各大小変換は、取り出した部分や連結した部分からなる自身の引数を処理します。
同じ宣言済み String の実行プロファイルでは、大小変換の引数の外側でも部分選択ができます。
第1引数には、必須の `ByVal String` 仮引数、または同じ関数で代入済みの String 局所変数の
名前を単独で指定します。長さの指定は同じです。`Option Explicit` は任意です。

```vb
Public Function RegionCode(ByVal raw As String) As String
    RegionCode = UCase$(Left$(Trim$(raw), 2))
End Function
```

```sh
vba run RegionCode.bas --entry RegionCode --args '["  jp-042  "]'
```

コマンドは `"JP"` を出力します。
[OrderTail の例](internal/compile/testdata/order-tail.bas)では `Right$` を使い、`"  po-7az  "` から
`"7AZ"` を得ます。[RouteKey の例](internal/compile/testdata/route-key.bas)では先頭と末尾を
組み合わせ、`"  jp-042-b7x  "` から `"JP-B7X"` を得ます。

[RawRoute の例](internal/compile/testdata/raw-route.bas)では、代入済みの局所変数 `code` の
先頭と末尾を取り出します。文字の大小を保ち、入力 `"  Jp-042-b7X  "` から `"Jp-b7X"` を返します。

#### ASCII のアカウントキーを作る

実行モードでは、必須のスカラー `ByVal String` 引数1つと `String` 戻り値を持つ
明示的な `Public Function` 1つの標準モジュールで、直接代入の式に非修飾の
`LCase$` を使えます。`Option Explicit` は任意です。先行する `Dim ... As String`、
位置指定の String 引数、および既存の宣言済み String 式を組み合わせられます。

```vb
Option Explicit
Public Function AccountKey(ByVal raw As String) As String
    AccountKey = "acct:" & LCase$(Trim$(raw))
End Function
```

```sh
vba run AccountKey.bas --entry AccountKey --args '["  AbC-07  "]'
# "acct:abc-07"
```

`LCase$` は ASCII の `A` から `Z` を変換し、他の ASCII 単位はそのまま返します。
引数の UTF-16 単位に非 ASCII があれば呼び出し位置で未対応になります。
結果の String は独立した値です。[MixedRoute の例](internal/compile/testdata/mixed-route.bas)
では `LCase$(Left$(code, 2))` と `UCase$(Right$(code, 3))` を使い、
`"  Jp-042-b7X  "` から `"jp-B7X"` を得ます。静的チェックと Basic 実行は従来どおりです。

実行時の入口として、明示した必須スカラー `ByVal String` 仮引数を二つ受け取り、
宣言順に引数を対応させて String を返す関数にも対応します。属性が空と確認済みの標準
モジュールに明示的な Public Function を一つ置きます。`Option Explicit` は省略できます。
先頭に宣言した String 局所は最初の代入以降に読み取れます。再代入の右辺は直前の値を
読み取ります。仮引数は読み取り専用です。既存の型付き文字列式を使った直線の代入と Let
に対応します。直接の `Left$` と `Right$` は仮引数または格納済み String 局所と、
0〜32767 の単一整数トークンを受け取ります。関数結果の読み取りと別手続きの呼び出しは
対象外です。

```sh
vba run internal/compile/testdata/DispatchLabel.bas --entry DispatchLabel --args '["  Jp-East  ","  PK-9Qa  "]'
```

結果は `"Jp-9Qa"` です。実行時はソースの検査に先立ち、各入力の UTF-8 を宣言順に検査し、
UTF-16 コード単位数を入力に使える残額と照合します。各コード単位は VM が仮引数の
スロットへコピーするときに一度だけ課金されます。

限定された[named Stringリテラルの例](internal/compile/testdata/named-string-literal.bas)では、
通常の括弧なしStringリテラル一つとpure Long裸名一つを、両方namedで同moduleの一意な
Private `ByVal String, ByVal Long`・Long戻りFunctionへ渡します。直接bodyのwhole RHS代入で、
宛先はown Long結果又は先行一意Long局所、label順序は両方に対応します。
空文字・escaped quote・Unicodeは既存decoderを使います。一般の引数known/unknownは維持し、
独立した構文候補だけでbindingを確定しません。同じ適格配置・署名では、Stringリテラル一つと
既知String/Long/Boolean名zero〜twoの一〜三実引数を、最終実行gateより先に既存source順
association診断へ送ります。正しいlabelのBooleanやmapped型不一致は未対応のままです。
既存name-only診断とpositional成功を維持し、一般式・named Longリテラル・新署名・coercion・
call statement・qualified call・array・child配置は追加しません。

[設計](docs/architecture.md)、[仕様inventory](conformance/spec/README.md)、
[公開検証範囲](conformance/PUBLIC_SCOPE.md)を参照してください。Microsoft実機観測、ブック、
rawログ、実機採取ツールは含めません。合成比較はOracle replayの代替証明ではありません。
2026-12-19にLinux/amd64の非root Docker、Go 1.26.1、CGO/GCC 12.2.0、Python 3.11.2で
整形・全package Go test/vet/build・公開Python 53 tests・17仕様fixture整合・packaging・CLI
help/compile/run smokeが成功しました。Goはsubtestを含む4,062 pass event、testのある11 package、
既存の外部fixture依存skip 2件です。内部実装の検査であり、VBA互換性の実証ではありません。
公開sourceと実行済sourceの差は文書と検証scope metadataのみで、製品・依存定義・試験・fixtureは
byte同一です。文書更新後にinventory/packagingを再検査し、全Go suiteは文書変更だけのために反復していません。
Windows/macOS、remote CI、Microsoft Oracle replay（公開記録0件）、binary配布とlicense closureは未検証です。
初期container設定失敗は別記録として保全し、成功したrunには含めていません。

保存済み runtime v1 の比較では、ソース、入口名、型付き String の引数と戻り値、
宣言および観測した効果の名前と String 値を可逆な UTF-8 で扱います。
表現できない値を含む記録は比較不能です。採取時に元の値を保持できない場合は、
観測を保留します。[runtime v1 の比較契約](conformance/PUBLIC_SCOPE.md#saved-runtime-v1-comparison)

## CIとライセンス

CI案はmain向けPR/main pushをUbuntuで検査し、信頼済みmainの手動実行でWindows/macOSも
検査します。release前およびCGO/OS変更時に利用してください。CI成功の実績はありません。
初期状態ではcache/artifactの公開を行いません。[貢献手順](CONTRIBUTING.md)、
[セキュリティ](SECURITY.md)、[MIT](LICENSE)、[第三者notice](THIRD_PARTY_NOTICES.md)を参照してください。
