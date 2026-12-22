import { test } from "node:test";
import assert from "node:assert/strict";
import { activityItems, changeText, checkText, currentId, eventText, findGroup, releaseColumns, releasesPath, revisionLabel, signalIcon, stateOf, unlistedColumns, offerText, planText, rollbackRequest } from "./releases.js";
import { buildCatalog } from "./catalog.js";

const at = (min) => new Date(Date.UTC(2026, 11, 21, 12, 0) - min * 60000).toISOString();
const release = (id, state, min, extra = {}) => ({ id, state, app: id, env: "testing", application: `${id}-testing`, revision: "0123456789abcdef", startedAt: at(min), updatedAt: at(min), ...extra });

test("stateOf counts the attempts of a retrying release", () => {
  assert.equal(stateOf({ state: "retrying", retry: { count: 3, limit: 10 } }).text, "retrying 3/10");
  assert.equal(stateOf({ state: "retrying", retry: { count: 3 } }).text, "retrying 3");
  assert.equal(stateOf({ state: "retrying" }).text, "retrying");
  assert.equal(stateOf({ state: "backing-up", retry: { count: 1, limit: 2 } }).text, "backing up");
});

test("stateOf shows a state it does not know as it is", () => {
  assert.deepEqual(stateOf({ state: "verifying" }), { icon: "?", text: "verifying", tone: "muted" });
  assert.equal(stateOf({}).text, "unknown");
});

test("revisionLabel shortens commits and leaves versions whole", () => {
  assert.equal(revisionLabel("0123456789abcdef"), "0123456");
  assert.equal(revisionLabel("v1.16.2-rc.1"), "v1.16.2-rc.1");
  assert.equal(revisionLabel(undefined), "–");
});

test("currentId is the newest release that was applied", () => {
  const list = [release("d", "rolling-out", 1), release("c", "blocked", 2), release("b", "failed", 3), release("a", "applied", 4)];
  assert.equal(currentId(list), "b");
  assert.equal(currentId([release("x", "reverted", 1)]), "");
  assert.equal(currentId([]), "");
});

test("changeText prefers versions over the title", () => {
  assert.equal(changeText({ from: "1", to: "2", title: "bump" }), "1 → 2");
  assert.equal(changeText({ to: "2", title: "bump" }), "bump");
  assert.equal(changeText({}), "");
  assert.equal(changeText(undefined), "");
});

test("eventText names events that are not states too", () => {
  assert.equal(eventText({ state: "merged" }), "merged");
  assert.equal(eventText({ state: "synced-again" }), "synced again");
  assert.equal(eventText({ state: "rolling-out" }), "rolling out");
});

test("activityItems puts what moves first, then what waits, then what is done", () => {
  const items = activityItems({
    releases: [release("done", "applied", 1), release("stuck", "blocked", 90), release("moving", "rolling-out", 5), release("undone", "reverted", 60)],
    merged: [{ pr: 9, app: "m", env: "production", since: at(3) }],
    queued: [{ pr: 5, app: "q", env: "production", since: at(200), waiting_on: "soak", soak_remaining_s: 1200 }],
  });
  assert.deepEqual(items.map((i) => i.key), ["moving", "stuck", "pr-9", "pr-5", "done", "undone"]);
  assert.equal(items[3].text, "queued");
  assert.equal(items[3].detail, "waiting on soak · 20m left");
});

test("activityItems describes a release by its merge, and by its message first", () => {
  const merged = { pr: 7, url: "https://x/7", by: "pin-promoter", from: "1", to: "2" };
  const watch = [{ pr: 7, app: "a", env: "production", since: at(9), watch_remaining_s: 2280 }];
  const [i] = activityItems({ releases: [release("a", "applied", 1, { merged })], merged: watch, queued: [] });
  assert.equal(i.pr, 7);
  assert.equal(i.by, "pin-promoter");
  assert.equal(i.change, "1 → 2");
  assert.equal(i.revision, "0123456");
  assert.equal(i.detail, "watch · 38m left");
  const [j, ...rest] = activityItems({ releases: [release("a", "failed", 1, { merged, message: "Degraded" })], merged: watch, queued: [] });
  assert.equal(j.detail, "Degraded");
  assert.equal(rest.length, 0, "a merged pull request with a release is one line, not two");
});

test("activityItems says when a merge has not reached Argo CD", () => {
  const m = { pr: 9, app: "a", env: "testing", since: at(10), watch_remaining_s: 600, argo: { application: "a-testing" } };
  const detail = (releases, row = m) => activityItems({ releases, merged: [row], queued: [] }).find((i) => i.pr === 9).detail;
  assert.equal(detail([]), "waiting for Argo CD");
  assert.equal(detail([release("a", "applied", 20)]), "waiting for Argo CD");
  assert.equal(detail([release("a", "applied", 5)]), "watch · 10m left");
  assert.equal(detail([], { ...m, argo: null }), "watch · 10m left");
  assert.equal(detail([], { ...m, argo: null, watch_remaining_s: null }), "");
});

const card = (namespace, name, application) => ({ namespace, name, healthy: true, workloads: [], argo: application ? [{ namespace: "argocd", application }] : [] });
const catalog = buildCatalog([card("shop", "web", "shop"), card("shop-testing", "web", "shop-testing"), card("argocd", "argocd", "")]);

test("findGroup resolves an Argo CD application or a namespaced app", () => {
  assert.equal(findGroup(catalog, { application: "shop-testing" }).env.id, "testing");
  assert.equal(findGroup(catalog, { namespace: "shop", app: "web" }).env.id, "production");
  assert.equal(findGroup(catalog, { application: "ghost" }), null);
  assert.equal(findGroup(catalog, { namespace: "shop", app: "ghost" }), null);
});

test("releaseColumns has one column per environment with an Argo CD application", () => {
  const columns = releaseColumns(catalog, "shop");
  assert.deepEqual(columns.map((c) => [c.id, c.applications]), [["testing", ["shop-testing"]], ["production", ["shop"]]]);
  assert.equal(releasesPath(columns), "/api/releases?application=shop-testing&application=shop");
  assert.deepEqual(releaseColumns(catalog, "argocd"), []);
});

test("an application without workloads still has a column per environment", () => {
  const want = [["testing", ["borgmatic-testing"]], ["production", ["borgmatic"]]];
  for (const name of ["borgmatic", "borgmatic-testing"]) {
    assert.deepEqual(unlistedColumns(name).map((c) => [c.id, c.applications]), want);
  }
  assert.equal(unlistedColumns("borgmatic")[0].label, "Testing");
  assert.deepEqual(unlistedColumns(undefined), []);
});

test("stateOf says how the checks of an applied release stand", () => {
  const of = (state, check) => stateOf({ state, check }).text;
  assert.equal(of("applied", { state: "verifying" }), "applied · checking");
  assert.equal(of("applied", { state: "rolling-out" }), "applied · checking");
  assert.equal(of("applied", { state: "good" }), "applied · checks passed");
  assert.equal(of("applied", { state: "failed" }), "applied · checks failed");
  assert.equal(of("applied", { state: "unverifiable" }), "applied · can't be verified");
  assert.equal(of("applied", { state: "replaced" }), "applied");
  assert.equal(of("applied"), "applied");
  assert.equal(of("reverted", { state: "failed" }), "reverted", "only a running release is judged by its checks");
  assert.equal(stateOf({ state: "applied", check: { state: "failed" } }).tone, "bad");
  assert.equal(stateOf({ state: "applied", check: { state: "unverifiable" } }).tone, "warn");
});

test("checkText says how long, what for, or why", () => {
  const now = Date.parse(at(0));
  const signals = [{ name: "errors", state: "ok", detail: "no errors" }, { name: "run", state: "waiting", detail: "no run yet" }, { name: "monitor", state: "unknown", detail: "no answer" }];
  assert.equal(checkText({ state: "verifying", soakEndsAt: at(-12), signals }, now), "watching for another 12m");
  assert.equal(checkText({ state: "verifying", soakEndsAt: at(5), signals }, now), "waiting: no run yet; no answer");
  assert.equal(checkText({ state: "verifying", soakEndsAt: at(5), signals: [] }, now), "finishing the checks");
  assert.equal(checkText({ state: "rolling-out" }, now), "finishing the checks");
  assert.equal(checkText({ state: "failed", reasons: ["a", "b"] }, now), "a; b");
  assert.equal(checkText({ state: "unverifiable" }, now), "");
  assert.equal(checkText({ state: "good", signals }, now), "");
  assert.equal(checkText(undefined, now), "");
});

test("eventText names the verdicts", () => {
  assert.equal(eventText({ state: "check-good" }), "checks passed");
  assert.equal(eventText({ state: "check-failed" }), "checks failed");
  assert.equal(eventText({ state: "check-unverifiable" }), "can't be verified");
});

test("activityItems keeps a release on top while it is checked, or when its checks failed", () => {
  const check = (state) => ({ check: { state, reasons: ["why"] } });
  const items = activityItems({
    releases: [release("plain", "applied", 1), release("good", "applied", 2, check("good")), release("bad", "applied", 50, check("failed")), release("checking", "applied", 60, check("verifying"))],
    merged: [],
    queued: [],
  });
  assert.deepEqual(items.map((i) => i.key), ["bad", "checking", "plain", "good"]);
  assert.equal(items[0].detail, "why");
});

test("signalIcon tells a signal's state without colour", () => {
  assert.deepEqual(["ok", "bad", "waiting", "unknown", "new"].map((state) => signalIcon({ state })), ["✓", "✕", "●", "?", "?"]);
});

test("offerText names what a release's button does", () => {
  assert.equal(offerText({ kind: "rollback", to: "0123456789abcdef" }), "Roll back to 0123456…");
  assert.equal(offerText({ kind: "restore", to: "0123456789abcdef" }), "Restore data…");
});

const plan = (extra) => ({ release: "testing-a-2", kind: "rollback", app: "a", env: "testing", to: { id: "testing-a-1", revision: "0123456789abcdef" }, checked: "good", withData: true, confirm: "testing/a", ...extra });
const snapshot = { file: "/backups/x.gz", takenAt: at(150) };

test("planText says what a rollback does to the app and to its data", () => {
  const now = Date.parse(at(0));
  const p = plan({ snapshot });
  assert.match(planText(p, true, now).change, /back to 0123456/);
  assert.equal(planText(p, true, now).loss, "Everything written to a since the snapshot, 2h 30m ago, is lost.");
  assert.match(planText(p, true, now).data, /kept for 7 days/);
  assert.equal(planText(p, false, now).loss, "");
  assert.match(planText(p, false, now).data, /stays as it is now/);
  assert.equal(planText(p, true, now).caution, "");
});

test("planText says why the data cannot be restored, and when the target is unproven", () => {
  const t = planText(plan({ noData: "this app takes no backup before a release", checked: "" }), true);
  assert.equal(t.loss, "", "nothing is lost without a snapshot, whatever the checkbox says");
  assert.match(t.data, /stays as it is now: this app takes no backup before a release\./);
  assert.match(t.caution, /never confirmed/);
  assert.match(planText(plan({ checked: "unverifiable" }), false).caution, /never confirmed/);
});

test("planText for a data restore leaves the release alone", () => {
  const t = planText(plan({ kind: "restore", checked: "", snapshot }), true);
  assert.match(t.change, /stays on 0123456/);
  assert.match(t.loss, /is lost/);
  assert.equal(t.caution, "");
});

test("rollbackRequest repeats what was shown", () => {
  assert.deepEqual(rollbackRequest(plan({ snapshot }), true, "testing/a"), { to: "testing-a-1", data: true, snapshot: "/backups/x.gz", confirm: "testing/a" });
  assert.deepEqual(rollbackRequest(plan({ snapshot }), false, "x"), { to: "testing-a-1", data: false, snapshot: "", confirm: "x" });
  assert.deepEqual(rollbackRequest(plan({}), true, "x"), { to: "testing-a-1", data: false, snapshot: "", confirm: "x" });
});

test("eventText names what happened to the data and who asked", () => {
  assert.equal(eventText({ state: "backed-up" }), "data saved");
  assert.equal(eventText({ state: "data-restored" }), "data restored");
  assert.equal(eventText({ state: "rollback-asked" }), "rollback asked for");
});
