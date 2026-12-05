---
name: tdd
description: Test-driven workflow for every code change in clusterdeck (Go backend, Svelte frontend). Use before writing or changing any code: new features, bug fixes, refactors.
---

# TDD in clusterdeck

Every change follows red → green → refactor. No exceptions.

1. **Red.** Write or change a unit test that states the behavior you want.
   Run it and watch it fail for the right reason (not a compile typo).
   - Go: `*_test.go` next to the code, table-driven where it fits.
     Run one package: `go test ./internal/<pkg>/ -run TestName`
   - Frontend: put logic in `frontend/src/lib/*.js` and test it in
     `frontend/src/lib/<name>.test.js` with `node:test`. Keep `.svelte`
     files thin; anything worth testing moves into `lib/`.
     Run: `cd frontend && npm test`
2. **Green.** Write the least code that makes the test pass.
3. **Refactor.** Clean up with the tests still passing.
4. **Repeat** for the next behavior.
5. **Done** only when `./hack/test.sh` passes (gofmt, vet, Go tests, frontend tests,
   frontend build).
   If it fails, fix and rerun. Loop until green.

Rules:
- Never delete, skip, or weaken a test to get green. If a test is wrong,
  say why before changing it.
- A bug fix starts with a test that reproduces the bug.
- A Stop hook (`.claude/hooks/require-green.sh`) blocks finishing while code
  changed without a test change, or while `./hack/test.sh` fails.
