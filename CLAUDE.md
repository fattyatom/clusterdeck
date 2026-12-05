# clusterdeck

Go backend (`internal/`, `cmd/`) with a Svelte frontend (`frontend/`).

## Test-driven development is mandatory

Use the `tdd` skill for every code change: write a failing unit test first,
then the code, then iterate until `./hack/test.sh` is green. Never skip,
delete, or weaken tests to get there. A Stop hook enforces this.
