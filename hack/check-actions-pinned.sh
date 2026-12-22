#!/usr/bin/env bash
# Exits 1 when a workflow uses an action by tag or branch, which its owner can
# move to other code. Write the commit and its version: owner/repo@<sha> # v1.2.3
set -uo pipefail
dir=${1:-$(cd "$(dirname "$0")/.." && pwd)/.github/workflows}

shopt -s nullglob
files=("$dir"/*.yml "$dir"/*.yaml)
if [ ${#files[@]} -eq 0 ]; then echo "no workflows in $dir"; exit 1; fi

unpinned=$(grep -HnE "^[^#]*\buses[\"']?[[:space:]]*:" "${files[@]}" |
  grep -vE '^[^:]+:[0-9]+:[[:space:]]*(-[[:space:]]+)?uses:[[:space:]]+(\./[^[:space:]]*|[^[:space:]@"]+@[0-9a-f]{40} # v[0-9]+\.[0-9]+\.[0-9]+)[[:space:]]*$')
if [ -n "$unpinned" ]; then
  echo "pin these actions to a full commit SHA, with the version as a comment:"
  echo "$unpinned"
  exit 1
fi
