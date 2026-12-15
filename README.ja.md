# json-similarity

[English](README.md) | 日本語

保存済みのAPIレスポンスを比較し、クライアントが壊れそうな箇所とTypeScriptの型候補を出すGo製CLIです。
ネットワーク通信は行いません。Goの外部依存もありません。
サンプルは架空のデータであり、X（Twitter）の現行仕様ではありません。

## GraphQLクライアントを直す

Go 1.26.2以上で、このチェックアウトをビルドします。
同じoperation、選択フィールド、変数、機能フラグで、利用者層やページ位置もなるべく揃えた正常応答を比較してください。
権限エラーや部分応答は別に保管します。

```sh
go build -o dist/json-similarity .
jsim=./dist/json-similarity
old=examples/timeline-before.json
new=examples/timeline-after.json
"$jsim" diff --graphql "$old" "$new" --fail-on never
"$jsim" types --graphql --name TimelineResponse "$old" "$new" > timeline.candidate.ts
```

この例では、次の3件を検出します。

- `Tweet.legacy.full_text` に `null` が現れました。文字列として扱う前に分岐します。
- `Tweet.legacy.favorite_count` は2件中1件で欠落しました。型に `?` を付けて未取得と0件を区別します。
- 新しい `TweetUnavailable` は、通常の `Tweet` の全項目を任意にするのではなく、別の分岐で処理します。

```ts
import type { TimelineResponse } from "./timeline.candidate";
type Result = TimelineResponse["data"]["timeline"]["entries"][number]["result"];
export function label(row: Result): string {
  switch (row.__typename) {
    case "Tweet": return row.legacy.full_text ?? "本文なし";
    case "TweetUnavailable": return "閲覧不可";
    default: { const exhaustive: never = row; return exhaustive; }
  }
}
```

型候補と同じディレクトリに利用例を置き、手元のプロジェクトで `tsc --strict --noEmit` とデコーダーのテストを実行します。
`types` に変更後だけを渡せば現行の観測型、前後両方を渡せば移行期間用の型候補になります。
両方をまとめると未観測の組み合わせも許容し得るため、既存の型を直接上書きせず、差分をレビューしてください。

`--graphql` は通常のJSON応答から `{data}` だけを残し、文字列の `__typename` ごとに集計します。
`data` がオブジェクトではない場合、または `errors` が空配列以外の値を持つ場合は、入力全体を終了コード1で拒否し、レポートを出しません。
GraphQLではデータとエラーの両方を返す部分応答も正当です。正常応答の比較に混ぜず、通常の `diff` や `types` に `--discriminator __typename` を付けて別に扱ってください。
multipartや逐次配信の復元は対象外です。

## CIと入力形式

```sh
# 破壊的変更の候補があれば終了コード3。確認前に基準データを更新しない。
"$jsim" diff --graphql --format json "$old" "$new" > drift.json
# RESTなど、通常のJSON
"$jsim" diff examples/before.json examples/after.json --fail-on never
# 変更前後それぞれに複数の応答を渡す
"$jsim" diff --samples old-array.json new-array.json
"$jsim" diff --ndjson previous.ndjson - < current.ndjson
```

- 通常は1ファイルが1応答です。ルートが配列でも分解しません。`--samples` は空でない配列の各要素を、`--ndjson` は空行を除く各行を1応答として扱います。全ファイルで同じ形式を指定します。標準入力は `-` で1回だけ使えます。入力はUTF-8で、先頭BOMは許容します。重複キー、末尾の余分なJSON、深さ256超はエラーです。
- `diff` はテキスト、または `--format json` でバージョン付きJSONを出します。`--beautify` は整形、`--minify` は圧縮です。標準出力にはレポートだけを出します。`--fail-on breaking`（既定）は破壊的変更候補、`any` は全差分で **3** を返します。`never` は差分だけでは失敗しません。ほかは正常終了0、入出力・JSONエラー1、引数エラー2です。`go run` は終了コードを変えるため、CIではビルド済みバイナリを使います。
- `types FILE...` は読み取り専用のTypeScript型を出します。既定の型名は `ApiResponse` です。`--name` には英大文字で始まる半角英数字とアンダースコアを指定します（RecordとReadonlyArrayは除く）。
- 通常は値を表示しませんが、動的なキーを含むフィールド名は出力します。`--graphql` と `--discriminator KEY` は指定したタグ値を出力するため、個人情報やIDをタグにしないでください。両者は併用不可です。タグ欠損や文字列以外の値はタグなしの分岐に残ります。
- `analyze [-i samples.json] [FILE...] [-t 0.85] [-f json|markdown]` は従来のJaccard係数による探索的な分類です。サブコマンドの省略も可能です。`--show-values` は生の例や識別値を出力するため、秘密情報には使わないでください。分類では配列の各要素ではなくサンプル全体で出現を数え、比較回数は件数の二乗に比例します。型の修正には `diff` と `types` を使ってください。

## 判定の読み方

`$.items[*].price` は配列の各要素の価格です。ドットを含むキーなどは `$["a.b"]` のように表します。
タグを含むパスは表示用であり、実行可能なクエリではありません。
フィールドの出現率は、同じ分岐で**親がオブジェクトだった回数**を分母にします。1つのパスに複数の指摘が付くことがあります。

| 重要度 | 観測した変化 |
| --- | --- |
| breaking | 常に存在したキーの欠落、新たな型やnull、新しい分岐 |
| review | 任意項目や分岐を今回観測できない、片側の配列に要素がない |
| compatible | 項目の追加、型候補の減少、任意だった項目が今回すべてに存在 |

未知のキーを無視するクライアントを想定しています。厳格なデコーダーでは `--fail-on any` も検討してください。
空配列だけでは要素型を決められないため `unknown` とします。
値、件数、順番、タグに指定していない列挙値、IDの精度、日付形式などの意味は比較しません。キーの改名も推定しません。
観測結果はAPIの契約を保証しません。複数回の取得結果と実際の利用箇所を確認してください。

## 開発と検証

`sh scripts/verify.sh` または `mise run verify` で整形、vet、raceテスト、ビルド、実CLI検証を行います。
raceテストにはCコンパイラが必要です。`mise run bench` は合成データ2件の読み込みと比較を、`mise run fuzz` はトークンから直接集計する経路とオブジェクトを構築する経路の一致を検査します。

`internal/shape` はパスごとに型と出現数を集計し、キーをソートして比較・型生成します。
通常の比較はクラスタリングを通さず、JSONトークンを直接集計します。タグを指定した場合は、最後にタグが現れても判定できるよう、応答単位でオブジェクトを構築します。
通常のJSONではUTF-8検証のためファイル全体をメモリに読み込みます。大量の応答には1行ずつ読むNDJSONが適しています。異なるキーやタグの数に応じたメモリは必要です。
