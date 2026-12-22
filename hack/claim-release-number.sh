#!/usr/bin/env bash
# Prints the release number of the checked-out commit, <year>.<month>.<count>
# (UTC, month not padded, the count restarts each month), and claims it by
# pushing it to origin as a git tag. A commit that has a number keeps it, so
# re-running CI uses up none.
set -euo pipefail

commit=$(git rev-parse HEAD)
today=${TODAY:-$(date -u +%Y-%m-%d)}
month=$(awk -F- '{ print $1 "." $2 + 0 }' <<<"$today")
number_re='20[0-9][0-9][.](1[0-2]|[1-9])[.][1-9][0-9]*'

for _ in 1 2 3 4 5; do
  tags=$(git ls-remote --tags --refs origin | sed 's#refs/tags/##')
  own=$(awk -v c="$commit" -v re="^$number_re\$" '$1 == c && $2 ~ re { print $2; exit }' <<<"$tags")
  if [ -n "$own" ]; then echo "$own"; exit 0; fi
  last=$(awk -v m="$month." -v re="^$number_re\$" \
    '$2 ~ re && index($2, m) == 1 { n = substr($2, length(m) + 1) + 0; if (n > max) max = n } END { print max + 0 }' <<<"$tags")
  number="$month.$((last + 1))"
  # The push fails when another build took the number first: look again.
  if git push -q origin "$commit:refs/tags/$number" >&2; then echo "$number"; exit 0; fi
done
echo "could not push a release tag for $commit" >&2
exit 1
