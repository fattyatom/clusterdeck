import { test } from "node:test";
import assert from "node:assert/strict";
import { filterItems, matches } from "./filter.js";

test("matches needs every word, in any order and case", () => {
  assert.equal(matches("shop/web Running", " WEB  shop "), true);
  assert.equal(matches("shop/web Running", "shop api"), false);
  assert.equal(matches("shop", undefined), true);
});

const item = (name, platform, tone) => ({ name, platform, status: { tone } });
const items = [item("web", "Kubernetes", "good"), item("api", "Kubernetes", "warn"), item("web-db", "Docker", "bad"), item("job", "Docker", "muted")];
const names = (query) => filterItems(items, query, (i) => i.name, ["platform"]).map((i) => i.name);

test("filterItems keeps everything until something is asked for", () => {
  assert.deepEqual(names({}), ["web", "api", "web-db", "job"]);
  assert.deepEqual(names({ state: "other" }), ["web", "api", "web-db", "job"]);
});

test("filterItems keeps what is in trouble, has the field and has the words", () => {
  assert.deepEqual(names({ state: "trouble" }), ["api", "web-db"]);
  assert.deepEqual(names({ platform: "Docker" }), ["web-db", "job"]);
  assert.deepEqual(names({ q: "web" }), ["web", "web-db"]);
  assert.deepEqual(names({ q: "web", state: "trouble", platform: "Docker" }), ["web-db"]);
  assert.deepEqual(names({ q: "web", state: "trouble", platform: "Kubernetes" }), []);
});
