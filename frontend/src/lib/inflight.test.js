import { test } from "node:test";
import assert from "node:assert/strict";
import { fmtDuration, waitTone, waitText, change, changeTitle, shortTag, gates, stateTone, rowKey } from "./inflight.js";

test("fmtDuration rounds to the largest useful unit", () => {
  assert.equal(fmtDuration(0), "done");
  assert.equal(fmtDuration(-5), "done");
  assert.equal(fmtDuration(42), "42s");
  assert.equal(fmtDuration(2400), "40m");
  assert.equal(fmtDuration(3600), "1h");
  assert.equal(fmtDuration(5400), "1h 30m");
  assert.equal(fmtDuration(null), "–");
});

test("waitText names the remaining window", () => {
  assert.equal(waitText({ waiting_on: "soak", soak_remaining_s: 600 }), "soak · 10m left");
  assert.equal(waitText({ waiting_on: "watch", watch_remaining_s: 2400 }), "watch · 40m left");
  assert.equal(waitText({ waiting_on: "CI" }), "CI");
  assert.equal(waitText({}), "–");
});

test("a failing gate turns the waiting badge red", () => {
  assert.equal(waitTone({ waiting_on: "health", health: "failure" }), "bad");
  assert.equal(waitTone({ waiting_on: "CI", ci: "failure" }), "bad");
  assert.equal(waitTone({ waiting_on: "health", health: "unknown" }), "warn");
  assert.equal(waitTone({ waiting_on: "merge" }), "good");
  assert.equal(waitTone({ waiting_on: "watch" }), "info");
});

test("change shows from → to when both are known", () => {
  assert.equal(change({ from: "1.2.3", to: "1.2.4" }), "1.2.3 → 1.2.4");
  assert.equal(change({ to: "abc1234" }), "abc1234");
  assert.equal(change({}), "–");
});

test("stateTone maps gate states", () => {
  assert.equal(stateTone("success"), "good");
  assert.equal(stateTone("failure"), "bad");
  assert.equal(stateTone("whatever"), "muted");
});

test("rowKey is unique per pull request or per app sync", () => {
  assert.equal(rowKey({ pr: 7 }), "pr-7");
  assert.equal(rowKey({ kind: "sync", app: "sure", env: "testing" }), "sync-sure-testing");
});

const A = "sha256:f736285a1c0e9b4d7e3f2a6c8b5d1e0f9a7c3b2e4d6f8a0c1b3e5d7f9a2c4e6b8";
const B = "sha256:944d9fa0b2c4e6f8a1c3e5d7f9b2d4f6a8c0e2b4d6f8a1c3e5d7f9b2d4f6a8c0e";

test("shortTag shortens every sha256 digest and leaves other text alone", () => {
  assert.equal(shortTag(A), "f736285");
  assert.equal(shortTag(`nginx@${A}`), "nginx@f736285");
  assert.equal(shortTag(`promote nginx ${A} → ${B} (prod)`), "promote nginx f736285 → 944d9fa (prod)");
  assert.equal(shortTag("SHA256:ABCDEF0123456789"), "ABCDEF0");
  assert.equal(shortTag("1.31.10-alpine"), "1.31.10-alpine");
  assert.equal(shortTag("sha256:abc"), "sha256:abc");
  assert.equal(shortTag(""), "");
  assert.equal(shortTag(undefined), undefined);
});

test("change shortens digests and changeTitle keeps the full value", () => {
  assert.equal(change({ from: A, to: B }), "f736285 → 944d9fa");
  assert.equal(changeTitle({ from: A, to: B }), `${A} → ${B}`);
  assert.equal(changeTitle({ from: "1.2.3", to: "1.2.4" }), "");
});

test("gates lists the open gates and windows, skipping merged and missing ones", () => {
  assert.deepEqual(gates({ health: "failure", health_detail: "3 error lines", ci: "success", soak_remaining_s: 600 }), [
    { text: "health ✗", tone: "bad", title: "health: failure · 3 error lines" },
    { text: "CI ✓", tone: "good", title: "CI: success" },
    { text: "soak 10m", tone: "info", title: "soak: 10m left" },
  ]);
  assert.deepEqual(gates({ health: "merged", ci: "merged", watch_remaining_s: 0 }), [{ text: "watch done", tone: "muted", title: "watch window done" }]);
  assert.deepEqual(gates({ ci: "pending" }), [{ text: "CI pending", tone: "info", title: "CI: pending" }]);
  assert.deepEqual(gates({ health: "Progressing", argo: { health: "Progressing" } }), []);
  assert.deepEqual(gates({}), []);
});
