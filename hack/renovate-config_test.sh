#!/usr/bin/env bash
# Tests for .github/renovate.json: which updates Renovate proposes, that actions keep
# the form hack/check-actions-pinned.sh accepts, and that it never merges.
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

check "actions, npm packages, Go modules and base images are updated, nothing else" \
  'same([...c.enabledManagers].sort(), ["dockerfile", "github-actions", "gomod", "npm"])'
# That manager also reads node-version inputs, runner images and containers. Without
# matchManagers the rule would switch off npm, Go and Docker updates too.
check "in workflows, only actions and reusable workflows are updated" \
  'rules.some((r) => same(r.matchManagers, ["github-actions"]) && same(r.matchDepTypes, ["!action", "!workflow"]) && r.enabled === false) && !rules.some((r) => r.enabled === true)'
check "nothing else is switched off" 'rules.filter((r) => r.enabled === false).length === 2'
check "each kind of update has its own group, never with a major update" \
  'c.enabledManagers.every((m) => rules.filter((r) => r.groupName && same(r.matchManagers, [m]) && same(r.matchUpdateTypes, ["minor", "patch"])).length === 1) && new Set(rules.filter((r) => r.groupName).map((r) => r.groupName)).size === 4'
check "a base image update says what CI does not test" \
  'rules.some((r) => same(r.matchManagers, ["dockerfile"]) && !r.matchUpdateTypes && /only after the merge/.test(r.prBodyNotes?.join(" ")))'
# The node scheme knows which versions are short-lived, but reads no suffix like -alpine:
# without versionCompatibility it proposes no update at all.
check "only long-term Node versions are proposed" \
  'rules.some((r) => same(r.matchManagers, ["dockerfile"]) && same(r.matchPackageNames, ["node"]) && r.versioning === "node" && "22-alpine".match(r.versionCompatibility)?.groups.version === "22")'
check "go.sum is tidied with go.mod" 'same(c.postUpdateOptions, ["gomodTidy"])'
check "known vulnerabilities are looked up" 'c.osvVulnerabilityAlerts === true'
check "pins keep the full SHA and full version" 'same(c.extends, ["helpers:pinGitHubActionDigestsToSemver"])'
check "a version whose tag moved to another commit is not proposed" \
  'rules.some((r) => same(r.matchUpdateTypes, ["digest"]) && r.enabled === false)'
check "a release waits at least 7 days" '/^\d+ days$/.test(c.minimumReleaseAge) && parseInt(c.minimumReleaseAge) >= 7'
check "nothing turns the wait off" '(JSON.stringify(c).match(/minimumReleaseAge/g) ?? []).length === 1'
check "nothing is merged automatically" '!/automerge/i.test(JSON.stringify(c))'

[ "$fails" = 0 ]
