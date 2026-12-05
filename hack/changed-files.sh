#!/usr/bin/env bash
# Prints the files this branch changes, one per line, sorted: committed since
# it left the base branch, plus modified and untracked files. Feed the list to
# hack/check-tests-changed.sh.
#
# The base is BASE_REF when set (CI passes origin/<PR base>), else the
# remote's default branch (origin/HEAD), else origin/main, else HEAD.
set -euo pipefail

base=${BASE_REF:-}
if [ -z "$base" ]; then
  base=$(git symbolic-ref --quiet --short refs/remotes/origin/HEAD 2>/dev/null || true)
fi
if [ -z "$base" ] && git rev-parse --verify --quiet origin/main >/dev/null; then
  base=origin/main
fi
from=$(git merge-base HEAD "${base:-HEAD}" 2>/dev/null || git rev-parse HEAD)

{ git diff --name-only "$from"; git ls-files --others --exclude-standard; } | sort -u | sed '/^$/d'
