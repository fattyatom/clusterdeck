#!/usr/bin/env bash
# The one command that says whether the repo is green. Mirrors CI (minus helm).
# The build catches broken imports in .svelte files, which the unit tests never load.
# It runs first because go:embed needs web/dist; a failed build empties it, so .gitkeep goes back.
set -euo pipefail
cd "$(dirname "$0")/.."

if ! out=$(cd frontend && npm run build 2>&1); then
  touch web/dist/.gitkeep
  echo "frontend build failed:"; echo "$out" | tail -30
  exit 1
fi

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then echo "gofmt needed:"; echo "$unformatted"; exit 1; fi
go vet ./...
go test ./...
(cd frontend && npm test --silent)
