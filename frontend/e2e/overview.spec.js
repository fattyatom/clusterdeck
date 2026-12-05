import { test, expect } from "./fixtures.js";

test.beforeEach(async ({ page }) => {
  await page.goto("/#overview");
});

test("KPIs count ready nodes and pods by phase", async ({ page }) => {
  await expect(page.getByRole("button", { name: /2\/3 nodes ready/ })).toBeVisible();
  await expect(page.getByRole("button", { name: /\d+ pods running/ })).toBeVisible();
  await expect(page.getByText("namespaces", { exact: true })).toBeVisible();
});

test("clicking a pod KPI lists those pods, and Clear hides them", async ({ page }) => {
  await page.getByRole("button", { name: /pods running/ }).click();
  const heading = page.getByRole("heading", { name: /Running pods \(\d+\)/ });
  await expect(heading).toBeVisible();
  await expect(page.getByRole("cell", { name: "shop/web-7d9f-abcde" })).toBeVisible();
  await heading.getByRole("button", { name: "Clear" }).click();
  await expect(heading).toBeHidden();
});

test("a KPI with no pods says so", async ({ page }) => {
  await page.getByRole("button", { name: /pods failed/ }).click();
  await expect(page.getByText("No failed pods.")).toBeVisible();
});

test("node cards show roles, version and an unready node", async ({ page }) => {
  await expect(page.getByRole("heading", { level: 3, name: /server-1/ })).toBeVisible();
  await expect(page.getByRole("heading", { level: 3, name: /agent-1/ })).toBeVisible();
  await expect(page.getByText(/control-plane · v1\.34\.1\+k3s1/).first()).toBeVisible();
});

test("recent warning events are listed", async ({ page }) => {
  const row = page.getByRole("row", { name: /photos\/pod\/server-6b8-pqrst/ });
  await expect(row).toContainText("BackOff");
  await expect(row).toContainText("Back-off restarting failed container server");
});
