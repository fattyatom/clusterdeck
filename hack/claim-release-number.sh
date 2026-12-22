#!/usr/bin/env bash
# Prints the release number of the checked-out commit, <year>.<month>.<count>
# (UTC, month not padded, the count restarts each month), and claims it by
# pushing it to origin as a git tag. A commit that has a number keeps it, so
# re-running CI uses up none. A commit older than a numbered one gets none and
# nothing is printed: the highest number must never be older code.
set -euo pipefail

if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
  echo "needs the full history to tell which commit is newer" >&2
  exit 1
fi
commit=$(git rev-parse HEAD)
today=${TODAY:-$(date -u +%Y-%m-%d)}
month=$(awk -F- '{ print $1 "." $2 + 0 }' <<<"$today")

numbers() { # the release numbers on origin, as last fetched; takes for-each-ref filters
  git for-each-ref --format='%(refname:lstrip=2)' "$@" refs/origin-tags |
    awk '/^20[0-9][0-9][.](1[0-2]|[1-9])[.][1-9][0-9]*$/'
}

for _ in 1 2 3 4 5; do
  git fetch -q --prune --no-tags origin '+refs/tags/*:refs/origin-tags/*'
  own=$(numbers --points-at "$commit")
  if [ -n "$own" ]; then echo "${own%%$'\n'*}"; exit 0; fi
  newer=$(numbers --contains "$commit")
  if [ -n "$newer" ]; then
    echo "$commit gets no release number: a newer commit is already ${newer%%$'\n'*}" >&2
    exit 0
  fi
  last=$(numbers | awk -v m="$month." \
    'index($0, m) == 1 { n = substr($0, length(m) + 1) + 0; if (n > max) max = n } END { print max + 0 }')
  number="$month.$((last + 1))"
  # The push fails when another build took the number first: look again.
  if git push -q origin "$commit:refs/tags/$number" >&2; then echo "$number"; exit 0; fi
done
echo "could not push a release tag for $commit" >&2
exit 1
