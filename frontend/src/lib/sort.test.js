import { test } from "node:test";
import assert from "node:assert/strict";
import { nextSort, readSort, severity, sortRows } from "./sort.js";

const head = ["Image", { title: "Restarts", by: (r) => r.n }, { title: "Last success", by: (r) => r.at }];
const rows = [{ id: "a", n: 10 }, { id: "b", n: 9 }, { id: "c" }, { id: "d", n: 10 }];
const ids = (list) => list.map((r) => r.id).join("");

test("readSort finds the column an address names, and its direction", () => {
  assert.deepEqual(readSort(head, "restarts"), { column: head[1], desc: false });
  assert.deepEqual(readSort(head, "-last-success"), { column: head[2], desc: true });
});

test("readSort ignores a column that does not exist or cannot be sorted", () => {
  for (const value of [undefined, "", "-", "colour", "image"]) assert.equal(readSort(head, value), null, String(value));
});

test("nextSort goes up, down, and back to the order of the server", () => {
  assert.equal(nextSort(head[2], null), "last-success");
  assert.equal(nextSort(head[2], { column: head[2], desc: false }), "-last-success");
  assert.equal(nextSort(head[2], { column: head[2], desc: true }), "");
  assert.equal(nextSort(head[2], { column: head[1], desc: false }), "last-success");
});

test("sortRows sorts numbers as numbers, keeps equal rows in order, and puts rows without a value last", () => {
  assert.equal(ids(sortRows(rows, { column: head[1], desc: false })), "badc");
  assert.equal(ids(sortRows(rows, { column: head[1], desc: true })), "adbc");
});

test("sortRows leaves the rows as they came without a choice, and never changes the list itself", () => {
  assert.equal(sortRows(rows, null), rows);
  sortRows(rows, { column: head[1], desc: false });
  assert.equal(ids(rows), "abcd");
});

test("sortRows sorts names as people do", () => {
  const by = { column: { by: (r) => r }, desc: false };
  assert.deepEqual(sortRows(["web-10", "Web-9", "api"], by), ["api", "Web-9", "web-10"]);
});

test("severity puts trouble first and an unknown tone last", () => {
  const tones = ["good", "", "info", "bad", "warn"].map((tone) => ({ tone }));
  assert.deepEqual(sortRows(tones, { column: { by: severity }, desc: false }).map((s) => s.tone), ["bad", "warn", "info", "good", ""]);
  assert.equal(severity(undefined), undefined);
});
