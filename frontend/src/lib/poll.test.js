import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { compileModule } from "svelte/compiler";
import * as svelte from "svelte/internal/client";

// Runes need a compiler, so this compiles the module as the build does.
const file = new URL("./poll.svelte.js", import.meta.url);
const client = JSON.stringify(import.meta.resolve("svelte/internal/client"));
const code = compileModule(readFileSync(file, "utf8"), { filename: "poll.svelte.js", generate: "client" }).js.code
  .replaceAll(/import (["'])svelte\/[^"']+\1;/g, "")
  .replaceAll(/from (["'])svelte(\/internal\/client)?\1/g, `from ${client}`);
const { poll, polls } = await import(`data:text/javascript,${encodeURIComponent(code)}`);

globalThis.document = Object.assign(new EventTarget(), { visibilityState: "visible" });
const settle = () => new Promise((done) => setImmediate(done));

// shown runs poll as a component that is on screen would, until its end is called.
function shown(t, ...args) {
  let page;
  const end = svelte.effect_root(() => void (page = poll(...args)));
  t.after(end);
  svelte.flush();
  return { page, end };
}

test("the header counts every poll of the page, however seldom it asks, until it leaves", async (t) => {
  const often = shown(t, async () => 1);
  const seldom = shown(t, async () => 2, { every: 600000 });
  await settle();
  assert.deepEqual(polls.map((p) => p.data), [1, 2]);
  often.end();
  assert.deepEqual(polls.map((p) => p.data), [2]);
  seldom.end();
  assert.equal(polls.length, 0);
});

test("a failed try keeps the data and is repeated within ten seconds", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let asked = 0;
  const { page } = shown(t, async () => {
    if (++asked === 2) throw new Error("lost");
    return asked;
  }, { every: 60000 });
  await settle();
  assert.deepEqual([page.data, page.error], [1, ""]);
  t.mock.timers.tick(60000);
  await settle();
  assert.deepEqual([page.data, page.error], [1, "lost"]);
  t.mock.timers.tick(10000);
  await settle();
  assert.deepEqual([page.data, page.error], [3, ""]);
});
