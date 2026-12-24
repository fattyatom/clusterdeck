import { test } from "node:test";
import assert from "node:assert/strict";
import { filterTasks, kindText, scheduleText } from "./tasks.js";

test("scheduleText says when a task runs, and when it will not", () => {
  assert.equal(scheduleText({ schedule: "@daily", timeZone: "" }), "@daily");
  assert.equal(scheduleText({ schedule: "0 4 * * *", timeZone: "Europe/Oslo" }), "0 4 * * * (Europe/Oslo)");
  assert.equal(scheduleText({ schedule: "@daily", suspended: true }), "@daily (off)");
  assert.equal(scheduleText({ schedule: "" }), "–");
  assert.equal(scheduleText({ suspended: true }), "off");
});

test("kindText is the role in words", () => {
  assert.equal(kindText({ role: "restore-check" }), "restore check");
});

const task = (namespace, name, role, platform, text, tone) => ({ namespace, name, role, platform, status: { text, tone } });
const tasks = [
  task("shop", "db-backup", "backup", "Kubernetes", "ok", "good"),
  task("shop", "db-check", "restore-check", "Kubernetes", "stale", "warn"),
  task("wiki", "reindex", "job", "Docker", "failed (exit 3)", "bad"),
];
const names = (filters) => filterTasks(tasks, filters).map((t) => t.name);

test("filterTasks needs every word, in the name, kind, platform or health", () => {
  assert.deepEqual(names({}), ["db-backup", "db-check", "reindex"]);
  assert.deepEqual(names({ q: " SHOP/db " }), ["db-backup", "db-check"]);
  assert.deepEqual(names({ q: "shop restore" }), ["db-check"]);
  assert.deepEqual(names({ q: "docker" }), ["reindex"]);
  assert.deepEqual(names({ q: "exit 3" }), ["reindex"]);
  assert.deepEqual(names({ q: "nothing" }), []);
});

test("filterTasks can keep only what is in trouble", () => {
  assert.deepEqual(names({ state: "trouble" }), ["db-check", "reindex"]);
  assert.deepEqual(names({ state: "trouble", q: "shop" }), ["db-check"]);
  assert.deepEqual(names({ state: "other" }).length, 3);
});
