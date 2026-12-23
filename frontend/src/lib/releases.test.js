import { test } from "node:test";
import assert from "node:assert/strict";
import { activityItems, autoText, gates, waitText, changeText, checkText, currentId, eventText, findGroup, releaseColumns, releasesPath, revisionLabel, signalIcon, stateOf, unlistedColumns, offerText, planText, rollbackRequest } from "./releases.js";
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
    unsettled: [],
  });
  assert.deepEqual(items.map((i) => i.key), ["moving", "stuck", "pr-9", "pr-5", "done", "undone"]);
  assert.equal(items[3].text, "queued");
  assert.equal(items[3].detail, "waiting on soak · 20m left");
});

test("a failure stays on top only until a newer release of the app was applied", () => {
  const failed = { check: { state: "failed" } };
  const shop = (id, state, min, extra) => release(id, state, min, { application: "shop", ...extra });
  const top = (...releases) => activityItems({ releases, merged: [{ pr: 9, app: "m", env: "production", since: at(3) }], queued: [], unsettled: [] })
    .map((i) => i.key).join(" ").split(" pr-9")[0];
  const old = shop("old", "applied", 60, failed);
  assert.equal(top(old), "old");
  assert.equal(top(shop("new", "applied", 5, { check: { state: "good" } }), old), "pr-9 new old");
  assert.equal(top(shop("new", "applied", 5, failed), old), "new", "the newest failure is the one that counts");
  assert.equal(top(shop("new", "applied", 5), shop("old", "failed", 60)), "pr-9 new old");
  assert.equal(top(shop("new", "rolling-out", 5), old), "new old", "a newer one still under way replaces nothing yet");
  assert.equal(top(shop("new", "blocked", 5), old), "new old");
  assert.equal(top(release("other", "applied", 5), old), "old", "another app's release replaces nothing");
});

test("activityItems describes a release by its merge, and by its message first", () => {
  const merged = { pr: 7, url: "https://x/7", by: "pin-promoter", from: "1", to: "2" };
  const watch = [{ pr: 7, app: "a", env: "production", since: at(9), watch_remaining_s: 2280 }];
  const [i] = activityItems({ releases: [release("a", "applied", 1, { merged })], merged: watch, queued: [], unsettled: [] });
  assert.equal(i.pr, 7);
  assert.equal(i.by, "pin-promoter");
  assert.equal(i.change, "1 → 2");
  assert.equal(i.revision, "0123456");
  assert.equal(i.detail, "watch · 38m left");
  const [j, ...rest] = activityItems({ releases: [release("a", "failed", 1, { merged, message: "Degraded" })], merged: watch, queued: [], unsettled: [] });
  assert.equal(j.detail, "Degraded");
  assert.equal(rest.length, 0, "a merged pull request with a release is one line, not two");
});

test("activityItems says when a merge has not reached Argo CD", () => {
  const m = { pr: 9, app: "a", env: "testing", since: at(10), watch_remaining_s: 600, argo: { application: "a-testing" } };
  const detail = (releases, row = m) => activityItems({ releases, merged: [row], queued: [], unsettled: [] }).find((i) => i.pr === 9).detail;
  assert.equal(detail([]), "waiting for Argo CD");
  assert.equal(detail([release("a", "applied", 20)]), "waiting for Argo CD");
  assert.equal(detail([release("a", "applied", 5)]), "watch · 10m left");
  assert.equal(detail([], { ...m, argo: null }), "watch · 10m left");
  assert.equal(detail([], { ...m, argo: null, watch_remaining_s: null }), "");
});

const card = (namespace, name, application, env, group = namespace) => ({ namespace, name, env, group, healthy: true, workloads: [], argo: application ? [{ namespace: "argocd", application }] : [] });
const catalog = buildCatalog([card("shop", "web", "shop", "production"), card("shop-testing", "web", "shop-testing", "testing", "shop"), card("argocd", "argocd", "", "platform")]);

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
  const want = [["testing", ["archiver-testing"]], ["production", ["archiver"]]];
  for (const name of ["archiver", "archiver-testing"]) {
    assert.deepEqual(unlistedColumns(name).map((c) => [c.id, c.applications]), want);
  }
  assert.equal(unlistedColumns("archiver")[0].label, "Testing");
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
    unsettled: [],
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

test("waitText names the remaining window", () => {
  assert.equal(waitText({ waiting_on: "soak", soak_remaining_s: 600 }), "soak · 10m left");
  assert.equal(waitText({ waiting_on: "watch", watch_remaining_s: 2400 }), "watch · 40m left");
  assert.equal(waitText({ waiting_on: "CI" }), "CI");
  assert.equal(waitText({}), "–");
});

test("gates lists the checks of an open pull request, skipping missing ones", () => {
  assert.deepEqual(gates({ health: "failure", health_detail: "3 error lines", ci: "success", soak_remaining_s: 600 }), [
    { text: "health ✗", tone: "bad", title: "health: failure · 3 error lines" },
    { text: "CI ✓", tone: "good", title: "CI: success" },
  ]);
  assert.deepEqual(gates({ health: "unknown", ci: "pending" }), [
    { text: "health ?", tone: "muted", title: "health: unknown" },
    { text: "CI pending", tone: "info", title: "CI: pending" },
  ]);
  assert.deepEqual(gates({}), []);
});

const queued = (extra) => activityItems({ releases: [], merged: [], unsettled: [], queued: [{ pr: 5, app: "q", env: "production", since: at(1), from: "1", to: "2", ...extra }] })[0];

test("a queued pull request says what the check it waits on reports", () => {
  assert.equal(queued({ waiting_on: "CI", ci: "pending", ci_detail: "waiting on: build" }).detail, "waiting on CI (waiting on: build)");
  assert.equal(queued({ waiting_on: "health", health: "pending" }).detail, "waiting on health");
  assert.equal(queued({ waiting_on: "human", health: "success", health_detail: "green", ci: "success", ci_detail: "all green" }).detail, "waiting on human");
});

test("a failing check turns a queued pull request red, whatever it waits on", () => {
  const i = queued({ waiting_on: "soak", soak_remaining_s: 600, health: "failure", health_detail: "3 error lines", ci: "success" });
  assert.deepEqual([i.tone, i.icon, i.text], ["bad", "✕", "queued"]);
  assert.equal(i.detail, "waiting on soak · 10m left; health failed (3 error lines)");
  assert.deepEqual(i.gates.map((g) => g.text), ["health ✗", "CI ✓"]);
  assert.equal(queued({ waiting_on: "health", health: "failure", health_detail: "3 error lines" }).detail, "waiting on health (3 error lines)");
  assert.equal(queued({ waiting_on: "health", health: "success", ci: "failure" }).detail, "waiting on health; CI failed");
  assert.equal(queued({ waiting_on: "merge", health: "success", ci: "success" }).tone, "muted");
});

test("a pull request keeps its notes, and says when it is a rollback", () => {
  assert.deepEqual(queued({ waiting_on: "CI", notes: ["soak unknown: no bump"] }).notes, ["soak unknown: no bump"]);
  assert.deepEqual(queued({ waiting_on: "CI" }).notes, []);
  assert.equal(queued({ waiting_on: "CI", kind: "rollback" }).text, "queued rollback");
  assert.equal(queued({ waiting_on: "CI", kind: "promotion" }).text, "queued");
  const [m] = activityItems({ releases: [], queued: [], unsettled: [], merged: [{ pr: 6, app: "m", env: "production", since: at(1), kind: "rollback", health: "merged", ci: "merged" }] });
  assert.equal(m.text, "merged rollback");
  assert.deepEqual(m.gates, []);
});

test("an app Argo CD has not settled is a line among what moves", () => {
  const app = (name, sync, health, min) => ({ app: name, env: "testing", kind: "sync", to: "3f2a9c1", health, waiting_on: sync === "Synced" && health !== "Healthy" ? "health" : "sync", since: min == null ? undefined : at(min), argo: { namespace: "argocd", application: `${name}-testing`, sync, health, revision: "3f2a9c1e5b7d44aa" } });
  const items = activityItems({
    releases: [release("moving", "rolling-out", 5), release("done", "applied", 1)], merged: [],
    queued: [{ pr: 5, app: "q", env: "production", since: at(1), waiting_on: "CI" }],
    unsettled: [app("drifted", "OutOfSync", "Healthy", 2), app("broken", "Synced", "Degraded", 9), app("busy", "Synced", "Healthy"), app("slow", "Synced", "Progressing", 10)],
  });
  assert.deepEqual(items.map((i) => i.key), ["argo-argocd/drifted-testing", "moving", "argo-argocd/broken-testing", "argo-argocd/slow-testing", "argo-argocd/busy-testing", "pr-5", "done"]);
  const by = Object.fromEntries(items.map((i) => [i.app, i]));
  assert.deepEqual([by.drifted.text, by.drifted.tone, by.drifted.detail], ["out of sync", "warn", "Argo CD reports OutOfSync, Healthy"]);
  assert.deepEqual([by.broken.text, by.broken.tone, by.broken.detail], ["not healthy", "bad", "Argo CD reports Synced, Degraded"]);
  assert.deepEqual([by.busy.text, by.busy.tone], ["syncing", "info"]);
  assert.deepEqual([by.slow.text, by.slow.tone], ["not healthy", "warn"]);
  assert.equal(by.drifted.application, "drifted-testing");
  assert.equal(by.drifted.revision, "3f2a9c1");
});

test("autoText names the applications that are rolled back without a person", () => {
  const columns = [{ applications: ["shop-testing", "shop-jobs-testing"] }, { applications: ["shop"] }];
  assert.equal(autoText(columns, []), "");
  assert.equal(autoText(columns, undefined), "");
  assert.equal(autoText(columns, ["blog-testing", "docker/shop-testing"]), "");
  assert.match(autoText(columns, ["shop-testing"]), /^A release of shop-testing that fails is rolled back without asking/);
  assert.match(autoText(columns, ["shop-jobs-testing", "shop-testing"]), /^A release of shop-testing, shop-jobs-testing that fails/);
});

test("eventText names a rollback that was left to a person", () => {
  assert.equal(eventText({ state: "rollback-held" }), "not rolled back automatically");
});
