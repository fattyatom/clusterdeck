#!/usr/bin/env bash
# Tests for hack/check-actions-pinned.sh against throwaway workflow folders,
# then against this repository's own workflows.
set -uo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
script="$here/check-actions-pinned.sh"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
sha=0123456789abcdef0123456789abcdef01234567
fails=0

check() { # check <description> <want exit code> <workflow line>
  rm -rf "$tmp/w"; mkdir "$tmp/w"
  printf 'jobs:\n  a:\n    steps:\n%s\n' "$3" >"$tmp/w/ci.yml"
  "$script" "$tmp/w" >/dev/null 2>&1; got=$?
  if [ "$got" = "$2" ]; then echo "ok:   $1"; else echo "FAIL: $1 (want exit $2, got $got)"; fails=$((fails + 1)); fi
}

check "a full commit SHA with its version passes" 0 "      - uses: o/r@$sha # v1.2.3"
check "an action in a subfolder passes when pinned" 0 "      - uses: o/r/sub/dir@$sha # v1.2.3"
check "a named step passes when pinned" 0 "        uses: o/r@$sha # v1.2.3"
check "an action of this repository needs no pin" 0 "      - uses: ./.github/actions/x"
check "a workflow with no actions passes" 0 "      - run: echo hi"
check "a major tag is refused" 1 "      - uses: o/r@v4"
check "an exact tag is refused" 1 "      - uses: o/r@v4.1.2"
check "a branch is refused" 1 "      - uses: o/r@main"
check "a short SHA is refused" 1 "      - uses: o/r@${sha:0:12} # v1.2.3"
check "a SHA without its version is refused" 1 "      - uses: o/r@$sha"
check "a quoted tag is refused" 1 "      - uses: \"o/r@v4\""
check "a tag in a named step is refused" 1 "        uses: o/r@v4"
check "a tag in an inline step is refused" 1 "      - {uses: o/r@v4}"
check "a tag under a quoted key is refused" 1 "      - \"uses\": o/r@v4"
check "a tag whose comment looks pinned is refused" 1 "      - uses: o/r@v4 # uses: ./x"
check "a commented-out step passes" 0 "      # - uses: o/r@v4"
check "one tag among pinned actions is refused" 1 "      - uses: o/r@$sha # v1.2.3
      - uses: o/s@v1"

mkdir "$tmp/yaml"; echo "      - uses: o/r@v4" >"$tmp/yaml/x.yaml"
if "$script" "$tmp/yaml" >/dev/null 2>&1; then echo "FAIL: .yaml files are read too"; fails=$((fails + 1)); else echo "ok:   .yaml files are read too"; fi
mkdir "$tmp/empty"
if "$script" "$tmp/empty" >/dev/null 2>&1; then echo "FAIL: a folder without workflows is refused"; fails=$((fails + 1)); else echo "ok:   a folder without workflows is refused"; fi

if out=$("$script" 2>&1); then echo "ok:   this repository's workflows"; else echo "FAIL: this repository's workflows"; echo "$out"; fails=$((fails + 1)); fi

[ "$fails" = 0 ]
