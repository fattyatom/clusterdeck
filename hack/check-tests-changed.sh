#!/usr/bin/env bash
# Reads changed file paths on stdin and exits 1 when production code changed
# without the kind of test that covers it. Used by the Stop hook and by CI.
#
#   internal/<pkg>/*.go        -> a *_test.go in the same package
#   frontend/src/lib/*.js      -> a frontend/src/lib/*.test.js
#   *.svelte                   -> an e2e spec (frontend/e2e/*.spec.js) or a lib test
#   hack/demo/**, frontend/e2e helpers -> an e2e spec
#   any other code (cmd, config, scripts) -> any test
set -uo pipefail

changed=$(grep -v '^$' || true)
is_test() { grep -E '(_test\.go|\.test\.js|^frontend/e2e/.*\.spec\.js|^hack/.*_test\.sh)$'; }
tests=$(echo "$changed" | is_test || true)
code=$(echo "$changed" | grep -E '\.(go|js|mjs|cjs|svelte|sh)$' | grep -vE '(_test\.go|\.test\.js|\.spec\.js|_test\.sh)$' || true)
[ -z "$code" ] && exit 0

lib_tests=$(echo "$tests" | grep -E '^frontend/src/lib/.*\.test\.js$' || true)
e2e_specs=$(echo "$tests" | grep -E '^frontend/e2e/.*\.spec\.js$' || true)
missing=()

while IFS= read -r f; do
  [ -z "$f" ] && continue
  case "$f" in
    internal/*.go)
      dir=$(dirname "$f")
      echo "$tests" | grep -qE "^${dir}/[^/]+_test\.go$" || missing+=("$f: add or change a *_test.go in $dir")
      ;;
    frontend/src/lib/*.js)
      [ -n "$lib_tests" ] || missing+=("$f: add or change a test in frontend/src/lib/*.test.js")
      ;;
    *.svelte)
      [ -n "$e2e_specs$lib_tests" ] || missing+=("$f: add or change an e2e spec in frontend/e2e/ or a lib test")
      ;;
    hack/demo/* | frontend/e2e/*)
      [ -n "$e2e_specs" ] || missing+=("$f: add or change an e2e spec in frontend/e2e/ that uses it")
      ;;
    *)
      [ -n "$tests" ] || missing+=("$f: add or change a test that covers it")
      ;;
  esac
done <<<"$code"

if [ ${#missing[@]} -gt 0 ]; then
  echo "TDD: production code changed without the test that covers it. Write the failing test first:"
  printf '  %s\n' "${missing[@]}"
  exit 1
fi
exit 0
