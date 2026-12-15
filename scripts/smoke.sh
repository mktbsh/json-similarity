#!/bin/sh
# Exercise the compiled executable. Do not use go run: it rewrites status 3.
set -eu
bin=${1:-./dist/json-similarity}
before=examples/before.json
after=examples/after.json
status=0
report=$("$bin" diff "$before" "$after" --format json) || status=$?
test "$status" = 3
printf '%s\n' "$report" | grep -Fq '"breaking":3'
printf '%s\n' "$report" | grep -Fq '"path":"$.items[*].price"'
printf '%s\n' "$report" | grep -Fq '"kind":"became_optional"'
if printf '%s\n' "$report" | grep -Fq 'Tea'; then exit 1; fi
"$bin" diff "$before" "$before" --fail-on any >/dev/null
"$bin" diff "$before" - --fail-on never < "$after" >/dev/null
types=$("$bin" types "$before" "$after" --name Catalog)
printf '%s\n' "$types" | grep -Fq 'readonly "id": number | string;'
printf '%s\n' "$types" | grep -Fq 'readonly "stock"?: number;'
status=0
printf '%s\n' '{"id":1,"id":2}' | "$bin" types - >/dev/null 2>&1 || status=$?
test "$status" = 1
status=0
"$bin" diff "$before" >/dev/null 2>&1 || status=$?
test "$status" = 2
status=0
timeline=$("$bin" diff --graphql examples/timeline-before.json examples/timeline-after.json) || status=$?
test "$status" = 3
printf '%s\n' "$timeline" | grep -Fq 'TweetUnavailable'
printf '%s\n' "$timeline" | grep -Fq 'legacy.full_text'
status=0
"$bin" types --graphql examples/timeline-partial.json >/dev/null 2>&1 || status=$?
test "$status" = 1
echo 'CLI smoke: ok'
