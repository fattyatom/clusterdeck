// What is chosen on a page is in its address, so a reload, a shared link and
// the back button bring it back.
import { test, expect, need, esc } from "./fixtures.js";
import { appsHref } from "../src/lib/format.js";

const sidebar = (page) => page.getByRole("complementary", { name: "Applications" });
const filter = (page) => sidebar(page).getByRole("searchbox", { name: "Filter apps" });

test("the app filter survives a reload and follows to an app and another environment", async ({ page, world }) => {
  const env = need(world.catalog, (e) => e.id !== world.defaultEnv.id && e.groups.length, "a second environment");
  const g = need(world.defaultEnv.groups, (g) => env.groups.some((o) => o.key === g.key), "an app in both environments");
  await page.goto(`/${appsHref(world.defaultEnv.id)}`);
  await filter(page).pressSequentially(g.key);
  await expect(filter(page), "typing keeps the focus").toBeFocused();
  await expect(page).toHaveURL(new RegExp(`\\?q=${esc(encodeURIComponent(g.key))}$`));
  await page.reload();
  await expect(filter(page)).toHaveValue(g.key);
  await sidebar(page).getByRole("link", { name: new RegExp(`^${esc(g.key)} `) }).click();
  await expect(page.getByRole("heading", { level: 2, name: g.key, exact: true })).toBeVisible();
  await expect(filter(page)).toHaveValue(g.key);
  await sidebar(page).getByRole("link", { name: new RegExp(`^${env.label}`) }).click();
  await expect(page).toHaveURL(new RegExp(`${esc(appsHref(env.id, g.key))}\\?q=`));
  await expect(filter(page)).toHaveValue(g.key);
});

test("typing a filter is not a step for the back button", async ({ page }) => {
  await page.goto("/#activity");
  await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Apps", exact: true }).click();
  await filter(page).pressSequentially("abc");
  await page.goBack();
  await expect(page).toHaveURL(/#activity$/);
});

test("a chosen pod phase can be linked to, and back undoes it", async ({ page, world }) => {
  const phase = need(["Running", "Pending", "Failed"], (p) => world.overview.podPhases[p] > 0, "a pod in some phase");
  const button = page.getByRole("group", { name: "phase" }).getByRole("button", { name: phase });
  await page.goto(`/#containers?phase=${phase}`);
  await expect(button).toHaveAttribute("aria-pressed", "true");
  await button.click();
  await expect(button).toHaveAttribute("aria-pressed", "false");
  await expect(page).toHaveURL(/#containers$/);
  await page.goBack();
  await expect(button).toHaveAttribute("aria-pressed", "true");
});

test("the time range of the graphs can be linked to, and one that does not exist is ignored", async ({ page }) => {
  const on = page.getByRole("group", { name: "Time range" }).locator("[aria-pressed=true]");
  await page.goto("/#infra?range=24h");
  await expect(on).toHaveText("24h");
  await page.getByRole("button", { name: "1h", exact: true }).click();
  await expect(page).toHaveURL(/#infra\?range=1h$/);
  await page.goBack();
  await expect(on).toHaveText("24h");
  await page.goto("/#infra?range=5y");
  await expect(on).toHaveText("6h");
});
