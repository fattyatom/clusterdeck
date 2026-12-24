import { test, expect, need, esc } from "./fixtures.js";
import { shortTag } from "../src/lib/format.js";

const line = (page, key) => page.getByRole("row", { name: key, exact: true });

test("every release is a line with its state, app and merge", async ({ page, world }) => {
  const { releases } = await world.activity();
  need(releases, (r) => r.state === "retrying", "a release that is retrying");
  need(releases, (r) => r.state === "failed", "a failed release");
  need(releases, (r) => r.env !== releases[0].env, "releases in two environments");
  await page.goto("/#activity");
  for (const r of releases) {
    await expect(line(page, r.id)).toContainText(r.app);
    await expect(line(page, r.id)).toContainText(r.env);
    if (r.message) await expect(line(page, r.id)).toContainText(r.message);
    if (!r.merged?.pr) continue;
    const link = line(page, r.id).getByRole("link", { name: `#${r.merged.pr}`, exact: true });
    await expect(link).toHaveAttribute("href", r.merged.url);
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(line(page, r.id)).toContainText(`merged by ${r.merged.by}`);
  }
  const retrying = releases.find((r) => r.state === "retrying");
  await expect(line(page, retrying.id)).toContainText(`retrying ${retrying.retry.count}/${retrying.retry.limit}`);
});

test("pull requests that have not reached the cluster are lines too", async ({ page, world }) => {
  const { queued, merged, releases } = await world.activity();
  const q = need(queued, () => true, "an open promotion pull request");
  const m = need(merged, (m) => !releases.some((r) => r.merged?.pr === m.pr), "a merged promotion without a release");
  const both = need(merged, (m) => releases.some((r) => r.merged?.pr === m.pr), "a merged promotion with a release");
  await page.goto("/#activity");
  await expect(line(page, `pr-${q.pr}`)).toContainText("queued");
  await expect(line(page, `pr-${q.pr}`)).toContainText(new RegExp(`waiting on ${esc(q.waiting_on)}`));
  await expect(line(page, `pr-${m.pr}`)).toContainText(`${m.from} → ${m.to}`);
  await expect(line(page, `pr-${both.pr}`)).toHaveCount(0);
});

test("an app opens its releases", async ({ page, world }) => {
  const { releases } = await world.activity();
  const known = new Set(world.apps.flatMap((a) => a.argo.map((s) => s.application)));
  const r = need(releases, (r) => known.has(r.application), "a recent release of an app that runs here");
  await page.goto("/#activity");
  await line(page, r.id).getByRole("link", { name: r.app, exact: true }).click();
  await expect(page.getByRole("listitem", { name: r.id, exact: true })).toBeVisible();
});

test("releases show at once, and pull requests join them when GitHub has answered", async ({ page, world }) => {
  const full = await world.activity();
  const r = need(full.releases, () => true, "a recent release");
  const q = need(full.queued, () => true, "an open promotion pull request");
  let answered = false;
  await page.route("**/api/activity", (route) =>
    route.fulfill({ json: answered ? full : { ...full, lines: full.lines.filter((l) => !l.key.startsWith("pr-")), pullsAt: undefined, refreshing: true } }));
  await page.goto("/#activity");
  await expect(line(page, r.id)).toBeVisible();
  await expect(page.getByRole("status")).toHaveText("Reading pull requests from GitHub…");
  await expect(line(page, `pr-${q.pr}`)).toHaveCount(0);
  answered = true;
  await expect(line(page, `pr-${q.pr}`)).toBeVisible();
  await expect(page.getByRole("status")).toBeEmpty();
});

test("a day is not called quiet before pull requests were read", async ({ page }) => {
  await page.route("**/api/activity", (route) =>
    route.fulfill({ json: { env: "testing", lines: [], notices: [], refreshing: true } }));
  await page.goto("/#activity");
  await expect(page.getByRole("status")).toHaveText("Reading pull requests from GitHub…");
  await expect(page.getByText("Nothing has moved in the last day")).toHaveCount(0);
});

test("coming back to the tab shows the last lines while new ones load", async ({ page, world }) => {
  const { releases } = await world.activity();
  const r = need(releases, () => true, "a recent release");
  await page.goto("/#activity");
  await expect(line(page, r.id)).toBeVisible();
  await page.goto("/#overview");
  await expect(line(page, r.id)).toHaveCount(0);
  let asked = false;
  await page.route("**/api/activity", () => (asked = true));
  await page.goto("/#activity");
  await expect(line(page, r.id)).toBeVisible();
  await expect.poll(() => asked).toBe(true);
});

test("a quiet day says so, under any notice", async ({ page }) => {
  const notice = "records not saved, so they are lost when clusterdeck restarts";
  await page.route("**/api/activity", (route) => route.fulfill({ json: { env: "testing", lines: [], notices: [notice] } }));
  await page.goto("/#activity");
  await expect(page.getByText("Nothing has moved in the last day")).toBeVisible();
  await expect(page.locator(".callout.warn")).toHaveText(notice);
});

test("a release whose checks failed says why", async ({ page, world }) => {
  const { releases } = await world.activity();
  const r = need(releases, (r) => r.check?.state === "failed" && r.check.reasons?.length, "a release whose checks failed");
  await page.goto("/#activity");
  await expect(line(page, r.id)).toContainText("checks failed");
  await expect(line(page, r.id)).toContainText(r.check.reasons[0]);
});

test("a waiting pull request shows its checks, and why one failed", async ({ page, world }) => {
  const { queued } = await world.activity();
  const failing = need(queued, (q) => q.health === "failure" && q.health_detail, "an open promotion whose health check failed");
  const pending = need(queued, (q) => q.waiting_on === "CI" && q.ci === "pending" && q.ci_detail, "an open promotion waiting on CI");
  const noted = need(queued, (q) => q.notes?.length, "an open promotion with a note");
  await page.goto("/#activity");
  await expect(line(page, `pr-${failing.pr}`)).toContainText(failing.health_detail);
  await expect(line(page, `pr-${failing.pr}`).locator(".badge.bad")).toHaveText("health ✗");
  await expect(line(page, `pr-${pending.pr}`)).toContainText(pending.ci_detail);
  await expect(line(page, `pr-${pending.pr}`).getByText("CI pending")).toBeVisible();
  for (const n of noted.notes) await expect(line(page, `pr-${noted.pr}`)).toContainText(n);
});

test("every waiting pull request links out, and a rollback says it is one", async ({ page, world }) => {
  const { queued } = await world.activity();
  need(queued, (q) => q.kind === "rollback", "an open rollback pull request");
  need(queued, (q) => q.kind === "promotion", "an open promotion pull request");
  await page.goto("/#activity");
  for (const q of queued) {
    const row = line(page, `pr-${q.pr}`);
    const link = row.getByRole("link", { name: `#${q.pr}`, exact: true });
    await expect(link).toHaveAttribute("href", q.url);
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", /noopener/);
    await expect(row).toContainText(q.app);
    await expect(row).toContainText(q.env);
    await expect(row.getByText("queued rollback")).toHaveCount(q.kind === "rollback" ? 1 : 0);
  }
});

test("long digests are shortened", async ({ page, world }) => {
  const { queued } = await world.activity();
  const q = need(queued, (q) => /sha256:[0-9a-f]{20,}/.test(q.to), "a promotion to a sha256 digest");
  await page.goto("/#activity");
  await expect(line(page, `pr-${q.pr}`)).toContainText(shortTag(q.to));
  await expect(line(page, `pr-${q.pr}`)).not.toContainText(q.to);
});

test("an app Argo CD reports as not healthy is a line although nothing was released", async ({ page, world }) => {
  const { unsettled, releases } = await world.activity();
  const u = need(unsettled, (u) => u.waiting_on === "health" && !releases.some((r) => r.application === u.argo.application),
    "an application without a recent release that Argo CD reports as not healthy");
  await page.goto("/#activity");
  const row = line(page, `argo-${u.argo.namespace}/${u.argo.application}`);
  await expect(row).toContainText("not healthy");
  await expect(row).toContainText(u.argo.health);
  await expect(row).toContainText(u.env);
  await expect(row.getByRole("link", { name: u.app, exact: true })).toBeVisible();
});

test("a deployment run that broke a Docker app is a line, and links to the app", async ({ page, world }) => {
  const a = need(world.stacks, (a) => a.stack.failed, "a Docker app whose last deployment failed");
  const { lines } = await world.activity();
  const run = need(lines, (l) => l.group === a.group && l.env === a.env && l.detail === a.stack.failed.text, "the run that failed");
  await page.goto("/#activity");
  await expect(line(page, run.key)).toContainText("failed");
  await expect(line(page, run.key)).toContainText(a.stack.failed.text);
  await line(page, run.key).getByRole("link", { name: a.group, exact: true }).click();
  await expect(page.getByRole("row", { name: a.namespace, exact: true })).toContainText("Last deployment failed");
});

test("a run that stopped because doco-cd was updating itself is not a failure", async ({ page, world }) => {
  const { lines } = await world.activity();
  const update = need(lines, (l) => l.detail === "doco-cd was updating itself", "a doco-cd run stopped by its self-update");
  await page.goto("/#activity");
  await expect(line(page, update.key)).toContainText("skipped");
  await expect(line(page, update.key)).toContainText("doco-cd was updating itself");
  await expect(line(page, update.key)).not.toContainText("failed");
});

test("the address Docker had opens Activity", async ({ page }) => {
  await page.goto("/#docker");
  await expect(page.getByRole("heading", { level: 2, name: "Activity" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Docker" })).toHaveCount(0);
});

test("with only doco-cd, its runs still show; with neither, the page says what to set", async ({ page, world }) => {
  const { lines } = await world.activity();
  const run = need(lines, (l) => l.change?.startsWith("deployment run"), "a doco-cd run");
  let config = { ...world.config, releases: false };
  await page.route("**/api/config", (route) => route.fulfill({ json: config }));
  await page.goto("/#activity");
  await expect(page.getByText("set RELEASES_ENV")).toBeVisible();
  await expect(line(page, run.key)).toBeVisible();
  config = { ...config, docker: false };
  let asked = false;
  await page.route("**/api/activity", (route) => {
    asked = true;
    return route.abort();
  });
  await page.reload();
  await expect(page.getByText("set RELEASES_ENV")).toBeVisible();
  expect(asked).toBe(false);
});

test("the In flight tab is gone", async ({ page }) => {
  await page.goto("/#activity");
  const nav = page.getByRole("navigation", { name: "Sections" });
  await expect(nav.getByRole("link", { name: "Activity", exact: true })).toBeVisible();
  await expect(nav.getByRole("link", { name: "In flight" })).toHaveCount(0);
});
