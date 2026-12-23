import { test } from "node:test";
import assert from "node:assert/strict";
import { newerData, versionAt, versionName, autoNote, BEFORE_UPDATE, STAY, defaultData, dataWarning, restores, rollbackBody, appRows, firstTarget, imagesText, jobText, mergeText, scheduleText, serviceText, stacksText, targetsOf, versionNote } from "./docker.js";

test("appRows puts the environments of an app together", () => {
  const apps = [
    { stack: "production-a", app: "a", env: "production" },
    { stack: "production-b", app: "b", env: "production" },
    { stack: "testing-a", app: "a", env: "testing" },
    { stack: "c", app: "c" },
  ];
  assert.deepEqual(appRows(apps).map((a) => a.stack), ["production-a", "testing-a", "production-b", "c"]);
  assert.equal(apps[1].stack, "production-b", "the input keeps its order");
});

test("appRows has no rows for nothing or an unreadable list", () => {
  assert.deepEqual(appRows([]), []);
  assert.deepEqual(appRows(null), []);
});

test("serviceText prefers the health check over the state", () => {
  assert.equal(serviceText({ role: "service", state: "running", health: "unhealthy" }), "unhealthy");
  assert.equal(serviceText({ role: "service", state: "running" }), "running");
  assert.equal(serviceText({ role: "service", state: "running", health: "none" }), "running");
  assert.equal(serviceText({ role: "service", state: "restarting", health: "unhealthy" }), "restarting");
});

test("serviceText gives the exit code and the role", () => {
  assert.equal(serviceText({ role: "one-shot", state: "exited", exitCode: 0 }), "exited 0 · one-shot");
  assert.equal(serviceText({ role: "job", state: "exited", exitCode: 3 }), "exited 3 · job");
  assert.equal(serviceText({ role: "service", state: "exited", exitCode: 0, manual: true }), "exited 0 · started by hand");
});

test("jobText names the exit code of a failed job", () => {
  assert.equal(jobText({ result: "failed", exitCode: 3 }), "failed (exit 3)");
  assert.equal(jobText({ result: "failed" }), "failed");
  assert.equal(jobText({ result: "failed", exitCode: 0 }), "failed");
  assert.equal(jobText({ result: "succeeded", exitCode: 0 }), "succeeded");
  assert.equal(jobText({ result: "unknown" }), "not known");
});

test("scheduleText says when a job will not run", () => {
  assert.equal(scheduleText({ enabled: true, schedule: "@daily" }), "@daily");
  assert.equal(scheduleText({ enabled: false, schedule: "@daily" }), "@daily (off)");
  assert.equal(scheduleText({ enabled: true }), "–");
  assert.equal(scheduleText({ enabled: false }), "off");
});

test("stacksText names the failed stacks, or else counts what the run covered", () => {
  assert.equal(stacksText({ stacks: ["a", "b"], failedStacks: ["b"] }), "failed: b");
  assert.equal(stacksText({ stacks: ["a", "b"], failedStacks: [] }), "2 stacks");
  assert.equal(stacksText({ stacks: ["a"], failedStacks: [] }), "a");
  assert.equal(stacksText({ stacks: [], failedStacks: [] }), "–");
});

test("a rollback offers every version but the newest, and picks the first it may", () => {
  const versions = [{ revision: "c" }, { revision: "b", blocked: "not deployed then" }, { revision: "a" }];
  assert.deepEqual(targetsOf(versions).map((v) => v.revision), ["b", "a"]);
  assert.equal(firstTarget(versions), "a");
  assert.equal(firstTarget(versions.slice(0, 2)), "");
  assert.deepEqual(targetsOf(null), []);
});

test("versionNote says what runs and what is out of reach", () => {
  assert.equal(versionNote({}), "");
  assert.equal(versionNote({ running: true }), "running now");
  assert.match(versionNote({ running: true, blocked: "it moved" }), /can't be rolled back to: it moved/);
});

test("mergeText says who merges", () => {
  assert.match(mergeText({}), /merges it right away/);
  assert.match(mergeText({ review: "its entry changed" }), /leaves it for you to merge: its entry changed\.$/);
});

test("imagesText leaves out the digests", () => {
  assert.equal(imagesText(["example/shop:2.1@sha256:0123abcd", "redis:8"]), "example/shop:2.1, redis:8");
  assert.equal(imagesText(undefined), "");
});

test("autoNote says that an app is rolled back by itself, and what was last done", () => {
  const now = Date.parse("2026-12-21T12:00:00Z");
  assert.equal(autoNote(undefined, now), "");
  assert.equal(autoNote(null, now), "Rolled back automatically when a new version stops running well.");
  assert.equal(autoNote({ at: "2026-12-21T11:40:00Z", text: "Merged #9." }, now), "20m ago: Merged #9.");
});

const restorable = [{ revision: "ccc", restores: true }, { revision: "bbb", restores: true }, { revision: "aaa" }];

test("data goes back only where both ends can restore it", () => {
  assert.equal(restores(restorable, "bbb"), true);
  assert.equal(restores(restorable, STAY), true);
  assert.equal(restores(restorable, "aaa"), false);
  assert.equal(restores(restorable, ""), false);
  assert.equal(restores([{ revision: "ccc" }, { revision: "bbb", restores: true }], "bbb"), false);
  assert.equal(restores([{ revision: "ccc" }], STAY), false);
  assert.equal(restores(null, STAY), false);
});

test("a rollback asks for a version, a backup, or both", () => {
  assert.deepEqual(rollbackBody(restorable, "bbb", "", "x"), { from: "ccc", to: "bbb", backup: "", confirm: "x" });
  assert.deepEqual(rollbackBody(restorable, "bbb", "b1", "x"), { from: "ccc", to: "bbb", backup: "b1", confirm: "x" });
  assert.deepEqual(rollbackBody(restorable, STAY, "b1", "x"), { from: "ccc", to: "", backup: "b1", confirm: "x" });
  assert.equal(rollbackBody(restorable, STAY, "", "x"), null);
  assert.equal(rollbackBody(restorable, "", "b1", "x"), null);
  assert.equal(rollbackBody(restorable, "ccc", "b1", "x"), null);
  assert.equal(rollbackBody(restorable, "aaa", "b1", "x").backup, "");
});

test("the data goes back with the version when it was copied before the update", () => {
  const versions = [{ revision: "ccc", restores: true }, { revision: "bbb", restores: true, copiedAt: "2026-01-02T00:00:00Z" }, { revision: "aaa", restores: true }];
  assert.equal(defaultData(versions, "bbb"), BEFORE_UPDATE);
  assert.equal(defaultData(versions, "aaa"), "");
  assert.equal(defaultData(versions, STAY), "");
  assert.equal(defaultData(null, ""), "");
  assert.equal(rollbackBody(versions, "bbb", BEFORE_UPDATE, "x").backup, BEFORE_UPDATE);
});

const history = [
  { revision: "ccccccccc", at: "2026-01-03T12:00:00Z", images: ["shop:3@sha256:ab", "db:1"] },
  { revision: "bbbbbbbbb", at: "2026-01-02T12:00:00Z", images: ["shop:2", "db:1"] },
  { revision: "aaaaaaaaa", at: "2026-01-01T12:00:00Z", images: ["shop:2", "db:1"] },
];

test("a backup belongs to the version that ran when it was taken", () => {
  assert.equal(versionAt(history, "2026-01-04T00:00:00Z").revision, "ccccccccc");
  assert.equal(versionAt(history, "2026-01-03T12:10:00Z").revision, "ccccccccc");
  assert.equal(versionAt(history, "2026-01-03T11:59:59Z").revision, "bbbbbbbbb");
  assert.equal(versionAt(history, "2026-01-01T00:00:00Z"), null, "older than the versions that are known");
  assert.equal(versionAt(history, "2026-01-03T12:09:59Z"), null, "the update may not have been deployed yet");
  assert.equal(versionAt(null, "2026-01-04T00:00:00Z"), null);
});

test("a version goes by the images that set it apart, or its commit", () => {
  assert.equal(versionName(history, history[0]), "shop:3");
  assert.equal(versionName(history.slice(1), history[1]), "bbbbbbb");
  assert.equal(versionName([{ revision: "ccccccccc" }, history[1]], { revision: "ccccccccc" }), "ccccccc");
});

test("data of a newer version than the chosen one is pointed out", () => {
  const backups = [{ id: "new", at: "2026-01-04T00:00:00Z" }, { id: "same", at: "2026-01-03T00:00:00Z" }, { id: "unknown", at: "2026-01-03T12:01:00Z" }];
  assert.equal(newerData(history, "bbbbbbbbb", backups, "new"), "shop:3");
  assert.equal(newerData(history, "bbbbbbbbb", backups, "same"), "");
  assert.equal(newerData(history, "bbbbbbbbb", backups, "unknown"), "");
  assert.equal(newerData(history, STAY, backups, "new"), "");
  assert.equal(newerData(history, "bbbbbbbbb", backups, BEFORE_UPDATE), "");
  assert.equal(newerData(history, "bbbbbbbbb", null, "new"), "");
});

test("the warning says what happens to the data", () => {
  assert.match(dataWarning("bbb", ""), /data stays as it is now/);
  assert.match(dataWarning("bbb", "b1"), /version and settings go back too.*is lost.*backed up first/);
  assert.match(dataWarning(STAY, "b1"), /^The app stops while its data is replaced with the older data\. Everything/);
  assert.equal(dataWarning(STAY, ""), "");
});

test("a rollback of only the data is merged like any other", () => {
  assert.match(mergeText(undefined), /merges it right away/);
});
