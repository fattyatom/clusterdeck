#!/usr/bin/env bash
# Stop hook: Claude may not finish while code changed without the test that
# covers it (hack/check-tests-changed.sh), or while ./hack/test.sh is red
# (unit tests, coverage floors, and e2e). Exit 2 sends stderr back to Claude
# and makes it keep working.
cd "$CLAUDE_PROJECT_DIR" || exit 0

base=$(git merge-base HEAD origin/main 2>/dev/null || git rev-parse HEAD)
changed=$( { git diff --name-only "$base"; git ls-files --others --exclude-standard; } | sort -u)

echo "$changed" | grep -qE '\.(go|js|mjs|cjs|svelte|sh)$' || exit 0   # no code touched

if ! out=$(echo "$changed" | ./hack/check-tests-changed.sh 2>&1); then
  echo "$out" >&2
  exit 2
fi

if ! out=$(./hack/test.sh 2>&1); then
  echo "TDD: ./hack/test.sh is not green. Fix the code (not the tests) and run it again:" >&2
  echo "$out" | tail -80 >&2
  exit 2
fi
exit 0
