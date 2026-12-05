// Runs against a second demo server with actions off (playwright.config.js
// project "readonly"). Nothing that changes the cluster may be offered.
import { test, expect } from "./fixtures.js";

test("the header says read-only", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("header .who")).toHaveText("demo@example.com · read-only");
});

test("Apps offers logs but no restart", async ({ page }) => {
  await page.goto("/#apps");
  await expect(page.getByRole("button", { name: "Logs" }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: "Rolling restart" })).toHaveCount(0);
});

test("app detail offers no rollback", async ({ page }) => {
  for (const hash of ["#apps/blog/blog", "#apps/photos/photos"]) {
    await page.goto(`/${hash}`);
    await expect(page.getByText("Actions are off, so rollback is read-only here.").first()).toBeVisible();
    await expect(page.getByRole("button", { name: /Roll back|rollback PR/i })).toHaveCount(0);
  }
});

test("Backups offers neither Run now nor Restore", async ({ page }) => {
  await page.goto("/#backups");
  await expect(page.getByRole("row", { name: /shop\/db-backup/ })).toBeVisible();
  await expect(page.getByRole("button", { name: "Run now" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Restore…" })).toHaveCount(0);
});

test("the API refuses actions even if a client tries", async ({ request }) => {
  const res = await request.post("/api/cronjobs/shop/db-backup/run", { headers: { "X-Requested-With": "clusterdeck" }, data: {} });
  expect(res.status()).toBe(403);
});
