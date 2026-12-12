#!/usr/bin/env bash
# Runs every check: generated code and reference pages up to date, formatting, vet, staticcheck,
# tests (race detector on). "tools/check.sh --all" also runs the tests on the oldest supported Go (1.23).
set -euo pipefail
cd "$(dirname "$0")/.."

echo "== generated code"
go run ./internal/generate -check
echo "== reference pages"
go run ./internal/genref -check
echo "== gofmt"
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then echo "not formatted: $unformatted"; exit 1; fi
echo "== go vet"
go vet ./...
echo "== staticcheck"
staticcheck ./...
echo "== tests"
go test -race -count=1 ./...
if [ "${1:-}" = "--all" ]; then
  echo "== tests on Go 1.23"
  GOTOOLCHAIN=go1.23.12 go test -count=1 ./...
fi
echo "All checks passed."
