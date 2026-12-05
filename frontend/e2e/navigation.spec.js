import { test, expect } from "./fixtures.js";

const tabs = [
  ["Overview", "#overview", "Cluster"],
  ["Apps", "#apps", /^Testing/],
  ["In flight", "#inflight", "In flight"],
  ["Backups", "#backups", "Backups & restore checks"],
  ["Load", "#load", /Load · demo/],
];

test("the header shows the cluster and the signed-in user", async ({ page }) => {
  await page.goto("/");
  await expect(page).toHaveTitle("demo-cluster · clusterdeck");
  await expect(page.locator("header .who")).toHaveText("demo@example.com");
});

for (const [name, hash, heading] of tabs) {
  test(`the ${name} tab opens its view and marks itself current`, async ({ page }) => {
    await page.goto("/");
    const nav = page.getByRole("navigation", { name: "Sections" });
    await nav.getByRole("link", { name, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`${hash}$`));
    await expect(nav.getByRole("link", { name, exact: true })).toHaveAttribute("aria-current", "page");
    await expect(page.getByRole("heading", { level: 2, name: heading }).first()).toBeVisible();
  });
}

test("an unknown route falls back to Overview", async ({ page }) => {
  await page.goto("/#nowhere");
  await expect(page.getByRole("heading", { level: 2, name: "Cluster" })).toBeVisible();
});

test("a deep link opens an app and keeps the Apps tab current", async ({ page }) => {
  await page.goto("/#apps/production/shop");
  await expect(page.getByText("deployment/web")).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Apps" })).toHaveAttribute("aria-current", "page");
});
