#!/usr/bin/env bash
# The one command that says whether the repo is green. Mirrors CI (minus helm).
set -euo pipefail
cd "$(dirname "$0")/.."

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then echo "gofmt needed:"; echo "$unformatted"; exit 1; fi
go vet ./...
go test ./...
(cd frontend && npm test --silent)
