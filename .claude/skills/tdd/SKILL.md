---
name: tdd
description: Test-driven workflow for every code change in clusterdeck (Go backend, Svelte frontend). Use before writing or changing any code: new features, bug fixes, refactors. Covers the test list, the outer e2e loop and inner unit loop, mutation checks, and the definition of done that lets a PR merge without line-by-line review.
---

# TDD in clusterdeck

The goal: **a reviewer reads the tests and the PR body, not every line of code.**
That only works if every behavior the change adds or touches is pinned by a test
that was seen to fail first, at the right layer. This skill is the workflow;
the layer skills hold the details:

| Layer | What it proves | Where | Skill |
|---|---|---|---|
| Go unit / handler | domain logic, HTTP contract, auth, errors | `internal/<pkg>/*_test.go` | `go-backend` |
| Frontend unit | formatting, parsing, state rules in `lib/` | `frontend/src/lib/*.test.js` | `svelte-frontend` |
| End-to-end | a user flow works in a real browser against the real server | `frontend/e2e/*.spec.js` | `e2e` |
| PR | the change is explained by its tests | PR body | `pr-governance` |

## The loop (Canon TDD, double loop)

0. **Test list.** Before code, write the list of behaviors this change needs,
   as short sentences ("Run now asks before it starts a job"). Include the
   edge cases and failure paths: empty, error from the API, read-only mode,
   unauthorised. Put it in your task list. Add to it as you discover cases;
   don't implement more than one item at a time.
1. **Outer loop: red e2e (user-visible changes only).** If the change is
   something a user can see or do, first write or extend the Playwright spec
   for the flow (`e2e` skill). Run it and watch it fail because the feature
   is missing, not because of a selector typo or a timeout on a wrong URL.
2. **Inner loop, per list item:**
   1. **Red.** Write one unit test for the next item. Run only that test.
      It must fail with an assertion that names the missing behavior. A
      compile error or "undefined" is not red yet: stub the API, rerun.
   2. **Green.** The least code that passes. Hard-coding is fine if the next
      test will force the generalisation.
   3. **Refactor.** Remove duplication and name things well with tests green.
      Refactors change no tests; if one must change, say why.
   4. Tick the item off and pick the next.
3. **Outer loop green.** The e2e spec from step 1 now passes.
4. **Mutation check.** For each important rule you added (a guard, a
   permission check, a boundary), break it on purpose (flip the condition,
   delete the guard) and confirm a test goes red. Restore it. A rule no test
   notices breaking is untested, whatever the coverage says. Say in the PR
   which mutations you tried.
5. **Done** only when `./hack/test.sh` is green. It runs the governance rule
   tests, gofmt, vet, Go tests with an 80% per-package coverage floor, frontend
   unit tests with coverage floors, the UI build, and the e2e suite (about 30s).
   `./hack/test.sh --unit` skips the browser for a fast inner loop, but it is
   never "done".

Commands:
- One Go test: `go test ./internal/<pkg>/ -run TestName -count=1`
- Frontend unit: `cd frontend && npm test`
- One e2e spec: `cd frontend && npx playwright test e2e/<name>.spec.js`
- Everything: `./hack/test.sh`

## Which layer?

- Pure logic (formatting, parsing, deciding a state) → unit test only.
- An HTTP endpoint → a handler test in `internal/server` with the fake
  `Provider` (status, body, auth, read-only, audit log line) **and** a unit test
  of the domain function in its package.
- A view change, a new button, a dialog, navigation → e2e spec, with the
  logic behind it moved to `frontend/src/lib/` and unit-tested there.
- A bug → first a test at the lowest layer that reproduces it; add an e2e
  only if the bug was in the wiring between layers.

Keep the pyramid: many unit tests, a handful of e2e flows per view. An e2e test
asserts what the user sees and what request was sent, not CSS or internals.

## Rules

- Never delete, skip (`.skip`, `t.Skip`, `test.fixme`), weaken, or loosen a
  test to get green. If a test is wrong, say why in the PR before changing it.
- No `.only` committed; CI forbids it.
- A flaky test is a bug. Fix the race or the wait; never add retries or sleeps.
- Coverage floors only go up. Don't lower `GO_COVERAGE_FLOOR` or the
  `--test-coverage-*` thresholds in `frontend/package.json`.
- Production code changes need the test that covers them
  (`hack/check-tests-changed.sh`, enforced by the Stop hook and CI):
  - `internal/<pkg>/*.go` → a `*_test.go` in that package
  - `frontend/src/lib/*.js` → a `frontend/src/lib/*.test.js`
  - `*.svelte` → an e2e spec or a lib test
  - `hack/demo/**` and e2e helpers → an e2e spec
  - code that is only removed needs one too: drop or change the test that used it
- A Stop hook (`.claude/hooks/require-green.sh`) blocks finishing until both
  rules hold and `./hack/test.sh` is green.
- Before opening a PR, follow the `pr-governance` skill.
