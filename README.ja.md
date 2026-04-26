# json-similarity

[English](./README.md) | 日本語

JSON 構造類似度を Jaccard 係数で計算し、AI エージェントに渡す型定義生成サマリを出力する CLI。Go 1.26 標準パッケージのみで実装。

## ビルド

```sh
# Go 1.26 が必要
go version

# ローカルビルド
go build -o json-similarity .

# サイズ最適化したリリースビルド
go build -ldflags="-s -w" -trimpath -o json-similarity .

# 直接インストール
go install github.com/mktbsh/json-similarity@latest
```

長いタイポを避けたい場合は shell alias を設定するのが現実的:

```sh
# ~/.zshrc など
alias jsim=json-similarity
```

## 使い方

```sh
# 各ファイルを 1 サンプルとして
json-similarity user1.json user2.json user3.json

# JSON 配列を 1 ファイルにまとめて
json-similarity --input=records.json --threshold=0.7

# stdin から (NDJSON → 配列に変換)
cat events.ndjson | jq -s '.' | json-similarity -i -

# AI に渡しやすい JSON 出力
json-similarity --format=json -i samples.json > analysis.json

# パイプ時でもインデント整形を強制 (auto-compact のデフォルトを上書き)
json-similarity --format=json --beautify -i samples.json | less

# 対話ターミナルでも minify を強制 (AI に貼る前提でトークン節約)
json-similarity --minify -i samples.json | pbcopy
```

## 設計

### CLI 設計 (clig 準拠)

- `-h` / `--help` / `-help` 全て help を表示。他フラグが不正でも先に help が出る
- 引数なしで起動 → help を表示して exit 0 (ハングしない、エラーにしない)
- `stdout` には解析結果のみ。警告・エラー・ステータスは `stderr`
- exit code: `0`=成功 / `1`=ランタイムエラー (ファイル不在等) / `2`=引数の誤用
- `-` を渡せば stdin から読む。stdin が TTY のときは即座にエラー
- `--flag=value` と `--flag value` の両形式を受け付ける
- 位置引数とフラグの順序非依存。`json-similarity a.json --threshold=0.7` でも動く
- JSON 整形は自動判定: stdout が TTY のとき整形、パイプ/リダイレクトのとき minify。`--beautify` / `--minify` で明示上書き可能

### 標準パッケージのみ

- 引数解析: `flag` パッケージ + 自前の order-independent reorderer
- JSON: `encoding/json`
- ソート: `slices.SortFunc` / `slices.Sorted` (Go 1.21+, iter ベース)
- マップキー走査: `maps.Keys` (Go 1.23+)

外部依存ゼロなので `go install` 一発で配布できる。

### コア構造

```
ProfileOf(value)                   各サンプルを (path, kind) 集合に展開
  ↓
Cluster(profiles, threshold)       Jaccard 係数 + Union-Find でクラスタリング
  ↓
Summarize(profiles, group)         クラスタごとに required / optional を集計
  ↓
FindDiscriminators(profiles, ...)  クラスタ判別フィールドを検出
  ↓
WriteMarkdown / WriteJSON          AI プロンプト用に整形
```

## テスト

```sh
go test ./...
go test -race -cover ./...
```

## 出力例

入力に `type: "User"` と `type: "DeletedUser"` のサンプルが混在している場合 (削除済みユーザを omit せず墓石レコードとして返す API レスポンスでよくあるパターン)。出力自体は英語:

```
# JSON Shape Analysis

Variants: 2

## Discriminator Candidates
- `$.type`: cluster1=[User] / cluster2=[DeletedUser]

## Variant 1 (3 samples)

### Required
- `$`: object
- `$.type`: string (e.g. User)
- `$.id`: string (e.g. u_1, u_2, u_3)
- `$.name`: string (e.g. Alice, Bob, Carol)
- `$.email`: string (e.g. alice@example.com, bob@example.com, carol@example.com)

### Optional
- `$.verified`: boolean [present in 33% of samples] (e.g. true)

### Representative Sample
...

## Variant 2 (1 sample)

### Required
- `$`: object
- `$.type`: string (e.g. DeletedUser)
- `$.id`: string (e.g. u_4)
- `$.deleted_at`: string (e.g. 2025-04-12T10:30:00Z)
```

このサマリを Claude などに渡して `type Response = User | DeletedUser` のような discriminated union を生成させる運用を想定している。

## 制約

- 配列内ヘテロ要素 (GraphQL Union 配列など) は要素ごとに kind が分かれる旨だけ集計する
- `encoding/json` がデフォルトで数値を `float64` にデシリアライズするため、`int64` に収まらない大きな整数は精度が落ちる。これが問題になるユースケースが出たら `json.Decoder.UseNumber()` への切り替えを検討
- 値カーディナリティを抑制したサンプリングはしておらず、全 distinct 値を保持する。10 万サンプルの ID フィールドなどではメモリを消費するので、必要なら入力前に間引くこと
