import { test, expect, answer, dialog } from "./fixtures.js";

test.beforeEach(async ({ page }) => {
  await page.goto("/#backups");
  await expect(page.getByRole("heading", { level: 2, name: "Backups & restore checks" })).toBeVisible();
});

test("every labelled CronJob is listed with its kind and health", async ({ page }) => {
  await expect(page.getByRole("row", { name: /shop\/db-backup/ })).toContainText("Hourly pg_dump to the NAS");
  await expect(page.getByRole("row", { name: /shop\/db-restore-check/ })).toContainText("restore check");
  await expect(page.getByRole("row", { name: /photos\/db-backup/ })).toContainText("failed");
});

test("Run now asks first, then starts a job and reports its name", async ({ page }) => {
  await page.getByRole("row", { name: /shop\/storage-backup/ }).getByRole("button", { name: "Run now" }).click();
  const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/cronjobs/shop/storage-backup/run"));
  await answer(page, { title: "Run now", text: "Run shop/storage-backup now?", button: "Run now" });
  await req;
  await expect(dialog(page, "Run now")).toContainText("storage-backup");
});

test("a restore stays disabled until the target is typed exactly", async ({ page }) => {
  await page.getByRole("row", { name: /shop\/restore-db/ }).getByRole("button", { name: "Restore…" }).click();
  const d = dialog(page, "Restore");
  await expect(d).toContainText("overwrites live data");
  const run = d.getByRole("button", { name: "Run restore" });
  await expect(run).toBeDisabled();
  await d.getByLabel("Type shop/restore-db to confirm").fill("shop/restore");
  await expect(run).toBeDisabled();
  await d.getByLabel("DUMP").fill("dump-2026-12-01.sql");
  await d.getByLabel("Type shop/restore-db to confirm").fill("shop/restore-db");
  const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/restores/shop/restore-db/run"));
  await run.click();
  expect((await req).postDataJSON()).toEqual({ confirm: "shop/restore-db", params: { DUMP: "dump-2026-12-01.sql" } });
  await expect(dialog(page, "Restore").filter({ hasText: "shop-restore-" })).toBeVisible();
});

test("cancelling a restore sends nothing", async ({ page }) => {
  let posted = false;
  page.on("request", (r) => r.method() === "POST" && (posted = true));
  await page.getByRole("row", { name: /shop\/restore-db/ }).getByRole("button", { name: "Restore…" }).click();
  await dialog(page, "Restore").getByRole("button", { name: "Cancel" }).click();
  await expect(dialog(page, "Restore")).toBeHidden();
  expect(posted).toBe(false);
});
