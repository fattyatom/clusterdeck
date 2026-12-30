// The warning events about an app, as a part of its page.
import { test, expect, need, esc } from "./fixtures.js";
import { appsHref } from "../src/lib/format.js";

const panel = (page) => page.locator("section.panel").filter({ has: page.getByRole("heading", { name: "Warnings", exact: true }) });

test("an app shows its own warnings, and one dismissed there is gone from the Overview", async ({ page, world }) => {
  const w = need(world.overview.warnings, (w) => w.owner, "a warning about an app");
  const other = need(world.overview.warnings, (o) => o.namespace !== w.namespace, "a warning about something else");
  await page.goto(`/${appsHref(w.owner.env, w.owner.group)}`);
  const row = panel(page).getByRole("row", { name: new RegExp(esc(w.object)) });
  await expect(row).toContainText(w.reason);
  await expect(row).toContainText(w.message);
  await expect(panel(page)).not.toContainText(other.object);
  await row.getByRole("button", { name: "Dismiss" }).click();
  await expect(panel(page)).toContainText("Nothing new.");
  await page.goto("/#overview");
  await expect(page.getByRole("row", { name: new RegExp(esc(other.object)) })).toBeVisible();
  await expect(page.getByRole("row", { name: new RegExp(esc(w.object)) })).toHaveCount(0);
});

test("an app without warnings says so, and one that cannot read them says why", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  const { env, group } = need(world.groups, ({ group }) => group.apps.every((a) => !a.stack), "an app on Kubernetes");
  await page.route("**/warnings", (route) => route.fulfill({ json: { warnings: [] } }));
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await expect(panel(page)).toContainText("No warning events.");
  await page.route("**/warnings", (route) => route.fulfill({ status: 502, json: { error: "events-away-e2e" } }));
  await page.reload();
  await expect(panel(page)).toContainText("events-away-e2e");
  await expect(panel(page)).not.toContainText("No warning events.");
});

test("an app on Docker, which has no events, has no list of them", async ({ page, world }) => {
  const { env, group } = need(world.groups, ({ group }) => group.apps.every((a) => a.stack), "an app on Docker only");
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await expect(page.getByRole("heading", { name: "Containers", exact: true })).toBeVisible();
  await expect(panel(page)).toHaveCount(0);
});
