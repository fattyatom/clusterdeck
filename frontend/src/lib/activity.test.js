import { test } from "node:test";
import assert from "node:assert/strict";
import { activityDelay, pullsText } from "./activity.js";

const at = (min) => new Date(Date.UTC(2026, 11, 21, 12, 0) - min * 60000).toISOString();

test("activityDelay asks again soon while pull requests are being read", () => {
  assert.equal(activityDelay({ refreshing: true }), 2000);
  assert.equal(activityDelay({ refreshing: false }), 10000);
  assert.equal(activityDelay(null), 10000);
});

test("pullsText says when pull requests are missing or old, not on every refresh", () => {
  const now = Date.parse(at(0));
  assert.equal(pullsText({ refreshing: true }, now), "Reading pull requests from GitHub…");
  assert.equal(pullsText({ refreshing: true, pullsAt: at(180) }, now), "Pull requests are from 3h ago. Refreshing…");
  assert.equal(pullsText({ refreshing: true, pullsAt: at(2) }, now), "Pull requests are from 2m ago. Refreshing…");
  assert.equal(pullsText({ refreshing: true, pullsAt: at(1) }, now), "");
  assert.equal(pullsText({ refreshing: false, pullsAt: at(180) }, now), "");
  assert.equal(pullsText({ refreshing: false }, now), "");
});
