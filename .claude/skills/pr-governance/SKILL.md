---
name: pr-governance
description: Prepare a clusterdeck pull request that a human can approve from its tests and description instead of reading every line. Use before opening or updating any PR, and when asked to review one.
---

# PR governance

A PR is ready when the reviewer can answer "what changed, how do I know it
works, and what could break?" from the PR body and the test diff alone. CI
enforces the mechanical part; this skill covers the rest.

## Gates CI enforces (`.github/workflows/ci.yml`)

1. `hack/check-tests-changed.sh` on the PR diff: each code change carries the
   test that covers it (see `tdd`).
2. `./hack/test.sh`: governance rule tests, gofmt, vet, Go tests with an 80% per-package
   coverage floor, frontend unit tests with coverage floors, the UI build, and the Playwright e2e suite.
3. `go test -race ./...`, and helm lint and template.

Never make a gate pass by weakening it: no skipped or deleted tests, no lower
floors, no `continue-on-error`, no editing the rule script to exempt your files.
If a gate is wrong, change it in its own PR with its test
(`hack/check-tests-changed_test.sh`) and say why.

## Before opening the PR

1. `./hack/test.sh` is green locally.
2. Self-review `git diff origin/main...HEAD`:
   - no debug output, commented-out code, `.only`, `t.Skip`, or TODO without an issue
   - no secrets, tokens, internal hostnames, and nothing about a real installation,
     in the PR title and body too (`CLAUDE.md`, "This repository is public")
   - no unrelated changes. Split them into another PR.
3. Run the `code-review` skill on the diff (and `security-review` if you touched auth,
   actions, gitops or anything that writes to the cluster). Fix the findings
   test-first.
4. Keep it small: one behavior or one refactor per PR. If the description
   needs more than one "Summary" paragraph, split it.

## The PR body

Use `.github/pull_request_template.md`. The **Behavior → test** table is the
contract. It lists every behavior added or changed, with the test that pins it:

| Behavior | Test |
|---|---|
| Run now asks before starting a job | `frontend/e2e/tasks.spec.js` "Run now asks first…" |
| Actions are refused when read-only | `internal/server/server_test.go` `TestActionsDisabledByDefault`; `frontend/e2e/readonly.spec.js` |

Also fill in:
- **Mutation checks**: which guards you broke on purpose and saw go red.
- **Risk**: what could break that tests do not cover (real cluster RBAC,
  GitHub permissions, browser differences), and how to check it after merge.
  If you run a testing installation, check it there before you start the next change:
  a page by opening it, a rollback by doing one, with and without its data, on an app
  whose data may be lost.
- **Tests changed or removed**: any existing assertion you changed, and why.
  "None" is the normal answer.

## Reviewing a PR (human or Claude)

Read in this order and stop when something fails:
1. CI green? If not, stop.
2. Behavior → test table: does each test assert that behavior, and would it fail
   without the change? Check the test diff, not the code diff.
3. "Tests changed or removed": is every change justified?
4. Risk section: is anything left to verify by hand?
5. Only then skim the code, for the safety rules in `go-backend` (actions
   behind `s.action`, confirmations, no secrets in logs).
