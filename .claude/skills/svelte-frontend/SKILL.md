---
name: svelte-frontend
description: How to change and test the clusterdeck Svelte 5 frontend (frontend/src): thin components, logic in lib/ with node:test unit tests, accessible markup that e2e tests can target, and how API calls and confirmations work. Use with the tdd skill for any frontend change.
---

# Svelte frontend

Read `tdd` first. A UI change is two loops: an e2e spec for the flow (`e2e`
skill) and unit tests for the logic behind it (here).

## Layout

- `src/App.svelte`: header, tab nav, hash router (`parseRoute` in `lib/format.js`:
  `#apps/<env>/<app>`, `#releases/<application>`, `#rollouts/<ns>/<app>`, `#overview`, …), the shared
  result and confirm dialogs.
- `src/views/*.svelte`: one per tab (`Overview`, `Apps` with its env sidebar,
  `Containers`, `Activity`, `Tasks`, `Infra`), plus `AppPage` (one app of either platform: deploy or
  roll back, containers, tasks), `ContainerPage` (`#containers/<ns>/<name>`: one container of either platform)
  and `AppReleases` (releases, rollout history and rollback).
- `src/components/*.svelte`:
  - shared by several pages: `Modal` (native `<dialog>`), `ActionDialog` (every
    dialog that changes something), `DataTable`, `TaskTable`, `ContainerTable`, `FilterBar`, `ItemLink` (the name
    of something that belongs to an app, with its status card), `Badge`, `Chart` and `TimeRange` (Infra, `FoundLogs`), `WarningTable` (Overview, and `Warnings` of an app or container), `Usage` (their CPU and memory over time), `FoundLogs` (the lines and errors that SigNoz keeps; its text to find is `find` in the address, because `q` filters the list of apps), `Output` (an action's
    answer, with links), `RestoreDialog`, `RollbackDialog` (every app, of either platform: the server
    sends the versions, the data to choose from and the warnings)
  - for one page: `DismissTable` (Overview), `Machines`, `Load`, and `UsageBar` (Infra), `LogViewer` (ContainerPage),
    `Releases` and `Rollout` (AppReleases)
- `src/lib/*.js`: all logic, each with a `*.test.js` beside it.
  - `api.js`: `api(path)` and `post(path, body)`. They always send
    `X-Requested-With: clusterdeck`, throw on errors, and send the user to login on 401. A read whose connection is lost is tried again, an action never.
  - `notify.svelte.js`: `confirmAction({ title, text, label, done, run })` asks,
    runs the action and shows its answer in one dialog. It resolves `null` when
    the user cancels. Never use `window.confirm` or `alert`.
  - `address.svelte.js`: the open page and its filters, read from the address. A page
    reads `address.query.<name>` and changes it with `filterBy({ name: value })`, so a
    filter, a range or a selection is never only in the page's own state.
  - `poll.svelte.js`: `poll(() => api(path), { every })` loads a page's data and keeps it up
    to date: `page.data`, `page.error`, `page.reload()`. Every page uses it, so none has its
    own timer, and the header can say how old the data is.
  - `catalog.js`: finds and filters the environments and app pages the server sends.
    Gate every action button on the item's `canAct`, not on `config.actionsEnabled` alone.
  - `format.js`: units, times, the router and its `*Href` helpers.
  - `releases.js`, `activity.js`, `logs.js`: the decisions of one area each.
  - `action.js`: turns an action's result or error into what the dialog shows.

## Where new code goes

- **Look for it first.** Search `components/` and `lib/` before writing markup or a
  helper. Extend what is there with a prop or a case, rather than writing a second one.
- **The second use makes it shared.** A table, row or button handler that a second view
  needs moves to `components/`, or to `lib/` when it is logic. Never copy it between views.
- **No business logic in the browser.** The server decides which environment an app is in,
  what state something is in, how serious that is, and what a user may do. The browser
  shows, sorts, filters and formats. Older rules in `lib/` are moving to the server: don't add one.
- **A state comes as `{ text, tone }`.** Show it with `Badge`. The tone is a CSS class.
- **Views don't build addresses.** A link to another page uses an `*Href` helper in `lib/`,
  tested against `parseRoute`, so both directions stay in step.
- **`format.js` is for formatting.** Logic about one area goes in that area's file.

## Keep `.svelte` files thin

If an expression in a template has a branch, arithmetic, string building or a
lookup table, move it to a function in `lib/` and unit-test it there first.
Components wire state to markup; `lib/` prepares what they show. This keeps most behavior in
fast unit tests and leaves the e2e suite for flows.

## Unit tests (`node:test`)

```js
import { test } from "node:test";
import assert from "node:assert/strict";
import { waitText } from "./releases.js";

test("waitText names the remaining window", () => {
  assert.equal(waitText({ waiting_on: "soak", soak_remaining_s: 600 }), "soak · 10m left");
  assert.equal(waitText({}), "–");          // the empty case is always on the test list
});
```
- One behavior per `test(...)`, named as a sentence.
- Cover empty, null or missing fields, and error inputs. API payloads use
  optional fields freely.
- No DOM and no fetch in `lib/` tests. If logic needs `fetch`, pass it in or
  test the pure part (see `loginTarget` in `api.js`).
- Run: `cd frontend && npm test`. With coverage floors (lines 90, branches 85,
  functions 90): `npm run test:coverage`.

## Markup e2e can rely on

E2E specs find elements by role and accessible name, so accessible markup is
part of the contract:
- Real `<button>` for actions and `<a href>` for navigation, with visible text
  or `aria-label`.
- Toggles carry `aria-pressed`; groups of toggles have `role="group"` and an
  `aria-label` (see the Load time range and the log severity chips).
- Inputs have a `<label for>` or `aria-label`.
- Dialogs use `Modal`, whose title becomes the dialog's accessible name. A
  dialog that only shows something uses it directly. One that changes something
  goes through `confirmAction`, or `ActionDialog` when it has a form, so it stays
  open and locked while the request runs and shows the answer in place.
- Tables use `DataTable` so rows and cells have roles. Give it `rows`, a `name`
  and `{ title, by }` columns, and it sorts them and keeps the choice in the address.
- When you rename visible text, update the e2e spec in the same change: the
  text is what users see, so the spec is right to depend on it.

Fix Svelte a11y warnings you introduce (`npm run build` prints them).

## Done

Unit tests for the new `lib/` logic, an e2e spec for the flow, then
`./hack/test.sh` green. For a visual change, also look at it: run
`make demo` and open `http://localhost:8099`, or take a Playwright screenshot.
