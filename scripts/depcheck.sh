#!/usr/bin/env bash
# Enforces the package dependency rules in docs/architecture.md §4.
set -euo pipefail
cd "$(dirname "$0")/.."
mod=github.com/gails/gails
fail=0

# imports PKG: the module-internal packages PKG imports directly.
imports() { go list -f '{{join .Imports "\n"}}' "$mod/$1" | grep "^$mod" | grep -v "^$mod/$1\$" || true; }

# allow PKG ALLOWED...: PKG may only import the listed module packages.
allow() {
	local pkg=$1; shift
	for dep in $(imports "$pkg"); do
		local ok=0
		for a in "$@"; do [[ "$dep" == "$mod/$a" ]] && ok=1; done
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

# Core links nothing outside the standard library yet (ADR-0012).
ext=$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./... | grep -v "^$mod" || true)
if [[ -n "$ext" ]]; then echo "depcheck: unexpected third-party packages:"; echo "$ext"; fail=1; fi

# API-only applications must not link full-stack components (ADR-0006).
linked=$(go list -deps ./examples/todo-api | grep -E "^$mod/(view|session|asset|form)(/|\$)" || true)
if [[ -n "$linked" ]]; then echo "depcheck: examples/todo-api links full-stack packages: $linked"; fail=1; fi

[[ $fail == 0 ]] && echo "depcheck: ok"
exit $fail
