import { test } from "node:test";
import assert from "node:assert/strict";
import { dismiss, isDismissed } from "./dismiss.js";

const at = (h) => new Date(Date.UTC(2026, 10, 26, h)).toISOString();
const now = Date.parse(at(12));

test("what was dismissed stays away until it happens again", () => {
  const dismissed = dismiss({}, "errors shop", at(10), now);
  assert.equal(isDismissed(dismissed, "errors shop", at(10)), true);
  assert.equal(isDismissed(dismissed, "errors shop", at(11)), false);
  assert.equal(isDismissed(dismissed, "errors blog", at(9)), false);
  assert.equal(isDismissed({}, "errors shop", at(1)), false);
});

test("dismiss keeps the others and forgets the old ones", () => {
  const old = now - 9 * 86400000;
  assert.deepEqual(dismiss({ a: old, b: now - 1000 }, "c", at(11), now), { b: now - 1000, c: Date.parse(at(11)) });
});
