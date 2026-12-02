#!/usr/bin/env bash
# The end-of-phase gate (docs/roadmap.md): formatting, vet, lint, tests with
# the race detector, dependency rules and vulnerability scan.
set -euo pipefail
cd "$(dirname "$0")/.."

echo "== gofmt"
unformatted=$(gofmt -l .)
if [[ -n "$unformatted" ]]; then echo "needs gofmt:"; echo "$unformatted"; exit 1; fi

echo "== go vet"
go vet ./...

echo "== staticcheck"
go run honnef.co/go/tools/cmd/staticcheck@2025.1.1 ./...

echo "== go test -race"
go test -race -count=1 ./...

echo "== depcheck"
scripts/depcheck.sh

echo "== govulncheck"
go run golang.org/x/vuln/cmd/govulncheck@v1.1.4 ./...

echo "all checks passed"
