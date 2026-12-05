# clusterdeck

Go backend (`internal/`, `cmd/`) with a Svelte frontend (`frontend/`).
`hack/demo` runs the real server against a fake cluster; e2e tests use it.

## Test-driven development is mandatory

Every PR must be safe to merge without a human reading it line by line, so
tests are the spec. Use the `tdd` skill for every code change: test list
first, a failing e2e spec for user-visible changes, a failing unit test for
each behavior, then the code, then iterate until `./hack/test.sh` is green
(unit tests, coverage floors, build, Playwright e2e). Never skip, delete, or
weaken tests or coverage floors to get there.

Layer skills: `go-backend`, `svelte-frontend`, `e2e`. Before opening a PR, use
`pr-governance` and fill in the Behavior → test table in the PR template.

A Stop hook enforces this: it blocks while code changed without the test that
covers it (`hack/check-tests-changed.sh`) or while `./hack/test.sh` is red.
CI runs the same checks.
