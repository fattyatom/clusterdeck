#!/usr/bin/env bash
# Tests for hack/changed-files.sh in throwaway repos: the base branch must be
# found, not assumed to be "main".
set -uo pipefail
script="$(cd "$(dirname "$0")" && pwd)/changed-files.sh"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
fails=0
check() { # check <description> <want> <got>
  if [ "$2" = "$3" ]; then echo "ok:   $1"; else echo "FAIL: $1"; echo "    want: $(echo "$2" | tr '\n' ' ')"; echo "    got:  $(echo "$3" | tr '\n' ' ')"; fails=$((fails + 1)); fi
}
g() { git -c user.name=t -c user.email=t@t -c init.defaultBranch="$branch" "$@" >/dev/null 2>&1; }

# A remote whose default branch is "trunk", cloned, then a feature branch.
branch=trunk
g init "$tmp/remote"; (cd "$tmp/remote" && echo a > base.txt && g add . && g commit -m base)
g clone "$tmp/remote" "$tmp/work"
cd "$tmp/work"
g checkout -b feature
echo b > committed.go && g add committed.go && g commit -m feature
echo c > untracked.svelte
echo d >> base.txt

check "default branch found from origin/HEAD (trunk), with committed, modified and untracked files" \
  "$(printf 'base.txt\ncommitted.go\nuntracked.svelte')" "$("$script")"

check "BASE_REF overrides the base" "$(printf 'base.txt\nuntracked.svelte')" "$(BASE_REF=HEAD "$script")"

# Moving the base forward must not report the base's own new files.
(cd "$tmp/remote" && echo e > upstream.txt && g add . && g commit -m upstream)
g fetch origin
check "only changes since the merge base" "$(printf 'base.txt\ncommitted.go\nuntracked.svelte')" "$("$script")"

# No remote at all: everything not committed on HEAD still counts.
branch=main
g init "$tmp/lonely"; cd "$tmp/lonely" && echo a > x.txt && g add . && g commit -m one && echo b > new.js
check "no remote: falls back to HEAD" "new.js" "$("$script")"

[ $fails -eq 0 ] || { echo "$fails failing"; exit 1; }
