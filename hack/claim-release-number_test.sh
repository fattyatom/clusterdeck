#!/usr/bin/env bash
# Tests for hack/claim-release-number.sh against a throwaway remote.
set -uo pipefail
script="$(cd "$(dirname "$0")" && pwd)/claim-release-number.sh"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
fails=0
check() { # check <description> <want> <got>
  if [ "$2" = "$3" ]; then echo "ok:   $1"; else echo "FAIL: $1: want '$2', got '$3'"; fails=$((fails + 1)); fi
}
claim() { TODAY=$1 "$script" 2>/dev/null; }
new_commit() { git commit -q --allow-empty -m "$1" && git push -q origin HEAD:main; }
tag_on_remote() { git --git-dir="$tmp/remote" rev-parse -q --verify "refs/tags/$1"; }

git init -q --bare "$tmp/remote"
git clone -q "$tmp/remote" "$tmp/work" 2>/dev/null
cd "$tmp/work" || exit 1

new_commit one
check "the first build of a month is number 1, month not padded" "2026.2.1" "$(claim 2026-02-09)"
check "the number is a git tag on the built commit" "$(git rev-parse HEAD)" "$(tag_on_remote 2026.2.1)"
check "a second run for the same commit keeps its number" "2026.2.1" "$(claim 2026-02-10)"
check "even when the month has changed" "2026.2.1" "$(claim 2026-03-01)"

new_commit two
check "the next commit gets the next number" "2026.2.2" "$(claim 2026-02-28)"

for t in 2026.2.10 2026.1.40 2025.2.50 2026.20.60 v2026.2.70 2026.2.80-rc1; do git push -q origin "HEAD~1:refs/tags/$t"; done
new_commit three
check "counts on from the highest number of that month only" "2026.2.11" "$(claim 2026-02-28)"
new_commit four
check "a new month starts at 1 again" "2026.12.1" "$(claim 2026-12-01)"

git push -q origin HEAD:refs/tags/v1.0.0
new_commit five
git push -q origin HEAD:refs/tags/v1.1.0
check "a v tag on the commit is not its number" "2026.12.2" "$(claim 2026-12-02)"

# Another build takes the number between the lookup and the push.
new_commit six
mkdir "$tmp/bin"
cat > "$tmp/bin/git" <<EOF
#!/usr/bin/env bash
if [ "\$1" = push ] && [ ! -e "$tmp/raced" ]; then
  touch "$tmp/raced"
  "$(command -v git)" push -q origin HEAD~1:refs/tags/2026.12.3
fi
exec "$(command -v git)" "\$@"
EOF
chmod +x "$tmp/bin/git"
other=$(git rev-parse HEAD~1)
check "a build that loses the race takes the next number" "2026.12.4" "$(PATH="$tmp/bin:$PATH" claim 2026-12-03)"
check "and leaves the winner's tag alone" "$other" "$(tag_on_remote 2026.12.3)"

# CI finishes out of order: the newer commit is numbered first.
new_commit older
older=$(git rev-parse HEAD)
new_commit newer
check "a newer commit is numbered while the older one waits" "2026.12.5" "$(claim 2026-12-03)"
git clone -q "$tmp/remote" "$tmp/older" 2>/dev/null
cd "$tmp/older" && git checkout -q "$older"
out=$(claim 2026-12-03); code=$?
check "the older commit then gets no number" "" "$out"
check "without failing, so its image is still built" "0" "$code"
check "and no tag" "" "$(tag_on_remote 2026.12.6)"
check "nor one in a later month" "" "$(claim 2027-01-01)"

# The newer commit takes its number between the older one's lookup and push.
cd "$tmp/work"
new_commit older-racing
git clone -q "$tmp/remote" "$tmp/racing" 2>/dev/null
new_commit newer-racing
cat > "$tmp/bin/git" <<EOF
#!/usr/bin/env bash
if [ "\$1" = push ] && [ ! -e "$tmp/raced-newer" ]; then
  touch "$tmp/raced-newer"
  "$(command -v git)" -C "$tmp/work" push -q origin HEAD:refs/tags/2026.12.6
fi
exec "$(command -v git)" "\$@"
EOF
cd "$tmp/racing"
check "an older commit that loses the race to a newer one gets no number" "" "$(PATH="$tmp/bin:$PATH" claim 2026-12-03)"
check "and no tag either" "" "$(tag_on_remote 2026.12.7)"

git clone -q --depth 1 -b main "file://$tmp/remote" "$tmp/shallow" 2>/dev/null
cd "$tmp/shallow"
out=$(claim 2026-12-03); code=$?
check "a shallow checkout, which cannot tell the order, prints no number" "" "$out"
check "and fails" "1" "$code"

cd "$tmp/work"
new_commit seven
printf '#!/bin/sh\nexit 1\n' > "$tmp/remote/hooks/pre-receive"; chmod +x "$tmp/remote/hooks/pre-receive"
out=$(claim 2026-12-04); code=$?
check "a refused push prints no number" "" "$out"
check "and fails" "1" "$code"
git remote set-url origin "$tmp/missing"
out=$(claim 2026-12-04); code=$?
check "an unreachable remote prints no number" "" "$out"
check "and fails too" "1" "$((code != 0))"

[ $fails -eq 0 ] || { echo "$fails failing"; exit 1; }
