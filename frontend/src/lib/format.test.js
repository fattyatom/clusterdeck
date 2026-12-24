import { test } from "node:test";
import assert from "node:assert/strict";
import { containersHref, fmtBytes, fmtCores, fmtValue, fmtAgo, pct, bounds, linePath, parseRoute, rolloutsHref, releasesHref, appsHref, fmtAge, shortRev, autoRollbackText, linkify, matchesApp, parseQuery, withQuery, pointAt, seriesStats, zoomed, timeOf, logsHref, shortTag } from "./format.js";

test("containersHref keeps only the filters that are set, safe for an address", () => {
  assert.equal(containersHref({ q: "node a&b", phase: "" }), "#containers?q=node+a%26b");
});

test("fmtBytes picks a binary unit", () => {
  assert.equal(fmtBytes(512), "512 B");
  assert.equal(fmtBytes(1536), "1.5 KiB");
  assert.equal(fmtBytes(8 * 1024 ** 3), "8.0 GiB");
  assert.equal(fmtBytes(null), "–");
});

test("fmtCores switches from millicores to cores", () => {
  assert.equal(fmtCores(250), "250m");
  assert.equal(fmtCores(1500), "1.50 cores");
  assert.equal(fmtCores(16000), "16.0 cores");
});

test("fmtValue follows the panel unit", () => {
  assert.equal(fmtValue(0.5, "cores"), "500m");
  assert.equal(fmtValue(null, "cores"), "–");
  assert.equal(fmtValue(2048, "bytes"), "2.0 KiB");
  assert.equal(fmtValue(3, "count"), "3");
});

test("fmtAgo covers past, future and missing", () => {
  const now = Date.parse("2026-01-01T12:00:00Z");
  assert.equal(fmtAgo("2026-01-01T11:59:30Z", now), "30s ago");
  assert.equal(fmtAgo("2026-01-01T10:00:00Z", now), "2h ago");
  assert.equal(fmtAgo("2026-01-01T12:05:00Z", now), "in 5m");
  assert.equal(fmtAgo(null, now), "never");
});

test("pct clamps and tolerates missing data", () => {
  assert.equal(pct(50, 200), 25);
  assert.equal(pct(300, 200), 100);
  assert.equal(pct(null, 200), null);
  assert.equal(pct(1, 0), null);
});

test("bounds and linePath scale points into the box", () => {
  const series = [{ label: "a", points: [{ t: 0, v: 0 }, { t: 10, v: 10 }] }];
  const b = bounds(series);
  assert.deepEqual(b, { tMin: 0, tMax: 10, low: 0, high: 10, vMin: 0, vMax: 11 });
  assert.equal(linePath(series[0].points, b, 100, 110), "M0.0,110.0 L100.0,10.0");
  assert.equal(bounds([{ label: "x", points: [] }]), null);
});

test("bounds fit the values shown, with room around them", () => {
  const at = (...values) => bounds([{ label: "a", points: values.map((v, t) => ({ t, v })) }]);
  const { vMin, vMax } = at(100, 110);
  assert.deepEqual([vMin, vMax], [99, 111]);
  assert.equal(at(1, 11).vMin, 0, "never below zero");
  assert.deepEqual([at(5, 5).vMin, at(5, 5).vMax], [0, 5.5], "a flat line stands on zero");
  assert.deepEqual([at(0, 0).vMin, at(0, 0).vMax], [0, 1]);
  assert.equal(linePath([{ t: 0, v: 99 }, { t: 1, v: 111 }], at(100, 110), 10, 10), "M0.0,10.0 L10.0,0.0");
});

test("zoomed is the part of the time that the address names, if it names one", () => {
  assert.deepEqual(zoomed({ from: "10", to: "20" }), { from: 10, to: 20 });
  for (const q of [{}, { from: "10" }, { from: "20", to: "10" }, { from: "x", to: "20" }]) assert.equal(zoomed(q), null);
});

test("parseRoute opens Activity and an application's releases", () => {
  assert.deepEqual(parseRoute("#activity"), { view: "activity" });
  assert.deepEqual(parseRoute("#infra"), { view: "infra" });
  assert.deepEqual(parseRoute("#load?range=24h"), { view: "infra" }, "the address the graphs had");
  assert.deepEqual(parseRoute("#docker"), { view: "activity" }, "the address of the runs of doco-cd");
  assert.deepEqual(parseRoute(releasesHref("shop testing")), { view: "releases", application: "shop testing" });
  assert.deepEqual(parseRoute("#releases"), { view: "overview" });
});

test("parseRoute round-trips rollouts and apps links", () => {
  assert.deepEqual(parseRoute(""), { view: "overview" });
  assert.deepEqual(parseRoute("#containers"), { view: "containers" });
  assert.deepEqual(parseRoute("#tasks?q=shop"), { view: "tasks" });
  assert.deepEqual(parseRoute("#backups"), { view: "tasks" }, "the address it had before");
  assert.deepEqual(parseRoute("#nonsense"), { view: "overview" });
  assert.deepEqual(parseRoute(rolloutsHref("shop-testing", "my app")), { view: "app", namespace: "shop-testing", app: "my app" });
  assert.deepEqual(parseRoute(appsHref()), { view: "apps", env: "", group: "" });
  assert.deepEqual(parseRoute(appsHref("testing")), { view: "apps", env: "testing", group: "" });
  assert.deepEqual(parseRoute(appsHref("production", "my app")), { view: "apps", env: "production", group: "my app" });
});

test("an address carries filters after its page", () => {
  assert.deepEqual(parseRoute("#apps/testing/shop?q=web"), { view: "apps", env: "testing", group: "shop" });
  assert.deepEqual(parseQuery("#apps/testing?q=web+shop&x=a%3Fb"), { q: "web shop", x: "a?b" });
  assert.deepEqual(parseQuery("#load?range=1h?2"), { range: "1h?2" });
  assert.deepEqual(parseQuery("#load"), {});
  assert.deepEqual(parseQuery(""), {});
  assert.deepEqual(parseQuery("#apps?q=%"), { q: "%" });
});

test("withQuery changes some filters and keeps the rest", () => {
  assert.equal(withQuery("#apps/testing", { q: "a b&c" }), "#apps/testing?q=a+b%26c");
  assert.equal(withQuery("#load?range=24h&x=1", { range: "1h" }), "#load?range=1h&x=1");
  assert.equal(withQuery("#load?range=24h", { range: "" }), "#load");
  assert.equal(withQuery("", { phase: "Failed" }), "#overview?phase=Failed");
});

test("parseRoute falls back to Overview for a link that is not valid percent-encoding", () => {
  for (const hash of ["#apps/%", "#releases/%zz", "#rollouts/%E0%A4%A/x"]) {
    assert.deepEqual(parseRoute(hash), { view: "overview" }, hash);
  }
});

test("fmtAge drops the ago and tolerates missing times", () => {
  assert.equal(fmtAge("2026-01-01T00:00:00Z", Date.parse("2026-01-01T02:30:00Z")), "2h");
  assert.equal(fmtAge(undefined), "–");
});

test("shortRev", () => {
  assert.equal(shortRev("abcdef1234"), "abcdef1");
  assert.equal(shortRev(""), "–");
});

test("autoRollbackText explains each state", () => {
  const r = (auto, allowed, reason = "") => ({ rollback: { auto, allowed, reason, grace: "5m0s" } });
  const covered = { ...r(false, true), manager: { application: "shop-testing" } };
  assert.match(autoRollbackText(covered, true, ["shop-testing"]), /^A release that fails is rolled back in git without asking/);
  assert.match(autoRollbackText(covered, true, ["blog-testing"]), /Annotate/);
  assert.match(autoRollbackText(covered, false, ["shop-testing"]), /off for this clusterdeck install/);
  assert.match(autoRollbackText(r(true, true), false), /off for this clusterdeck install/);
  assert.match(autoRollbackText(r(false, true), true), /Annotate/);
  assert.match(autoRollbackText(r(true, false, "self-heals"), true), /cannot act, for the reason above/);
  assert.match(autoRollbackText(r(true, true), true), /after 5m0s/);
  const pr = { rollback: { auto: true, allowed: true, mode: "pull-request", grace: "5m0s" } };
  assert.match(autoRollbackText(pr, true), /opens a rollback pull request after 5m0s/);
});

test("linkify splits out https links only", () => {
  assert.deepEqual(linkify("opened pull request #9: https://github.com/o/r/pull/9"), [
    { text: "opened pull request #9: " },
    { text: "https://github.com/o/r/pull/9", href: "https://github.com/o/r/pull/9" },
  ]);
  assert.deepEqual(linkify("no links, javascript:alert(1)"), [{ text: "no links, javascript:alert(1)" }]);
  assert.deepEqual(linkify(""), []);
});

test("matchesApp needs every word to appear somewhere on the card", () => {
  const a = { name: "shop", namespace: "shop-testing", group: "bakery", argo: [{ application: "shop-testing" }], workloads: [{ name: "worker" }] };
  assert.equal(matchesApp(a, ""), true);
  assert.equal(matchesApp(a, "SHOP"), true);
  assert.equal(matchesApp(a, "shop worker"), true);
  assert.equal(matchesApp(a, "bakery"), true);
  assert.equal(matchesApp(a, "shop redis"), false);
  assert.equal(matchesApp(a, "photos"), false);
});

test("pointAt finds the nearest point", () => {
  const pts = [{ t: 0, v: 1 }, { t: 10, v: 2 }, { t: 20, v: 3 }];
  assert.equal(pointAt(pts, -5).v, 1);
  assert.equal(pointAt(pts, 4).v, 1);
  assert.equal(pointAt(pts, 5).v, 1);
  assert.equal(pointAt(pts, 6).v, 2);
  assert.equal(pointAt(pts, 19).v, 3);
  assert.equal(pointAt(pts, 99).v, 3);
  assert.equal(pointAt([], 3), null);
});

test("timeOf reads a range or a zoom from the address, and falls back to six hours", () => {
  assert.deepEqual(timeOf({}), { range: "6h", params: "range=6h", text: "last 6h" });
  assert.equal(timeOf({ range: "24h" }).params, "range=24h");
  assert.equal(timeOf({ range: "1y" }).range, "6h");
  const part = timeOf({ range: "24h", from: "1000", to: "2000" });
  assert.equal(part.params, "from=1000&to=2000");
  assert.equal(part.range, undefined);
  assert.match(part.text, / to /);
});

test("logsHref and its route name an app in an environment", () => {
  const href = logsHref("testing", "a b", { level: "error" });
  assert.equal(href, "#logs/testing/a%20b?level=error");
  assert.deepEqual(parseRoute(href), { view: "logs", env: "testing", group: "a b" });
  assert.deepEqual(parseRoute("#logs"), { view: "overview" });
});

test("seriesStats sums up a series", () => {
  assert.deepEqual(seriesStats([{ t: 0, v: 2 }, { t: 1, v: 6 }, { t: 2, v: 4 }]), { latest: 4, avg: 4, peak: 6 });
  assert.deepEqual(seriesStats([]), { latest: null, avg: null, peak: null });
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
