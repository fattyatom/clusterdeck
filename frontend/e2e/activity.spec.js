import { test, expect, need, esc } from "./fixtures.js";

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
    route.fulfill({ json: answered ? full : { ...full, queued: [], merged: [], pullsAt: undefined, refreshing: true } }));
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
    route.fulfill({ json: { env: "testing", releases: [], queued: [], merged: [], notices: [], refreshing: true } }));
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
  await page.route("**/api/activity", (route) => route.fulfill({ json: { env: "testing", releases: [], queued: [], merged: [], notices: [notice] } }));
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
