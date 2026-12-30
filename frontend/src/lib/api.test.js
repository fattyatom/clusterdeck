import { test } from "node:test";
import assert from "node:assert/strict";
import { loginTarget, reach } from "./api.js";

test("a 401 that names the login page sends the browser there", () => {
  assert.equal(loginTarget(401, { error: "sign in required", login: "/auth/login?next=%2F" }), "/auth/login?next=%2F");
});

test("anything else is an ordinary error", () => {
  assert.equal(loginTarget(401, "Unauthorized"), null);
  assert.equal(loginTarget(401, { error: "x" }), null);
  assert.equal(loginTarget(403, { login: "/auth/login" }), null);
  assert.equal(loginTarget(200, { login: "/auth/login" }), null);
});

test("only the app's own login page is followed", () => {
  assert.equal(loginTarget(401, { login: "https://evil.example/auth/login" }), null);
  assert.equal(loginTarget(401, { login: "//evil.example/auth/login" }), null);
});

const lost = () => Promise.reject(new TypeError("Load failed"));
const json = (body) => Promise.resolve(Response.json(body));
// tries gives fetch one answer after the other, and says how often it was asked.
function tries(...answers) {
  const seen = { asked: 0, waits: 0 };
  return { seen, fetcher: () => answers[seen.asked++](), wait: async () => void seen.waits++ };
}

test("a read whose connection is lost is asked again, after a pause", async () => {
  const t = tries(lost, lost, () => json({ ok: 1 }));
  assert.deepEqual((await reach("/api/x", {}, t)).body, { ok: 1 });
  assert.deepEqual(t.seen, { asked: 3, waits: 2 });
});

test("a read whose answer breaks off is asked again", async () => {
  const broken = () => Promise.resolve({ headers: new Headers({ "Content-Type": "application/json" }), json: lost });
  assert.deepEqual((await reach("/api/x", {}, tries(broken, () => json([])))).body, []);
});

test("a read that never gets through says so in plain words", async () => {
  const t = tries(lost, lost, lost);
  await assert.rejects(reach("/api/x", {}, t), { message: "The connection to clusterdeck was lost." });
  assert.equal(t.seen.asked, 3);
});

test("an action is never sent twice, and its result is called unknown", async () => {
  const t = tries(lost, () => json({}));
  await assert.rejects(reach("/api/x", { method: "POST" }, t), { message: "The connection to clusterdeck was lost, so this may or may not have been done. Check before trying again." });
  assert.equal(t.seen.asked, 1);
});

test("an answer that is no valid JSON is not called a lost connection", async () => {
  const t = tries(() => Promise.resolve(new Response("{", { headers: { "Content-Type": "application/json" } })));
  await assert.rejects(reach("/api/x", {}, t), SyntaxError);
  assert.equal(t.seen.asked, 1);
});
