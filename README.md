# json-similarity

English | [日本語](README.ja.md)

Compare two captured API responses, find places where a client can break, and generate a TypeScript candidate for review. Local Go CLI; no network calls or third-party Go dependencies. The examples are synthetic, not a live X/Twitter schema.

## Fix a GraphQL client

Build from this checkout (Go 1.26.2+). Capture successes from the **same operation, selection set, variables, flags and comparable sample populations**. Separate authorization errors, pagination differences and partial results before comparing.

```sh
go build -o dist/json-similarity .
jsim=./dist/json-similarity
old=examples/timeline-before.json
new=examples/timeline-after.json
"$jsim" diff --graphql "$old" "$new" --fail-on never
"$jsim" types --graphql --name TimelineResponse "$old" "$new" > timeline.candidate.ts
```

The example reports three risks. For the `Tweet` case, `legacy.full_text` now needs a null guard, and `favorite_count` was present in only 1 of 2 tweets. The new `TweetUnavailable` case needs a separate branch, not a global widening of all Tweet fields.

```ts
import type { TimelineResponse } from "./timeline.candidate";
type Result = TimelineResponse["data"]["timeline"]["entries"][number]["result"];
export function label(row: Result): string {
  switch (row.__typename) {
    case "Tweet": return row.legacy.full_text ?? "(text unavailable)";
    case "TweetUnavailable": return "(unavailable)";
    default: { const exhaustive: never = row; return exhaustive; }
  }
}
```

Try that consumer in the same directory. Run your project's TypeScript checker (`tsc --strict --noEmit`) and decoder tests before moving the changes into your client. One input to `types` models only that capture. Multiple inputs **merge observations**: both old and new clients' payloads can be represented during a rollout, but merging may also admit combinations never observed. No source files are modified.

`--graphql` accepts the ordinary JSON response envelope, retains `{data}` only, and groups objects by string `__typename`. It requires an object-valued `data`; a nonempty or malformed `errors` field rejects the whole invocation with exit 1 and no report. This is a conservative success-only policy. Partial data plus errors is valid GraphQL: track it separately with ordinary `diff` / `types --discriminator __typename`. Incremental delivery and multipart responses are not decoded.

## CI and input modes

```sh
# Nonzero on risk; never replace the baseline before reviewing this report.
"$jsim" diff --graphql --format json "$old" "$new" > drift.json
# Ordinary REST, arrays preserved:
"$jsim" diff examples/before.json examples/after.json --fail-on never
# Multiple captured responses per side:
"$jsim" diff --samples old-array.json new-array.json
"$jsim" diff --ndjson previous.ndjson - < current.ndjson
```

- By default each file is one response, including a root array. `--samples` unwraps one nonempty array per file; `--ndjson` consumes one response per nonblank line. One mode applies to all paths. Use `-` once for stdin. UTF-8, optional leading BOM, no duplicate keys or trailing values, maximum depth 256.
- `diff` emits text or versioned JSON (`--format json`, `--beautify` / `--minify`). Only reports go to stdout. `--fail-on breaking` (default) returns **3** on observed breaking changes, `any` on any change, `never` on none of them. Exit 0 otherwise, 1 for invalid input or I/O, 2 for usage. Use the compiled executable: `go run` remaps status codes.
- `types FILE...` emits a readonly TypeScript alias (`--name ApiResponse` by default; uppercase ASCII initial, ASCII alphanumerics and underscores, except Record and ReadonlyArray). No examples or scalar values are printed by default. Property names, including dynamic keys, are visible. `--discriminator KEY` and `--graphql` explicitly reveal the selected tag values and are mutually exclusive. Pick low-cardinality public labels only. Missing or non-string tags stay in an untagged branch.
- `analyze [-i samples.json] [FILE...] [-t 0.85] [-f json|markdown]` preserves exploratory Jaccard clustering. Legacy invocations without a subcommand also work. Only `--show-values` restores raw samples/discriminator values; never use it with secrets. The legacy summary counts paths per whole sample, not per array member. Pairwise comparisons are quadratic. Use `diff` and `types` for client changes.

## Interpreting evidence

`$.items[*].price` describes an element property, not a particular index. Literal keys use JSON-quoted brackets when needed, e.g. `$["a.b"]`. Tag selectors are descriptive paths, not executable queries. Presence counts are relative to observed **object parents in the same variant**, not all root responses. Changes count findings, not unique paths.

| Severity | Observed evidence |
| --- | --- |
| breaking | Previously always-present field absent at least once, new kind (including null), new tagged branch |
| review | Previously optional field or branch not observed, no array elements on one side |
| compatible | New field, fewer observed kinds, formerly optional field now always present |

Assumes a response reader that ignores extra fields; strict decoders may need `--fail-on any`. Empty arrays yield unknown element types. Order, length, scalar value changes, untagged enum changes, ID precision, formats, renamed fields and semantic constraints are not inferred. Missing samples are **not** evidence of an upstream contract guarantee. Compare repeated captures and review before updating baselines.

## Development

`sh scripts/verify.sh` (or `mise run verify`) checks formatting, vet, race tests, build and process-level CLI fixtures. Race tests require a C compiler. `mise run bench` measures decoding and comparison of two synthetic inputs; `mise run fuzz` checks equivalence of direct and materialized decoding.

`internal/shape` accumulates observations at each structural path, then compares sorted keys or writes TypeScript. It bypasses clustering. Untagged decoding aggregates directly from tokens; tagged mode materializes each response to allow late discriminators. The raw file is buffered for UTF-8 validation; prefer NDJSON for large captures. Distinct keys and tags still use memory.
