import { test } from "node:test";
import assert from "node:assert/strict";
import { settled } from "./action.js";

test("an action that answers shows its result under its own name", async () => {
  assert.deepEqual(await settled("Deploy", async () => ({ result: "synced" })), { ok: true, title: "Deploy", text: "synced", tone: "good" });
});

test("an action that fails says so in the title, with the reason", async () => {
  const fail = async () => { throw new Error("no access"); };
  assert.deepEqual(await settled("Deploy", fail), { ok: false, title: "Deploy failed", text: "no access", tone: "bad" });
});

test("an action can bring its own report instead", async () => {
  const report = { title: "Restarted 1 of 2", text: "web: ok", tone: "warn" };
  assert.deepEqual(await settled("Restart app", async () => report), { ok: true, ...report });
  assert.equal((await settled("Restart app", async () => ({ ...report, tone: "bad" }))).ok, false);
});

test("an action without a result still says something", async () => {
  assert.equal((await settled("Deploy", async () => ({}))).text, "(empty)");
  assert.equal((await settled("Deploy", async () => null)).text, "(empty)");
});
