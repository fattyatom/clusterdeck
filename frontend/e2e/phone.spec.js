// The narrow layout: nothing runs off the side, and the app list that the
// layout hides can be opened.
import { test, expect, need, dialog } from "./fixtures.js";
import { appsHref, logsHref } from "../src/lib/format.js";
import { appPageHref } from "../src/lib/catalog.js";

test.use({ viewport: { width: 375, height: 740 } });

const sideways = (page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

test("no view scrolls sideways", async ({ page, world }) => {
  const { app } = need(await world.allRollouts(), () => true, "a Deployment");
  const views = [
    ["#overview", ".kpis"],
    ["#apps", ".app-tile"],
    [appPageHref(app), ".wl"],
    [`#rollouts/${app.namespace}/${app.name}`, "section.rollout"],
    ["#containers", "main table"],
    [logsHref(app.env, app.group), ".log-line"],
    ["#activity", ".activity"],
    ["#tasks", "main table"],
    ["#infra", ".card.chart svg"],
  ];
  for (const [hash, ready] of views) {
    await page.goto(`/${hash}`);
    await expect(page.locator(ready).first()).toBeVisible();
    await expect.poll(() => sideways(page), { message: hash }).toBeLessThanOrEqual(0);
  }
});

test("the app list opens from its button and closes once an app is chosen", async ({ page, world }) => {
  const env = world.defaultEnv;
  const g = need(env.groups, () => true, "an app");
  await page.goto(`/${appsHref(env.id)}`);
  const side = page.getByRole("complementary", { name: "Applications" });
  const toggle = page.getByRole("button", { name: `☰ ${env.label}` });
  await expect(side).toBeHidden();
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await side.getByRole("link", { name: new RegExp(`^${g.key} `) }).click();
  await expect(page.getByRole("heading", { level: 2, name: g.key, exact: true })).toBeVisible();
  await expect(side).toBeHidden();
});

test("the log viewer fits the screen", async ({ page, world }) => {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a pod");
  await page.goto(`/${appPageHref(app)}`);
  await page.getByRole("button", { name: /^Logs/ }).first().click();
  const d = dialog(page, "Logs");
  await expect(d.locator(".log-line").first()).toBeVisible();
  const box = await d.boundingBox();
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(375);
  await expect(d.locator("footer").getByRole("button", { name: "Close" })).toBeInViewport();
});
