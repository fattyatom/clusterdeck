import { test } from "node:test";
import assert from "node:assert/strict";
import { autoText, changeText, findGroup, releaseColumns, releasesPath, revisionLabel, signalIcon, unlistedColumns, offerText, planText, rollbackRequest } from "./releases.js";

const at = (min) => new Date(Date.UTC(2026, 11, 21, 12, 0) - min * 60000).toISOString();

test("revisionLabel shortens commits and leaves versions whole", () => {
  assert.equal(revisionLabel("0123456789abcdef"), "0123456");
  assert.equal(revisionLabel("v1.16.2-rc.1"), "v1.16.2-rc.1");
  assert.equal(revisionLabel(undefined), "–");
});

test("changeText prefers versions over the title", () => {
  assert.equal(changeText({ from: "1", to: "2", title: "bump" }), "1 → 2");
  assert.equal(changeText({ to: "2", title: "bump" }), "bump");
  assert.equal(changeText({}), "");
  assert.equal(changeText(undefined), "");
});

const group = (key, namespace, name, application) => ({ key, apps: [{ namespace, name }], argo: application ? [{ namespace: "argocd", application }] : [] });
const catalog = [
  { id: "testing", groups: [group("shop", "shop-testing", "web", "shop-testing")] },
  { id: "production", groups: [group("shop", "shop", "web", "shop")] },
  { id: "platform", groups: [group("argocd", "argocd", "argocd", "")] },
];

test("findGroup resolves an Argo CD application or a namespaced app", () => {
  assert.equal(findGroup(catalog, { application: "shop-testing" }).env.id, "testing");
  assert.equal(findGroup(catalog, { namespace: "shop", app: "web" }).env.id, "production");
  assert.equal(findGroup(catalog, { application: "ghost" }), null);
  assert.equal(findGroup(catalog, { namespace: "shop", app: "ghost" }), null);
});

test("releaseColumns has one column per environment with an Argo CD application", () => {
  const columns = releaseColumns(catalog, "shop");
  assert.deepEqual(columns.map((c) => [c.label, c.applications]), [["Testing", ["shop-testing"]], ["Production", ["shop"]]]);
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

test("autoText names the applications that are rolled back without a person", () => {
  const columns = [{ applications: ["shop-testing", "shop-jobs-testing"] }, { applications: ["shop"] }];
  assert.equal(autoText(columns, []), "");
  assert.equal(autoText(columns, undefined), "");
  assert.equal(autoText(columns, ["blog-testing", "docker/shop-testing"]), "");
  assert.match(autoText(columns, ["shop-testing"]), /^A release of shop-testing that fails is rolled back without asking/);
  assert.match(autoText(columns, ["shop-jobs-testing", "shop-testing"]), /^A release of shop-testing, shop-jobs-testing that fails/);
});
