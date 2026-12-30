---
name: e2e
description: Write and run clusterdeck's Playwright end-to-end tests (frontend/e2e) against hack/demo, the fake cluster running the real server. Use when a change adds or alters anything a user can see or do, when adding demo data, or when an e2e test fails.
---

# End-to-end tests

E2E is the outer loop of `tdd`: for a user-visible change, the spec is written
first and seen failing. It proves the built UI, the real Go server and its
auth, routing and JSON all work together in Chromium.

## How it runs

- `frontend/playwright.config.js` builds the UI (`npm run build` into
  `web/dist`), then starts `go run ../hack/demo` with:
  - `LISTEN_ADDR=127.0.0.1:18099`: actions on, used by project **actions** (every spec except `readonly.spec.js`)
  - `READONLY_LISTEN_ADDR=127.0.0.1:18100`: same cluster with actions off, used by project **readonly**
  - `VIEWONLY_LISTEN_ADDR=127.0.0.1:18101`: actions on, but the user is view-only, used by project **viewonly**, which runs `readonly.spec.js` too
- One worker, specs run in order: actions change the shared fake cluster.
- No retries: a flaky test is a bug.
- Traces and screenshots are kept for failures in `frontend/test-results/`
  (uploaded as a CI artifact). Open one with `npx playwright show-trace <zip>`.
- The browser is the pre-installed Chromium (`PLAYWRIGHT_BROWSERS_PATH`).
  `@playwright/test` is pinned to that version; don't bump it on its own or
  run `playwright install` locally.

```bash
cd frontend && npx playwright test                     # all
cd frontend && npx playwright test e2e/tasks.spec.js # one file
cd frontend && npx playwright test -g "Run now"        # by title
```

## Writing a spec

- One file per view or flow: `navigation`, `overview`, `apps`, `logs`,
  `live-logs`, `app-detail`, `releases`, `activity`, `containers`, `tasks`, `docker`, `load`, `sort`, `item`, `dialogs`,
  `failures`, `empty`, `session`, `phone`, `readonly`.
- **Always import from `./fixtures.js`**, never `@playwright/test`:
  ```js
  import { test, expect, answer, dialog } from "./fixtures.js";
  ```
  The auto fixture fails the test on any page error, any `console.error`, and
  any `/api` response of 400 or above. When an error response is the behavior
  under test, call the `allowApiErrors()` fixture first.
- Locate elements as a user would: `getByRole(role, { name })`, `getByLabel`,
  `getByText`. Scope to a row or card with
  `page.locator(".card", { has: ... })` or `getByRole("row", { name: /.../ })`.
  Avoid CSS chains and nth-child; a class is fine only for structure with no
  role (`.wl`, `.log-line`).
- Use web-first assertions (`await expect(locator).toBeVisible()`,
  `toHaveText`, `toHaveAttribute`). Never use `waitForTimeout` or sleeps.
- For actions, assert **the request that was sent** and **what the user
  sees**:
  ```js
  const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/cronjobs/shop/storage-backup/run"));
  await answer(page, { title: "Run now", text: "Run shop/storage-backup now?", button: "Run now" });
  await req;
  await expect(dialog(page, "Run now")).toContainText("storage-backup");
  ```
- For every destructive action, also test that **Cancel sends nothing** and
  that the **readonly** project hides it (`readonly.spec.js`).
- **No environment hard-codes.** Specs never name the demo's namespaces,
  apps, pods, PR numbers, versions, cluster name or user. Use the `world`
  fixture (`e2e/world.js`): it reads `/api/config`, `/api/apps`,
  `/api/tasks`, `/api/restores`, `/api/overview` (and
  rollouts, logs, metrics on demand) fresh for each test. Pick the subject by
  what it must be, and compute what the page must show from the API data:
  ```js
  const { env, group } = need(world.groups, ({ group }) => group.namespaces.every(world.allowed) && group.argo.length,
    "an app in the action namespaces managed by Argo CD");
  ```
  `need()` fails with "e2e needs <what> … add one to hack/demo/main.go"
  instead of skipping, so a demo change can't silently turn a test into a no-op.
  For a rule, assert cases on both sides (inside and outside the action
  namespaces). Allowed literals: the UI's own words (headings, button labels,
  the default range), and deliberately absent names (`zz-ghost`).
- Lib helpers (`catalog.js`, `format.js`) may *choose* subjects and format
  names the way the UI does (env ids, short revisions); assert what the page
  shows against raw API data, so a lib bug is not hidden by the spec reusing it.
- An answer that changes with the clock (an age, a count of the last hour) can differ
  between the page's request and the spec's. Route one answer to the page and compare with that.
- Make specs independent of order: target objects other specs don't change,
  or assert on things a rerun leaves the same. The suite must pass with
  `--repeat-each=2`.

## Flows every view must keep covered

| View | Flows |
|---|---|
| navigation | every tab opens and is `aria-current`; deep links; unknown routes fall back |
| overview | KPIs; a pod KPI and a node open their pods; node cards; warnings |
| apps | env tabs and remembered env; tiles; sidebar filter and no-match; unknown app; twin link; Releases link, or Rollouts link without Argo CD; read-only outside action namespaces; Deploy (sync), rolling restart (cancel and confirm), Restart all, pod restart, Run now |
| logs | what Kubernetes has of a pod, on its page: lines; the switch to the history; severity filter is sent to the server; search highlights; time range, custom range, line count and previous container; Live; choosing a container; a refused read; markup shown as text |
| app-detail | Argo pipeline; the rollback button opens a pull request to the commit before, or to an older sync; no rollback outside action namespaces or without Argo CD, with the reason; empty app |
| tasks | list of both platforms; filter and trouble; a doco-cd that does not answer; the old address; actions offered only in action namespaces; Run now confirm; restore disabled until the confirm text is typed; restore sends params; cancel |
| container | the page of one container: opened by a click on its row; its warnings, its lines, one that is gone, one on Docker |
| usage | CPU and memory of an app and of a container: a line opens its container; a drag sets the time of the logs too; a backend that fails or has none |
| containers | list of both platforms; text, trouble, phase and platform; Restart where the user may act, and logs; a doco-cd that does not answer |
| activity | deployment runs of doco-cd, linked to their app; the old Docker address; a line per release with state, merge and message; pull requests not in the cluster yet, with their checks, notes and shortened digests; apps Argo CD has not settled; link to the app's releases; empty day and notices |
| releases | both environments side by side; current release; timeline; no actions in the other environment; rollback with and without data, refused (by the rollback service too), cancelled; data restore alone; an application without workloads; a deploy shows in the timeline |
| docker | the page of a Docker app: health, commit, services and jobs, and no restart; failed deployment of a running app; what doco-cd refuses is a notice; rollback to a version, with the data it had, a backup or neither, and of the data alone; versions left for a person or out of reach; what automatic rollback did |
| dialogs | a confirmation and a form stay open and locked while the request runs; answer and failure in the same dialog; the answer survives leaving the page; Escape and backdrop cancel |
| load | charts; range toggles refetch; hover readout; Details table links to apps; keyboard; legend; more than six series; a late answer for the old range |
| failures | every view says why it could not load; a failed refresh keeps what is on screen and recovers; a broken link opens Overview |
| empty | every view says what is missing and which setting adds it |
| session | an expired session goes to the login page, never to another site; Sign out; security headers; an action without the page's header is refused |
| phone | no view scrolls sideways at 375px; the app list opens and closes; logs fit |
| readonly | no action buttons anywhere; the API answers 403 to every action |

A new view or flow adds a row here and a spec for it, and joins the lists of pages in
`failures`, `empty`, `phone` and `readonly`. `readonly.spec.js` also runs as a view-only
user, so it is what proves that a viewer is offered no action on the new page.

## Demo data

Needed data goes in `hack/demo`: `main.go` (fake clientset objects, `wave` metrics,
`demoLogs`), `releases.go` (release records and pull requests), `docker.go`
(`demoDocker`) and `rollback.go` (`demoGit` behind the real rollback service). Keep it deterministic: relative times are fine,
random values are not. It must keep every kind of subject the specs `need()`
(e.g. an app outside `cluster.ActionNamespaces`, a self-healing Argo CD app);
renaming or retuning data is fine, the specs adapt.
`emulateControllers` makes actions behave as a real cluster would, so specs
can repeat them: a deleted pod gets a replacement, and a requested Argo CD sync
finishes after about 1.5s. If a new action leaves state that blocks a second
run, emulate the controller there rather than mocking the request in the spec.
A demo change must come with the spec that uses it
(`hack/check-tests-changed.sh` enforces this).

## When a spec fails

1. Read the error and the `error-context.md` page snapshot in `test-results/`.
2. Decide whether the app is wrong or the spec's assumption is. Only fix the
   spec if the UI's behavior is right and intended, and say so.
3. Rerun the single spec, then `./hack/test.sh`.
