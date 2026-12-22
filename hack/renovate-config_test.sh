#!/usr/bin/env bash
# Tests for .github/renovate.json: Renovate may only propose GitHub Actions
# updates, in the form hack/check-actions-pinned.sh accepts, and never merge them.
set -uo pipefail
config=${1:-$(cd "$(dirname "$0")/.." && pwd)/.github/renovate.json}
fails=0

check() { # check <description> <JavaScript condition on the config c and its rules>
  if node -e '
    const c = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8"));
    const rules = c.packageRules ?? [];
    const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
    process.exit(eval(process.argv[2]) ? 0 : 1);
  ' "$config" "$2" 2>/dev/null; then echo "ok:   $1"; else echo "FAIL: $1"; fails=$((fails + 1)); fi
}

check "only the github-actions manager runs" 'same(c.enabledManagers, ["github-actions"])'
# The manager also reads node-version inputs, runner images and containers.
check "only actions and reusable workflows are updated" \
  'rules.some((r) => same(r.matchDepTypes, ["!action", "!workflow"]) && r.enabled === false) && !rules.some((r) => r.enabled === true)'
check "pins keep the full SHA and full version" 'same(c.extends, ["helpers:pinGitHubActionDigestsToSemver"])'
check "a version whose tag moved to another commit is not proposed" \
  'rules.some((r) => same(r.matchUpdateTypes, ["digest"]) && r.enabled === false)'
check "a release waits at least 7 days" '/^\d+ days$/.test(c.minimumReleaseAge) && parseInt(c.minimumReleaseAge) >= 7'
check "nothing turns the wait off" '(JSON.stringify(c).match(/minimumReleaseAge/g) ?? []).length === 1'
check "nothing is merged automatically" '!/automerge/i.test(JSON.stringify(c))'

[ "$fails" = 0 ]
