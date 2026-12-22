import { test, expect, need } from "./fixtures.js";
import { appsHref } from "../src/lib/format.js";

test("the header shows the cluster and the signed-in user", async ({ page, world }) => {
  await page.goto("/");
  await expect(page).toHaveTitle(`${world.config.clusterName} · clusterdeck`);
  await expect(page.locator("header .who")).toHaveText(world.config.user);
});

// Headings are the UI's own words, except where they name server data.
const tabs = (world) => [
  ["Overview", "#overview", "Cluster"],
  ["Apps", "#apps", new RegExp(`^${world.defaultEnv.label}`)],
  ["Activity", "#activity", "Activity"],
  ["In flight", "#inflight", "In flight"],
  ["Docker", "#docker", "Docker apps"],
  ["Backups", "#backups", "Backups & restore checks"],
  ["Load", "#load", `Load · ${world.config.metricsProvider}`],
];

for (const name of ["Overview", "Apps", "Activity", "In flight", "Docker", "Backups", "Load"]) {
  test(`the ${name} tab opens its view and marks itself current`, async ({ page, world }) => {
    const [, hash, heading] = tabs(world).find(([n]) => n === name);
    await page.goto("/");
    const nav = page.getByRole("navigation", { name: "Sections" });
    await nav.getByRole("link", { name, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`${hash}$`));
    await expect(nav.getByRole("link", { name, exact: true })).toHaveAttribute("aria-current", "page");
    await expect(page.getByRole("heading", { level: 2, name: heading }).first()).toBeVisible();
  });
}

test("an unknown route falls back to Overview", async ({ page }) => {
  await page.goto("/#zz-no-such-view");
  await expect(page.getByRole("heading", { level: 2, name: "Cluster" })).toBeVisible();
});

test("a deep link opens an app and keeps the Apps tab current", async ({ page, world }) => {
  const { env, group } = need(world.groups, ({ group }) => group.apps.some((a) => a.workloads.length), "an app with a workload");
  const w = group.apps.find((a) => a.workloads.length).workloads[0];
  await page.goto(`/${appsHref(env.id, group.key)}`);
  await expect(page.getByText(`${w.kind.toLowerCase()}/${w.name}`).first()).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Apps" })).toHaveAttribute("aria-current", "page");
});
