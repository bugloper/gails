#!/usr/bin/env bash
# Enforces the package dependency rules in docs/architecture.md §4.
set -euo pipefail
cd "$(dirname "$0")/.."
mod=github.com/gails/gails
fail=0

# imports PKG: the module-internal packages PKG imports directly.
imports() { go list -f '{{join .Imports "\n"}}' "$mod/$1" | grep "^$mod" | grep -v "^$mod/$1\$" || true; }

# allow PKG ALLOWED...: PKG may only import the listed module packages
# ("" is the root package).
allow() {
	local pkg=$1; shift
	for dep in $(imports "$pkg"); do
		local ok=0
		for a in "$@"; do [[ "$dep" == "$mod${a:+/$a}" ]] && ok=1; done
		if [[ $ok == 0 ]]; then echo "depcheck: ${pkg:-root} must not import $dep"; fail=1; fi
	done
}

allow problem
allow config
allow internal/naming
allow validate problem
allow middleware problem
allow "" config middleware problem validate internal/naming view session asset
allow gailstest
allow orm/dialect
allow orm config problem validate internal/naming orm/dialect
allow migrate "" config orm orm/dialect internal/naming
allow internal/gen/ormgen internal/naming
allow cmd/gails internal/gen/ormgen

# Third-party code is limited to the ADR-0012 list: pgx and what it brings
# (pgpassfile, pgservicefile, puddle, x/sync, x/text) and x/crypto.
ext=$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./... | grep -v "^$mod" |
	grep -Ev '^(github\.com/jackc/(pgx/v5|pgpassfile|pgservicefile|puddle/v2)|golang\.org/x/(sync|text|crypto))(/|$)' || true)
if [[ -n "$ext" ]]; then echo "depcheck: unexpected third-party packages:"; echo "$ext"; fail=1; fi

# Only the database packages link a database driver: the root, gailstest and
# an API without a database stay driver-free (architecture.md §4 rule 1).
for p in . ./gailstest ./examples/todo-api; do
	if go list -deps "$p" | grep -q '^github.com/jackc/'; then echo "depcheck: $p links pgx"; fail=1; fi
done

# API-only applications must not link full-stack components (ADR-0006).
linked=$(go list -deps ./examples/todo-api ./examples/blog-api | grep -E "^$mod/(view|session|asset|form)(/|\$)" || true)
if [[ -n "$linked" ]]; then echo "depcheck: an API example links full-stack packages: $linked"; fail=1; fi

[[ $fail == 0 ]] && echo "depcheck: ok"
exit $fail
