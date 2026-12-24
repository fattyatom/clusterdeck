import { test } from "node:test";
import assert from "node:assert/strict";
import { freshness } from "./freshness.js";

const now = Date.parse("2026-01-01T12:00:00Z");
const answer = (seconds, error = "") => ({ at: now - seconds * 1000, error });

test("freshness goes by the oldest answer", () => {
  assert.deepEqual(freshness([answer(4), answer(9)], now), { stale: false, text: "updated 9s ago" });
});

test("freshness says when one part of the page stopped refreshing", () => {
  assert.deepEqual(freshness([answer(4), answer(90, "refused")], now), { stale: true, text: "not refreshing · updated 1m ago" });
});

test("freshness says nothing before every part had an answer", () => {
  assert.equal(freshness([], now), null);
  assert.equal(freshness([answer(4), { at: 0, error: "" }], now), null);
});

test("an answer newer than the header's clock is not in the future", () => {
  assert.equal(freshness([answer(-1)], now).text, "updated 0s ago");
});
