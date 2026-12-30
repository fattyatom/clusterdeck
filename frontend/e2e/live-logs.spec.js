// The viewer waits before it asks and Live repeats on a timer, so these drive the page's clock.
import { test, expect, dialog, need } from "./fixtures.js";
import { appPageHref } from "../src/lib/catalog.js";

test("Live asks again every five seconds, and stops when the viewer closes", async ({ page, world }) => {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a pod");
  let asked = 0;
  page.on("request", (r) => r.url().includes("/api/pods/") && asked++);
  await page.clock.install();
  await page.goto(`/${appPageHref(app)}`);
  await page.getByRole("button", { name: /^Logs/ }).first().click();
  const d = dialog(page, "Logs");
  await page.clock.runFor(300);
  await expect(d.locator(".log-line").first()).toBeVisible();
  const before = asked;
  await page.clock.runFor(5_000);
  expect(asked, "Live is off by default").toBe(before);
  await d.getByLabel("Live").check();
  await page.clock.runFor(5_000);
  await expect.poll(() => asked).toBe(before + 1);
  await expect(d.locator("footer")).toContainText("live");
  await d.getByLabel("Live").uncheck();
  await page.clock.runFor(5_000);
  await d.getByLabel("Live").check();
  await page.clock.runFor(5_000);
  await expect.poll(() => asked, "nothing was asked while Live was off").toBe(before + 2);
  await d.locator("footer").getByRole("button", { name: "Close" }).click();
  await expect(d).toBeHidden();
  const closed = asked;
  await page.clock.runFor(15_000);
  expect(asked).toBe(closed);
});

test("a custom range that ends before it starts is refused and sends nothing", async ({ page, world }) => {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a pod");
  await page.clock.install();
  await page.goto(`/${appPageHref(app)}`);
  await page.getByRole("button", { name: /^Logs/ }).first().click();
  const d = dialog(page, "Logs");
  const bounded = [];
  page.on("request", (r) => {
    const q = new URL(r.url()).searchParams;
    if (r.url().includes("/logs?") && q.has("until")) bounded.push((Date.parse(q.get("until")) - Date.parse(q.get("since"))) / 3600e3);
  });
  await d.getByLabel("Time").selectOption("custom");
  await expect(d.getByLabel("Live")).toBeDisabled();
  await d.getByLabel("From").fill("2030-01-02T10:00");
  await d.getByLabel("To", { exact: true }).fill("2030-01-02T09:00");
  await expect(d.getByText("The end must be after the start.")).toBeVisible();
  await expect(d.getByRole("button", { name: "Refresh" })).toBeDisabled();
  await page.clock.runFor(300);
  await d.getByLabel("To", { exact: true }).fill("2030-01-02T11:00");
  await expect(d.getByText("The end must be after the start.")).toHaveCount(0);
  await page.clock.runFor(300);
  await expect.poll(() => bounded, "hours in each range asked for").toEqual([1]);
});

test("a pod with two containers offers the logs of each", async ({ page, world }) => {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a pod");
  const w = app.workloads.find((w) => w.pods.length);
  const pod = { ...w.pods[0], containers: ["main-e2e", "sidecar-e2e"] };
  const changed = (a) => (a === app ? { ...a, workloads: a.workloads.map((x) => (x === w ? { ...x, pods: [pod] } : x)) } : a);
  const apps = world.appsWith((g) => ({ ...g, apps: g.apps.map(changed) }));
  await page.route("**/api/apps", (route) => route.fulfill({ json: apps }));
  await page.goto(`/${appPageHref(app)}`);
  const asks = (c) => page.waitForRequest((r) => r.url().includes(`container=${c}`));
  let req = asks("sidecar-e2e");
  await page.getByRole("button", { name: "Logs: sidecar-e2e" }).click();
  await req;
  const d = dialog(page, "Logs");
  await expect(d.getByRole("combobox", { name: /^Container/ })).toHaveValue("sidecar-e2e");
  req = asks("main-e2e");
  await d.getByRole("combobox", { name: /^Container/ }).selectOption("main-e2e");
  await req;
  await expect(d).toContainText(`${app.namespace}/${pod.name} · main-e2e`);
});
