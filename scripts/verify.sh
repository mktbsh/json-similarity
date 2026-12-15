#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
dirty=$(gofmt -l main.go main_test.go internal)
if [ -n "$dirty" ]; then printf 'Run gofmt on:\n%s\n' "$dirty" >&2; exit 1; fi
go vet ./...
go test -race -cover ./...
go build -trimpath -o dist/json-similarity .
sh scripts/smoke.sh
