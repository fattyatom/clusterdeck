#!/usr/bin/env bash
# The one command that says whether the repo is green. CI runs the same steps.
#
#   ./hack/test.sh            everything: build, format, vet, unit + coverage floors, e2e
#   ./hack/test.sh --unit     skip the browser (fast inner loop; never the definition of done)
set -euo pipefail
cd "$(dirname "$0")/.."

GO_COVERAGE_FLOOR=${GO_COVERAGE_FLOOR:-80}   # percent, per internal/ and cmd/ package
step() { printf '\n== %s\n' "$*"; }

step "governance rules"
./hack/check-tests-changed_test.sh >/dev/null
./hack/changed-files_test.sh >/dev/null
./hack/claim-release-number_test.sh >/dev/null
./hack/check-actions-pinned_test.sh
./hack/renovate-config_test.sh

# The build catches broken imports in .svelte files, which the unit tests never load.
# It runs before Go because go:embed needs web/dist; a failed build empties it, so .gitkeep goes back.
step "frontend build"
if ! out=$(cd frontend && npm run build 2>&1); then
  touch web/dist/.gitkeep
  echo "frontend build failed:"; echo "$out" | tail -30
  exit 1
fi

step "gofmt"
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then echo "gofmt needed:"; echo "$unformatted"; exit 1; fi

step "go vet"
go vet ./...

step "go test (coverage floor ${GO_COVERAGE_FLOOR}% per package)"
go build ./...
out=$(go test -count=1 -cover ./internal/... ./cmd/... 2>&1) || { echo "$out"; exit 1; }
echo "$out"
low=$(echo "$out" | awk -v floor="$GO_COVERAGE_FLOOR" '
  /^ok/ && /coverage:/ { for (i = 1; i <= NF; i++) if ($i == "coverage:") { pct = $(i + 1); sub("%", "", pct); if (pct + 0 < floor) print $2 " " pct "%" } }
  /no test files/ { print $2 " has no tests" }')
if [ -n "$low" ]; then echo "below the ${GO_COVERAGE_FLOOR}% coverage floor:"; echo "$low"; exit 1; fi

step "frontend unit tests (coverage floor)"
(cd frontend && npm run --silent test:coverage)

[ "${1:-}" = "--unit" ] && { echo; echo "unit green (e2e skipped: run ./hack/test.sh before finishing)"; exit 0; }

step "frontend e2e (builds the UI, runs hack/demo)"
(cd frontend && npx playwright test)
