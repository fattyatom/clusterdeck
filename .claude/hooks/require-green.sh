#!/usr/bin/env bash
# Stop hook: Claude may not finish while code changed without tests, or tests fail.
# Exit 2 sends stderr back to Claude and makes it keep working.
cd "$CLAUDE_PROJECT_DIR" || exit 0

base=$(git merge-base HEAD origin/main 2>/dev/null || git rev-parse HEAD)
changed=$( { git diff --name-only "$base"; git ls-files --others --exclude-standard; } | sort -u)

code=$(echo "$changed" | grep -E '\.(go|js|svelte)$' || true)
[ -z "$code" ] && exit 0   # no code touched: nothing to check

tests=$(echo "$code" | grep -E '(_test\.go|\.test\.js)$' || true)
prod=$(echo "$code" | grep -vE '(_test\.go|\.test\.js)$' || true)
if [ -n "$prod" ] && [ -z "$tests" ]; then
  echo "TDD: production code changed but no test changed. Write the failing test first:" >&2
  echo "$prod" >&2
  exit 2
fi

if ! out=$(./hack/test.sh 2>&1); then
  echo "TDD: tests are not green. Fix the code (not the tests) and run ./hack/test.sh again:" >&2
  echo "$out" | tail -60 >&2
  exit 2
fi
exit 0
