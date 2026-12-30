// The name of an item opens it or the app it belongs to, and shows how that app is
// doing without leaving the page.
import { test, expect, need, esc } from "./fixtures.js";
import { appsHref, containerHref } from "../src/lib/format.js";

const running = (world) => need(world.containers, (p) => p.phase === "Running" && p.owner, "a running pod of an app");
const podLink = (page, p) => page.getByRole("link", { name: `${p.namespace}/${p.name}`, exact: true });
const card = (page) => page.getByRole("tooltip");

test("a pod opens its page, which leads to its app, and hovering it shows how the app is doing", async ({ page, world }) => {
  const p = running(world);
  const { group } = need(world.groups, ({ env, group }) => env.id === p.owner.env && group.key === p.owner.group, "the app of the pod");
  expect(group.apps.flatMap((a) => a.workloads.flatMap((w) => w.pods.map((x) => x.name)))).toContain(p.name);
  await page.goto("/#containers?phase=Running");
  await expect(podLink(page, p)).toBeVisible();
  await expect(card(page)).toHaveCount(0);
  await podLink(page, p).hover();
  await expect(card(page)).toContainText(new RegExp(`^${esc(group.key)}.*${group.status.text}.*${group.ready}/${group.desired} pods ready · ${group.restarts} restart`));
  await card(page).hover();
  await expect(card(page), "the pointer can move onto the card").toBeVisible();
  await page.getByRole("heading", { name: /^Containers/ }).hover();
  await expect(card(page)).toHaveCount(0);
  await podLink(page, p).click();
  await expect(page).toHaveURL(new RegExp(`${esc(containerHref(p.namespace, p.name))}$`));
  await page.locator("main").getByRole("link", { name: new RegExp(`^${esc(p.owner.group)} \\(`) }).click();
  await expect(page).toHaveURL(new RegExp(`${esc(appsHref(p.owner.env, p.owner.group))}$`));
  await expect(page.getByRole("heading", { level: 2, name: p.owner.group, exact: true })).toBeVisible();
});

test("the keyboard shows the card too, and Escape puts it away", async ({ page, world }) => {
  await page.goto("/#containers?phase=Running");
  await podLink(page, running(world)).focus();
  await expect(card(page)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(card(page)).toHaveCount(0);
});

test("the card stays on the screen at its edges", async ({ page, world }) => {
  await page.setViewportSize({ width: 360, height: 500 });
  await page.goto("/#overview");
  const w = need(world.overview.warnings, (w) => w.owner, "a warning about an app");
  const link = page.getByRole("link", { name: `${w.namespace}/${w.object}`, exact: true });
  await link.evaluate((el) => el.scrollIntoView({ block: "end" }));
  await link.hover();
  await expect(card(page)).toBeInViewport({ ratio: 1 });
});

test("a warning opens its app, and one about something without an app is plain text", async ({ page, world }) => {
  const { warnings } = world.overview;
  const known = need(warnings, (w) => w.owner, "a warning about an app");
  const orphan = need(warnings, (w) => !w.owner, "a warning about something without an app");
  await page.goto("/#overview");
  await expect(page.getByRole("link", { name: `${known.namespace}/${known.object}`, exact: true })).toHaveAttribute("href", appsHref(known.owner.env, known.owner.group));
  const row = page.getByRole("row", { name: new RegExp(`${esc(orphan.namespace)}/${esc(orphan.object)}`) });
  await expect(row).toBeVisible();
  await expect(row.getByRole("link")).toHaveCount(0);
});
