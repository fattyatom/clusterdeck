import { test, expect } from "./fixtures.js";

test.beforeEach(async ({ page }) => {
  await page.goto("/#inflight");
  await expect(page.getByRole("heading", { level: 2, name: "In flight" })).toBeVisible();
});

test("notices from the server are shown above the table", async ({ page }) => {
  await expect(page.locator(".callout.warn").first()).toContainText("grant it to the GitHub App");
});

test("each open promotion links to its pull request in a new tab", async ({ page }) => {
  const link = page.getByRole("link", { name: "#409" });
  await expect(link).toHaveAttribute("href", "https://github.com/example/infra/pull/409");
  await expect(link).toHaveAttribute("target", "_blank");
  await expect(link).toHaveAttribute("rel", /noopener/);
});

test("rows show the change and what each is waiting on", async ({ page }) => {
  const shop = page.getByRole("row", { name: /#409/ });
  await expect(shop).toContainText("1.8.2 → 1.9.0");
  await expect(shop).toContainText(/watch · \d+m left/);
  const blog = page.getByRole("row", { name: /#405/ });
  await expect(blog.locator(".badge.bad").first()).toBeVisible();
});

test("long digests are shortened in the table", async ({ page }) => {
  const row = page.getByRole("row", { name: /#418/ });
  await expect(row.locator(".change")).not.toContainText("f736285a1c0e9b4d7e3f2a6c8b5d1e0f9a7c3b2e4d6f8a0c1b3e5d7f9a2c4e6b8");
});

test("the footer states refresh, soak and watch windows", async ({ page }) => {
  await expect(page.getByText(/Soak 1h, watch 1h\./)).toBeVisible();
});
