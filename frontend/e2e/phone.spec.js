// The narrow layout: nothing runs off the side, and the app list that the
// layout hides can be opened.
import { test, expect, need } from "./fixtures.js";
import { appsHref, containerHref } from "../src/lib/format.js";
import { appPageHref } from "../src/lib/catalog.js";

test.use({ viewport: { width: 375, height: 740 } });

const sideways = (page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

test("no view scrolls sideways", async ({ page, world }) => {
  const { app } = need(await world.allRollouts(), () => true, "a Deployment");
  const pod = need(world.containers, (c) => c.containers.length, "a pod");
  const views = [
    ["#overview", ".kpis"],
    ["#apps", ".app-tile"],
    [appPageHref(app), ".log-line"],
    [`#rollouts/${app.namespace}/${app.name}`, "section.rollout"],
    ["#containers", "main table"],
    [containerHref(pod.namespace, pod.name), ".log-line"],
    [containerHref(pod.namespace, pod.name, { logs: "pod" }), ".log-scroll .log-line"],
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
