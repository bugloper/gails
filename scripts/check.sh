#!/usr/bin/env bash
# The end-of-phase gate (docs/roadmap.md): formatting, vet, lint, generated
# code, tests with the race detector (against PostgreSQL), dependency rules
# and vulnerability scan.
set -euo pipefail
cd "$(dirname "$0")/.."

# Database tests skip without it; the gate must not pass silently.
if [[ -z "${GAILS_TEST_DATABASE_URL:-}" ]]; then
	echo "GAILS_TEST_DATABASE_URL is not set (e.g. postgres:///gails_test after createdb gails_test)"
	exit 1
fi

echo "== gofmt"
unformatted=$(gofmt -l .)
if [[ -n "$unformatted" ]]; then echo "needs gofmt:"; echo "$unformatted"; exit 1; fi

echo "== go vet"
go vet ./...

echo "== staticcheck"
go run honnef.co/go/tools/cmd/staticcheck@2025.1.1 ./...

echo "== generated code is current"
for dir in examples/blog-api/app/models bench/benchmodels internal/gen/ormgen/testdata/models; do
	go run ./cmd/gails generate models -check "$dir" >/dev/null
done

echo "== go test -race"
go test -race -count=1 ./...

echo "== depcheck"
scripts/depcheck.sh

echo "== govulncheck"
go run golang.org/x/vuln/cmd/govulncheck@v1.1.4 ./...

echo "all checks passed"
