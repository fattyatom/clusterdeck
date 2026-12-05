#!/usr/bin/env bash
# Tests for hack/check-tests-changed.sh: which changed files demand which test changes.
set -uo pipefail
cd "$(dirname "$0")"

fails=0
expect() { # expect <pass|block> <description> <changed files...>
  local want=$1 desc=$2; shift 2
  local out code
  out=$(printf '%s\n' "$@" | ./check-tests-changed.sh 2>&1); code=$?
  local got=pass; [ $code -ne 0 ] && got=block
  if [ "$got" != "$want" ]; then
    echo "FAIL: $desc: want $want, got $got"; echo "$out" | sed 's/^/    /'; fails=$((fails + 1))
  else
    echo "ok:   $desc"
  fi
}

expect pass  "no code changed"                         README.md docs/DESIGN.md
expect pass  "docs and skills only"                    .claude/skills/tdd/SKILL.md
expect block "Go change without any test"              internal/kube/apps.go
expect pass  "Go change with a test in its package"    internal/kube/apps.go internal/kube/kube_test.go
expect block "Go change with a test in another package" internal/kube/apps.go internal/server/server_test.go
expect pass  "two packages, each with its test"        internal/kube/apps.go internal/kube/kube_test.go internal/server/server.go internal/server/server_test.go
expect block "two packages, one missing its test"      internal/kube/apps.go internal/kube/kube_test.go internal/server/server.go
expect block "lib change without a lib test"           frontend/src/lib/format.js
expect pass  "lib change with a lib test"              frontend/src/lib/format.js frontend/src/lib/format.test.js
expect block "lib change covered only by e2e"          frontend/src/lib/format.js frontend/e2e/apps.spec.js
expect block "svelte change without any test"          frontend/src/views/Apps.svelte
expect pass  "svelte change with an e2e spec"          frontend/src/views/Apps.svelte frontend/e2e/apps.spec.js
expect pass  "svelte change with a lib test"           frontend/src/views/Apps.svelte frontend/src/lib/format.test.js
expect block "svelte change with only a Go test"       frontend/src/components/Modal.svelte internal/kube/kube_test.go
expect block "demo fixture change without e2e"         hack/demo/main.go
expect pass  "demo fixture change with e2e"            hack/demo/main.go frontend/e2e/readonly.spec.js
expect pass  "e2e helper with a spec"                  frontend/e2e/fixtures.js frontend/e2e/apps.spec.js
expect block "e2e helper alone"                        frontend/e2e/fixtures.js
expect pass  "tests only"                              internal/kube/kube_test.go frontend/e2e/apps.spec.js
expect block "cmd wiring without any test"             cmd/clusterdeck/main.go
expect pass  "cmd wiring with a server test"           cmd/clusterdeck/main.go internal/server/server_test.go
expect block "tooling config without any test"         frontend/playwright.config.js
expect pass  "tooling config with an e2e spec"         frontend/playwright.config.js frontend/e2e/apps.spec.js
expect block "governance script without its test"      hack/check-tests-changed.sh
expect pass  "governance script with its test"         hack/check-tests-changed.sh hack/check-tests-changed_test.sh

[ $fails -eq 0 ] || { echo "$fails failing"; exit 1; }
