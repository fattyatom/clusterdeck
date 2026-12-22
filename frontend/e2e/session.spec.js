// Signing in is the server's job (internal/auth, cmd/clusterdeck); these pin
// what the page does when the session ends or a login is configured.
import { test, expect, need } from "./fixtures.js";

const LOGIN = "/auth/login?next=%2F";
const expired = (route) => route.fulfill({ status: 401, json: { error: "sign in required", login: LOGIN } });

async function loginPage(page) {
  await page.route("**/auth/login?**", (route) => route.fulfill({ contentType: "text/html", body: "<h1>Login e2e</h1>" }));
}

test("an expired session goes to the login page when a view loads", async ({ page, allowApiErrors }) => {
  allowApiErrors();
  await loginPage(page);
  await page.route("**/api/overview", expired);
  await page.goto("/#overview");
  await expect(page.getByRole("heading", { name: "Login e2e" })).toBeVisible();
  expect(new URL(page.url()).pathname + new URL(page.url()).search).toBe(LOGIN);
});

test("an action after the session expired goes to the login page and reports no result", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const j = need(world.jobs, (j) => world.allowed(j.namespace), "a backup job in the action namespaces");
  await loginPage(page);
  await page.route("**/api/cronjobs/**", expired);
  await page.goto("/#backups");
  await page.getByRole("row", { name: new RegExp(`^${j.namespace}/${j.name}\\b`) }).getByRole("button", { name: "Run now" }).click();
  await page.locator("dialog[open]").getByRole("button", { name: "Run now", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Login e2e" })).toBeVisible();
});

test("a login address on another site is not followed", async ({ page, allowApiErrors }) => {
  allowApiErrors();
  await page.route("**/api/overview", (route) => route.fulfill({ status: 401, json: { error: "sign in required", login: "https://evil.example.com/auth/login" } }));
  await page.goto("/#overview");
  await expect(page.locator("main")).toHaveText("sign in required");
  expect(new URL(page.url()).pathname).toBe("/");
});

test("Sign out is offered exactly when the server has a login", async ({ page, world }) => {
  await page.goto("/");
  await expect(page.locator("header .who")).toBeVisible();
  await expect(page.getByRole("link", { name: "Sign out" })).toHaveCount(world.config.logout ? 1 : 0);
  await page.route("**/api/config", (route) => route.fulfill({ json: { ...world.config, logout: "/auth/logout" } }));
  await page.reload();
  await expect(page.getByRole("link", { name: "Sign out" })).toHaveAttribute("href", "/auth/logout");
});

test("every page and answer carries the headers that stop framing and foreign scripts", async ({ request }) => {
  for (const path of ["/", "/api/config", "/api/zz-no-such-endpoint"]) {
    const h = (await request.get(path)).headers();
    expect(h["x-frame-options"], path).toBe("DENY");
    expect(h["x-content-type-options"], path).toBe("nosniff");
    expect(h["content-security-policy"], path).toContain("script-src 'self'");
    expect(h["content-security-policy"], path).toContain("frame-ancestors 'none'");
  }
});

test("the server refuses an action sent without the page's own header", async ({ request, world }) => {
  const j = need(world.jobs, (j) => world.allowed(j.namespace), "a backup job in the action namespaces");
  const res = await request.post(`/api/cronjobs/${j.namespace}/${j.name}/run`, { data: {} });
  expect(res.status()).toBe(403);
  expect((await res.json()).error).toContain("X-Requested-With");
});
