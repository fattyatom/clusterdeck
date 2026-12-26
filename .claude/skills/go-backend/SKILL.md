---
name: go-backend
description: How to change and test the clusterdeck Go backend (internal/, cmd/): package layout, fakes for Kubernetes, GitHub and metrics, table-driven tests, HTTP handler tests, and the safety rules for actions. Use with the tdd skill for any Go change.
---

# Go backend

Read `tdd` first; this skill is the Go half of its inner loop.

## Layout

| Package | Owns | Test seam |
|---|---|---|
| `internal/server` | HTTP routes, auth, CSRF header, action audit log, JSON errors | `Provider` (every backend), `KubeExtras` (optional, Kubernetes only; 501 without it), `Releases`, `Docker` and `metrics.Provider` interfaces; `newServer()` and `do()` helpers in `server_test.go` with `fakeCluster` |
| `internal/platform` | the rules that name an app and its environment, and `Status`: the text and tone the pages show for a state | pure functions |
| `internal/kube` | reading the cluster, rollouts, rollback, backups, restore, logs | `k8s.io/client-go/kubernetes/fake` and `dynamic/fake` clientsets |
| `internal/gitops` | GitHub App auth, rollback pull requests with or without data, merging them, release commit statuses | `httptest.NewServer` standing in for the GitHub API |
| `internal/metrics` | SigNoz and Prometheus queries for the charts; SigNoz log counts and uptime for the health checks | `httptest.NewServer` |
| `internal/verify` | judging a release from its logs, uptime and workloads, by the rules in the policy file | fakes for `metrics.Health`, `PolicySource` and `Commits` with a fixed clock; `testdata` shared with pin-promoter's rules |
| `internal/release` | the release model and state rules, records in ConfigMaps, the recorder, reading pin-promoter's pull requests, and rolling failed releases back without a person (`auto.go`) | pure functions over `[]Release` with a fixed `now`; `Store`, `GitHub` and `ArgoLister` fakes |
| `internal/doco` | reading apps, runs and jobs from doco-cd, without quoting its messages | `doco/fake`, pinned to recorded v0.143.0 answers |
| `internal/stack` | rolling Docker apps back in git: what is offered, the confirmation, the answer, and doing it without a person (`auto.go`) | `Reader`, `Writer` and `Docker` fakes; the git work itself is in `internal/gitops` |
| `internal/netfail` | wording a failed request for the browser without its address | pure functions over errors |
| `internal/rollback` | the rollback service that holds the write access to git, and clusterdeck's client of it | `fakeApps`, `fakeGit`; a `tokenreviews` reactor; client and server over `httptest` |
| `internal/auth`, `internal/config` | OIDC and env config | `httptest`, `t.Setenv` |
| `cmd/clusterdeck` | wiring only, no logic | `main_test.go` and `scenarios_test.go` run the whole program from its environment against a stand-in Kubernetes API and identity provider: a new setting is asserted in the first, a backend that refuses or goes away in the second |
| `cmd/clusterdeck-rollback` | wiring only, no logic | `main_test.go` runs the whole program the same way |
| `hack/demo` | the fake cluster the UI and e2e run against | e2e specs |

New logic goes in an `internal/` package behind a small interface, never
in `cmd/` or a handler body.

- **A backend's package knows only its backend.** Kubernetes and Argo CD reading stays
  in `kube`, doco-cd reading in `doco`. Neither imports the other.
- **What both platforms share goes in neither.** A type or rule that covers Kubernetes
  and Docker apps alike belongs to the package that owns the idea, as `release` does for
  releases, not in `kube`.
- **Reading and changing are separate files.** Don't add an action to a file that lists
  things, or a second concern to a file already past about 400 lines.
- **One place names environments.** Use `platform.Split`, `FromFolder` or
  `FromApplication`, or the `env` and `group` that `kube` gives each app. Don't read a
  `-testing` suffix or a folder anywhere else. One place still does: `unlistedColumns`
  in `lib/releases.js`.
- **The server decides, the browser shows.** What state something is in, and how serious
  that is, is a `platform.Status` made beside the code that reads it (`status.go` in `kube` and `doco`).
- **Handlers only translate:** parse the request, call one method, write the answer.

## Writing the test first

- **Table-driven** for anything with more than two cases:
  ```go
  for _, tc := range []struct{ name string; in X; want Y; wantErr error }{...} {
      t.Run(tc.name, func(t *testing.T) { ... })
  }
  ```
- Name the test after the behavior, not the function:
  `TestRunRestoreRefusesWrongConfirmation`, not `TestRunRestore2`.
- Failure messages state got and want and the input: `t.Fatalf("Health(%v) = %q, want %q", in, got, tc.want)`.
- Use `errors.Is` against exported sentinel errors (`kube.ErrInvalid`,
  `metrics.ErrUnknownPanel`), not string matching.
- Time: pass `now` in or use fixed times; never `time.Sleep` in tests.
- No network and no real cluster. Fakes only: `fake.NewSimpleClientset(objs...)`,
  `dynamicfake.NewSimpleDynamicClientWithCustomListKinds`, `httptest.NewServer`.
  Use reactors (`cs.PrependReactor`) to inject API errors.
- Assert side effects on the fake (what was created or patched), not just the
  return value.

## A new or changed endpoint

Every route needs a handler test in `internal/server/server_test.go` that
covers all of these that apply:
1. Happy path: status and JSON body.
2. **No identity** gives 401 and **not allowed** gives 403 (`AllowedUsers`).
3. For `POST` actions: **refused when `ActionsEnabled` is false**, refused
   without the `X-Requested-With: clusterdeck` header, and the fake records
   **no** side effect in either case.
4. The action writes an audit log line with user, action and path (check the
   `logs` buffer from `newServer`).
5. Bad input gives 400 with a JSON `error`, and domain errors map to the right
   status through `s.fail`.
6. The user from the auth header reaches the domain call (`"by me@example.com"`).

Then add the fake method to `fakeCluster`, and add realistic data to
`hack/demo` so the UI and e2e can exercise it (`e2e` skill).

## Safety rules (the review checklist reviewers no longer do by hand)

- Anything that mutates the cluster or GitHub is a `POST` behind `s.action`,
  off unless `ActionsEnabled`, and limited to `ActionNamespaces` when set
  (`ErrForbidden` from the kube client). Tests prove the off state and a
  namespace outside the scope.
- An earlier version comes back only through git: a rollback is a pull request
  (`gitops`), never a write to a workload, which Argo CD or doco-cd would undo.
- A rollback says what happens to the data. Offer the copy from before the change when
  there is one, say why when there is none, and never choose for the user in silence.
- Destructive operations need an explicit confirmation value checked in the
  domain package (see `RunRestore`), tested with a wrong value.
- Never log secrets or tokens; log user, action, target.
- Errors returned to the browser are short and contain no stack traces or
  internal hostnames.

## Done

`go test ./internal/<pkg>/ -count=1` green, then `./hack/test.sh`: gofmt,
vet, and coverage of at least 80% for every `internal/` and `cmd/` package. CI also runs
`go test -race ./...`. If you touched goroutines, run it locally too.
