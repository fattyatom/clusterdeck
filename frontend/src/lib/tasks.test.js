import { test } from "node:test";
import assert from "node:assert/strict";
import { kindText, scheduleText, taskText } from "./tasks.js";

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

test("taskText has the name, kind, platform and health", () => {
  assert.equal(taskText({ namespace: "shop", name: "db-check", role: "restore-check", platform: "Kubernetes", status: { text: "stale" } }), "shop/db-check restore check Kubernetes stale");
});
