# json-similarity

English | [日本語](./README.ja.md)

A CLI that computes JSON shape similarity using the Jaccard coefficient and emits a summary intended to be fed to an AI agent for type-definition generation. Implemented with the Go 1.26 standard library only — no external dependencies.

## Build

```sh
# Go 1.26 is required
go version

# Local build
go build -o json-similarity .

# Size-optimized release build
go build -ldflags="-s -w" -trimpath -o json-similarity .

# Or install directly
go install github.com/mktbsh/json-similarity@latest
```

If you find the binary name long to type, a shell alias is the practical fix:

```sh
# in ~/.zshrc or similar
alias jsim=json-similarity
```

## Usage

```sh
# Each file is treated as one sample
json-similarity user1.json user2.json user3.json

# Provide all samples as a single JSON array
json-similarity --input=records.json --threshold=0.7

# Read from stdin (NDJSON → array via jq)
cat events.ndjson | jq -s '.' | json-similarity -i -

# JSON output, easier for further programmatic processing
json-similarity --format=json -i samples.json > analysis.json

# Force indented JSON when piping (override the auto-compact default)
json-similarity --format=json --beautify -i samples.json | less

# Force compact JSON in an interactive terminal (saves tokens for AI prompts)
json-similarity --minify -i samples.json | pbcopy
```

Run `json-similarity --help` for the full option list.

## Why

API responses — especially from GraphQL endpoints — change shape frequently and unpredictably across record types. Hand-written struct definitions silently break when fields appear, disappear, or move to a different variant. This tool helps you:

1. Collect a batch of real responses (say, 100 records of one resource type, 20 of another).
2. Cluster them by structural similarity to recover the underlying variants (e.g. `User | DeletedUser | SuspendedUser`).
3. Hand the resulting summary to an AI agent, which produces accurate discriminated unions instead of the over-flattened types you'd get from feeding raw JSON.

The clustering, required/optional analysis, and discriminator detection happen in this tool. The naming, branding, and final type design happen in the AI step. Splitting the work this way keeps the AI's context small and its output focused.

## Design

### CLI design (clig-aligned)

- `-h` / `--help` / `-help` all show help. Help is printed even when other flags are invalid, by short-circuiting on `-h` before flag parsing.
- No-args invocation prints help and exits 0 — never hangs, never errors.
- Only analysis output goes to `stdout`; warnings, errors, and status messages go to `stderr`.
- Exit codes: `0` = success, `1` = runtime error (file not found etc.), `2` = usage error (bad flag).
- Pass `-` to read from stdin. If stdin is a TTY, the program errors immediately with a hint instead of hanging.
- Both `--flag=value` and `--flag value` are accepted.
- Flags and positional arguments are order-independent: `json-similarity a.json --threshold=0.7` works.
- JSON formatting auto-detects: indented when stdout is a TTY, compact when piped or redirected. Override with `--beautify` or `--minify`.

### Standard library only

- Argument parsing: `flag` package + a small order-independent reorderer.
- JSON: `encoding/json`.
- Sorting: `slices.SortFunc` / `slices.Sorted` (Go 1.21+, iter-based).
- Map iteration: `maps.Keys` (Go 1.23+).

Zero external dependencies — `go install` ships the whole tool.

### Pipeline

```
ProfileOf(value)                   expand each sample into a (path, kind) set
  ↓
Cluster(profiles, threshold)       cluster via Jaccard similarity + Union-Find
  ↓
Summarize(profiles, group)         per-cluster required / optional fields
  ↓
FindDiscriminators(profiles, ...)  detect fields that distinguish clusters
  ↓
WriteMarkdown / WriteJSON          format for AI prompt or downstream processing
```

## Tests

```sh
go test ./...
go test -race -cover ./...
```

## Output example

For input mixing `type: "User"` and `type: "DeletedUser"` samples (a common API response pattern where deleted records are returned as a tombstone rather than omitted):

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

Feed this summary to Claude (or any LLM) to generate a discriminated union like `type Response = User | DeletedUser`.

## Limitations

- For arrays containing heterogeneous element types (e.g. GraphQL union arrays), the tool records that multiple kinds appear under the `[*]` path but does not split them into separate per-element schemas.
- `encoding/json` decodes numbers as `float64` by default, so integers outside the `int64` range lose precision. Switch to `json.Decoder.UseNumber()` if this becomes an issue.
- All distinct primitive values are retained for sample display and enum detection — no reservoir sampling. With 100k samples and high-cardinality fields like IDs, memory usage grows. Pre-thin the input if needed.
