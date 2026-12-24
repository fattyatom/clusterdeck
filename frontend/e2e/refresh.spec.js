// Every page keeps itself up to date in the same way, and the header says how old it is.
import { test, expect, need } from "./fixtures.js";

const fresh = (page) => page.locator("header .fresh");
const REASON = "backend-down-e2e";
const refuse = (route) => route.fulfill({ status: 500, json: { error: REASON } });

// count returns how often the page asked for a path so far.
function count(page, path) {
  let n = 0;
  page.on("request", (r) => new URL(r.url()).pathname === path && n++);
  return () => n;
}

async function setHidden(page, hidden) {
  await page.evaluate((hidden) => {
    Object.defineProperty(document, "visibilityState", { configurable: true, get: () => (hidden ? "hidden" : "visible") });
    document.dispatchEvent(new Event("visibilitychange"));
  }, hidden);
}

for (const [name, hash, path, every] of [
  ["Overview", "#overview", "/api/overview", 10_000],
  ["Apps", "#apps", "/api/apps", 10_000],
  ["Containers", "#containers", "/api/containers", 10_000],
  ["Activity", "#activity", "/api/activity", 10_000],
  ["Docker", "#docker", "/api/docker", 30_000],
  ["Tasks", "#tasks", "/api/tasks", 30_000],
]) {
  test(`${name} asks again by itself, once each time`, async ({ page, world }) => {
    await world.activity();
    await page.clock.install();
    const asked = count(page, path);
    await page.goto(`/${hash}`);
    await expect(fresh(page)).toHaveText(/^updated \d+s ago$/);
    expect(asked()).toBe(1);
    await page.clock.runFor(every);
    await expect.poll(asked).toBe(2);
  });
}

test("a new answer is shown without a reload", async ({ page, world }) => {
  await page.clock.install();
  await page.goto("/#overview");
  const kpi = page.locator(".kpi", { hasText: "namespaces" });
  await expect(kpi).toContainText(String(world.overview.namespaces));
  await page.route("**/api/overview", (route) => route.fulfill({ json: { ...world.overview, namespaces: 4321 } }));
  await page.clock.runFor(10_000);
  await expect(kpi).toContainText("4321");
});

test("a hidden tab asks for nothing, and catches up when it is shown", async ({ page }) => {
  await page.clock.install();
  const asked = count(page, "/api/overview");
  await page.goto("/#overview");
  await expect(fresh(page)).toBeVisible();
  await setHidden(page, true);
  await page.clock.runFor(60_000);
  expect(asked()).toBe(1);
  await setHidden(page, false);
  await expect.poll(asked).toBe(2);
});

test("a tab hidden for a moment does not ask again early", async ({ page }) => {
  await page.clock.install();
  const asked = count(page, "/api/overview");
  await page.goto("/#overview");
  await expect(fresh(page)).toBeVisible();
  await setHidden(page, true);
  await page.clock.runFor(2_000);
  await setHidden(page, false);
  await page.clock.runFor(1_000);
  expect(asked()).toBe(1);
});

test("a page that was left asks for nothing more", async ({ page }) => {
  await page.clock.install();
  const asked = count(page, "/api/overview");
  await page.goto("/#overview");
  await expect(fresh(page)).toBeVisible();
  await page.goto("/#tasks");
  await expect(page.getByRole("heading", { name: "Restore", exact: true })).toBeVisible();
  await page.clock.runFor(60_000);
  expect(asked()).toBe(1);
});

test("the header says how old the page is, and that it stopped refreshing", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  await page.clock.install();
  await page.goto("/#overview");
  await expect(fresh(page)).toHaveText(/^updated/);
  await page.route("**/api/overview", refuse);
  await page.clock.runFor(35_000);
  await expect(fresh(page)).toHaveText(/^not refreshing · updated 3\ds ago$/);
  await expect(page.getByText(REASON)).toBeVisible();
  await expect(page.locator(".kpi", { hasText: "namespaces" }), "the last answer stays").toContainText(String(world.overview.namespaces));
  await page.unroute("**/api/overview");
  await page.clock.runFor(10_000);
  await expect(fresh(page)).toHaveText(/^updated \ds ago$/);
  await expect(page.getByText(REASON)).toHaveCount(0);
});

test("a graph that cannot refresh keeps its lines", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const p = need(world.config.panels, () => true, "a metrics panel");
  const card = page.locator(".card.chart", { has: page.getByRole("heading", { name: p.title }) });
  await page.clock.install();
  await page.goto("/#load");
  await expect(card.locator("svg path").first()).toBeVisible();
  await expect(fresh(page)).toHaveText(/^updated/);
  await page.route("**/api/metrics/**", refuse);
  await page.clock.runFor(61_000);
  await expect(fresh(page)).toHaveText(/^not refreshing/);
  await expect(card.locator("svg path").first()).toBeVisible();
});
